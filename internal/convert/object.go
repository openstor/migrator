// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/openstor/migrator/internal/source/xl2"
	"github.com/openstor/openstor/pkg/osxl"
)

func convertUserObject(objectRel string, bucket, object string, sources []xl2.ObjectSource, drives []Drive, mk *masterKey) ([][]byte, map[string]struct{}, bool, error) {
	if len(sources) != 4 || len(drives) != 4 {
		return nil, nil, false, errors.New("expected exactly four drives")
	}
	// Cross-drive consistency and target conversion.
	metaList := make([]*xl2.Meta, 4)
	byDrive := make([]xl2.ObjectSource, 4)
	for _, src := range sources {
		if src.DriveIndex < 0 || src.DriveIndex >= 4 {
			return nil, nil, false, fmt.Errorf("invalid drive index %d", src.DriveIndex)
		}
		metaList[src.DriveIndex] = src.Meta
		byDrive[src.DriveIndex] = src
	}
	if metaList[0] == nil || metaList[1] == nil || metaList[2] == nil || metaList[3] == nil {
		return nil, nil, false, errors.New("missing drive metadata")
	}
	entries0 := metaList[0].Entries
	for d := 1; d < 4; d++ {
		if len(metaList[d].Entries) != len(entries0) {
			return nil, nil, false, fmt.Errorf("object %s version count differs on drive %d", objectRel, d)
		}
	}
	referencedFiles := make(map[string]struct{})
	targetMetas := make([][]byte, 4)
	needsMaster := false
	// Map metadata and reseal KMS-wrapped keys once per logical version so
	// every drive's OSXL signature and payload agree.
	preMapped := make([]mappedMeta, len(entries0))
	for i, entry := range entries0 {
		switch entry.Version.Type {
		case 1:
			if entry.Version.Object == nil {
				return nil, nil, false, fmt.Errorf("object %s: missing object payload", objectRel)
			}
			m, err := mapObjectMetadata(entry.Version.Object.MetaSys, entry.Version.Object.MetaUser)
			if err != nil {
				return nil, nil, false, fmt.Errorf("object %s: %w", objectRel, err)
			}
			if err := rewriteLocalSSE3Meta(m.MetaSys, bucket, object, mk); err != nil {
				return nil, nil, false, fmt.Errorf("object %s: %w", objectRel, err)
			}
			if m.NeedsMasterKey {
				needsMaster = true
			}
			preMapped[i] = m
		case 2:
			if entry.Version.DeleteMarker == nil {
				return nil, nil, false, fmt.Errorf("object %s: missing delete marker payload", objectRel)
			}
			m, err := mapObjectMetadata(entry.Version.DeleteMarker.MetaSys, nil)
			if err != nil {
				return nil, nil, false, fmt.Errorf("object %s delete marker: %w", objectRel, err)
			}
			preMapped[i] = m
		default:
			return nil, nil, false, fmt.Errorf("object %s unsupported version type %d", objectRel, entry.Version.Type)
		}
	}
	// Build target OSXL for each drive independently; target entries must keep
	// the exact source version ordering.
	for drive := 0; drive < 4; drive++ {
		srcMeta := metaList[drive]
		targetMeta := osxl.Meta{Entries: make([]osxl.Entry, 0, len(srcMeta.Entries))}
		inlinePairs := make(map[string][]byte)
		for i, entry := range srcMeta.Entries {
			// Cross-drive compare headers and payload semantics.
			for other := 0; other < 4; other++ {
				if other == drive {
					continue
				}
				otherEntry := metaList[other].Entries[i]
				if err := compareSourceEntries(entry, otherEntry, drive, other); err != nil {
					return nil, nil, false, fmt.Errorf("object %s: %w", objectRel, err)
				}
			}
			version, inline, err := convertSourceEntry(entry, srcMeta, drive, objectRel, preMapped[i])
			if err != nil {
				return nil, nil, false, err
			}
			header, err := osxl.BuildHeader(version, inline)
			if err != nil {
				return nil, nil, false, fmt.Errorf("object %s build header: %w", objectRel, err)
			}
			payload, err := osxl.EncodeVersion(version)
			if err != nil {
				return nil, nil, false, fmt.Errorf("object %s encode version: %w", objectRel, err)
			}
			targetMeta.Entries = append(targetMeta.Entries, osxl.Entry{Header: header, Payload: payload})
			if inline {
				key := osxl.VersionKey(versionID(version))
				value, ok := srcMeta.Inline[key]
				if !ok {
					return nil, nil, false, fmt.Errorf("object %s: inline key %q missing", objectRel, key)
				}
				inlinePairs[key] = append([]byte(nil), value...)
			}
		}
		// Verify source inline map has no keys beyond converted inline entries.
		for key := range srcMeta.Inline {
			if _, ok := inlinePairs[key]; !ok {
				return nil, nil, false, fmt.Errorf("object %s: unexpected inline key %q", objectRel, key)
			}
		}
		// Canonical target sort must not reorder source history semantics.
		sourceOrder := make([][16]byte, len(targetMeta.Entries))
		for i := range targetMeta.Entries {
			sourceOrder[i] = targetMeta.Entries[i].Header.VersionID
		}
		osxl.SortEntries(targetMeta.Entries)
		for i := range targetMeta.Entries {
			if targetMeta.Entries[i].Header.VersionID != sourceOrder[i] {
				return nil, nil, false, fmt.Errorf("object %s: canonical target order would change version history (ambiguous ordering)", objectRel)
			}
		}
		// Build inline section deterministically.
		keys := make([]string, 0, len(inlinePairs))
		for k := range inlinePairs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err := targetMeta.Data.Replace(k, inlinePairs[k]); err != nil {
				return nil, nil, false, fmt.Errorf("object %s inline data: %w", objectRel, err)
			}
		}
		encoded, err := targetMeta.AppendTo(nil)
		if err != nil {
			return nil, nil, false, fmt.Errorf("object %s encode metadata: %w", objectRel, err)
		}
		var check osxl.Meta
		if err := check.Load(encoded); err != nil {
			return nil, nil, false, fmt.Errorf("object %s validate target metadata: %w", objectRel, err)
		}
		targetMetas[drive] = encoded
		// Validate physical data files / bitrot for this drive.
		for i, entry := range srcMeta.Entries {
			if err := validateSourceEntryData(objectRel, drive, srcMeta, i, entry, byDrive[drive].Root, referencedFiles); err != nil {
				return nil, nil, false, err
			}
		}
	}
	return targetMetas, referencedFiles, needsMaster, nil
}

func compareSourceEntries(a, b xl2.Entry, driveA, driveB int) error {
	if a.Header.VersionID != b.Header.VersionID || a.Header.ModTime != b.Header.ModTime ||
		a.Header.Signature != b.Header.Signature || a.Header.Type != b.Header.Type ||
		a.Header.Flags != b.Header.Flags || a.Header.EcM != b.Header.EcM || a.Header.EcN != b.Header.EcN {
		return fmt.Errorf("header differs between drives %d and %d", driveA, driveB)
	}
	if a.Version.Type != b.Version.Type {
		return errors.New("version type differs across drives")
	}
	if a.Version.Type == 1 {
		ao, bo := a.Version.Object, b.Version.Object
		if ao == nil || bo == nil {
			return errors.New("nil object across drives")
		}
		if ao.VersionID != bo.VersionID || ao.DataDir != bo.DataDir ||
			ao.ErasureAlgorithm != bo.ErasureAlgorithm || ao.ErasureM != bo.ErasureM || ao.ErasureN != bo.ErasureN ||
			ao.ErasureBlockSize != bo.ErasureBlockSize || ao.BitrotChecksumAlgo != bo.BitrotChecksumAlgo ||
			ao.Size != bo.Size || ao.ModTime != bo.ModTime {
			return errors.New("object fields differ across drives")
		}
		if !equalUint8Slices(ao.ErasureDist, bo.ErasureDist) || !equalIntSlices(ao.PartNumbers, bo.PartNumbers) ||
			!equalInt64Slices(ao.PartSizes, bo.PartSizes) || !equalInt64Slices(ao.PartActualSizes, bo.PartActualSizes) ||
			!equalStringSlices(ao.PartETags, bo.PartETags) {
			return errors.New("part/erasure arrays differ across drives")
		}
		if len(ao.PartIndices) != len(bo.PartIndices) {
			return errors.New("part indices differ across drives")
		}
		for i := range ao.PartIndices {
			if string(ao.PartIndices[i]) != string(bo.PartIndices[i]) {
				return errors.New("part indices differ across drives")
			}
		}
		if ao.ErasureIndex == bo.ErasureIndex {
			return fmt.Errorf("erasure index must differ across drives (%d)", ao.ErasureIndex)
		}
		if !equalMetaSys(ao.MetaSys, bo.MetaSys) || !equalMetaUser(ao.MetaUser, bo.MetaUser) {
			return errors.New("metadata differs across drives")
		}
	} else if a.Version.Type == 2 {
		ad, bd := a.Version.DeleteMarker, b.Version.DeleteMarker
		if ad == nil || bd == nil {
			return errors.New("nil delete marker across drives")
		}
		if !equalMetaSys(ad.MetaSys, bd.MetaSys) {
			return errors.New("delete marker metadata differs across drives")
		}
	}
	return nil
}

func convertSourceEntry(entry xl2.Entry, meta *xl2.Meta, drive int, objectRel string, mapped mappedMeta) (osxl.Version, bool, error) {
	v := entry.Version
	switch v.Type {
	case 1:
		obj := v.Object
		if obj == nil {
			return osxl.Version{}, false, errors.New("missing object payload")
		}
		if obj.ErasureAlgorithm != 1 {
			return osxl.Version{}, false, fmt.Errorf("object %s unsupported erasure algorithm %d", objectRel, obj.ErasureAlgorithm)
		}
		if obj.BitrotChecksumAlgo != 1 {
			return osxl.Version{}, false, fmt.Errorf("object %s unsupported bitrot algorithm %d", objectRel, obj.BitrotChecksumAlgo)
		}
		if err := validatePartArrays(obj); err != nil {
			return osxl.Version{}, false, fmt.Errorf("object %s: %w", objectRel, err)
		}
		if len(obj.PartIndices) > 0 {
			for i, idx := range obj.PartIndices {
				if len(idx) != 0 {
					return osxl.Version{}, false, fmt.Errorf("object %s: non-empty PartIdx[%d] is not representable in OSXL 1.0", objectRel, i)
				}
			}
		}
		if len(obj.ErasureDist) != obj.ErasureM+obj.ErasureN {
			return osxl.Version{}, false, fmt.Errorf("object %s invalid erasure distribution length", objectRel)
		}
		seen := make([]bool, obj.ErasureM+obj.ErasureN)
		for _, shard := range obj.ErasureDist {
			if shard == 0 || int(shard) > len(seen) || seen[int(shard)-1] {
				return osxl.Version{}, false, fmt.Errorf("object %s invalid erasure distribution %v", objectRel, obj.ErasureDist)
			}
			seen[int(shard)-1] = true
		}
		expectedIndex := int(obj.ErasureDist[drive])
		if obj.ErasureIndex != expectedIndex {
			return osxl.Version{}, false, fmt.Errorf("object %s drive %d erasure index %d, want %d", objectRel, drive, obj.ErasureIndex, expectedIndex)
		}
		if err := validateObjectCompression(obj, mapped); err != nil {
			return osxl.Version{}, false, fmt.Errorf("object %s: %w", objectRel, err)
		}
		inlineKey := osxl.VersionKey(obj.VersionID)
		inline := entry.Header.Flags&0x04 != 0
		if inline {
			if _, ok := meta.Inline[inlineKey]; !ok {
				return osxl.Version{}, false, fmt.Errorf("object %s inline data missing for %s", objectRel, inlineKey)
			}
		}
		// OpenStor exposes object replication status through user-visible
		// metadata, while MinIO persists it in MetaSys. Move the mapped status
		// into MetaUser for object versions; delete markers keep it in MetaSys.
		metaSys := make(map[string][]byte, len(mapped.MetaSys))
		for k, v := range mapped.MetaSys {
			metaSys[k] = v
		}
		metaUser := make(map[string]string, len(mapped.MetaUser)+1)
		for k, v := range mapped.MetaUser {
			metaUser[k] = v
		}
		if status, ok := metaSys["X-Amz-Replication-Status"]; ok {
			delete(metaSys, "X-Amz-Replication-Status")
			for existing := range metaUser {
				if strings.EqualFold(existing, "X-Amz-Replication-Status") {
					return osxl.Version{}, false, fmt.Errorf("replication status collides with user metadata")
				}
			}
			metaUser["X-Amz-Replication-Status"] = string(status)
		}
		partETags := obj.PartETags
		if partETags == nil {
			partETags = make([]string, len(obj.PartNumbers))
		}
		partActualSizes := obj.PartActualSizes
		if partActualSizes == nil {
			partActualSizes = make([]int64, len(obj.PartNumbers))
		}
		target := osxl.Version{
			Type: osxl.ObjectType,
			Object: &osxl.Object{
				VersionID:          obj.VersionID,
				DataDir:            obj.DataDir,
				ErasureAlgorithm:   osxl.ReedSolomon,
				ErasureM:           obj.ErasureM,
				ErasureN:           obj.ErasureN,
				ErasureBlockSize:   obj.ErasureBlockSize,
				ErasureIndex:       obj.ErasureIndex,
				ErasureDist:        append([]uint8(nil), obj.ErasureDist...),
				BitrotChecksumAlgo: osxl.HighwayHash,
				PartNumbers:        append([]int(nil), obj.PartNumbers...),
				PartETags:          append([]string(nil), partETags...),
				PartSizes:          append([]int64(nil), obj.PartSizes...),
				PartActualSizes:    append([]int64(nil), partActualSizes...),
				Size:               obj.Size,
				ModTime:            obj.ModTime,
				MetaSys:            metaSys,
				MetaUser:           metaUser,
			},
		}
		if err := target.Validate(); err != nil {
			return osxl.Version{}, false, fmt.Errorf("object %s target validation: %w", objectRel, err)
		}
		// Inline flag is represented by trailing inline section only; sentinel
		// metadata was dropped.
		return target, inline, nil
	case 2:
		dm := v.DeleteMarker
		if dm == nil {
			return osxl.Version{}, false, errors.New("missing delete marker payload")
		}
		target := osxl.Version{
			Type: osxl.DeleteType,
			DeleteMarker: &osxl.DeleteMarker{
				VersionID: dm.VersionID,
				ModTime:   dm.ModTime,
				MetaSys:   mapped.MetaSys,
			},
		}
		if err := target.Validate(); err != nil {
			return osxl.Version{}, false, fmt.Errorf("delete marker %s target validation: %w", objectRel, err)
		}
		return target, false, nil
	default:
		return osxl.Version{}, false, fmt.Errorf("object %s unsupported version type %d", objectRel, v.Type)
	}
}

func validateObjectCompression(obj *xl2.Object, mapped mappedMeta) error {
	if !mapped.HasCompression {
		return nil
	}
	actualMeta, ok := mapped.MetaSys["X-OpenStor-Internal-actual-size"]
	if !ok {
		return errors.New("compression metadata missing actual-size")
	}
	declared, err := strconv.ParseInt(string(actualMeta), 10, 64)
	if err != nil || declared < 0 {
		return errors.New("invalid compression actual-size metadata")
	}
	var sum int64
	for _, size := range obj.PartActualSizes {
		if size < 0 || size > int64(^uint64(0)>>1)-sum {
			return errors.New("invalid compressed part actual size")
		}
		sum += size
	}
	if sum != declared {
		return fmt.Errorf("compressed part actual sizes sum %d != actual-size %d", sum, declared)
	}
	return nil
}

func validatePartArrays(obj *xl2.Object) error {
	n := len(obj.PartNumbers)
	if len(obj.PartSizes) != n || len(obj.PartActualSizes) != n || (obj.PartETags != nil && len(obj.PartETags) != n) {
		return errors.New("parallel part arrays have different lengths")
	}
	if obj.PartIndices != nil && len(obj.PartIndices) != n {
		return errors.New("PartIdx length differs from part arrays")
	}
	var total int64
	for i := 0; i < n; i++ {
		if obj.PartNumbers[i] <= 0 || (i > 0 && obj.PartNumbers[i] <= obj.PartNumbers[i-1]) {
			return fmt.Errorf("invalid part number %d", obj.PartNumbers[i])
		}
		if obj.PartSizes[i] < 0 || obj.PartActualSizes[i] < 0 {
			return errors.New("negative part size")
		}
		total += obj.PartSizes[i]
	}
	if total != obj.Size {
		return fmt.Errorf("part sizes total %d != object size %d", total, obj.Size)
	}
	return nil
}

func validateSourceEntryData(objectRel string, drive int, meta *xl2.Meta, entryIdx int, entry xl2.Entry, root string, referenced map[string]struct{}) error {
	if entry.Version.Type != 1 || entry.Version.Object == nil {
		return nil
	}
	obj := entry.Version.Object
	inline := entry.Header.Flags&0x04 != 0
	if inline {
		if len(obj.PartNumbers) != 1 {
			return fmt.Errorf("object %s drive %d inline object has %d parts", objectRel, drive, len(obj.PartNumbers))
		}
		key := osxl.VersionKey(obj.VersionID)
		value, ok := meta.Inline[key]
		if !ok {
			return fmt.Errorf("object %s drive %d missing inline data", objectRel, drive)
		}
		if err := xl2.VerifyBitrotBuffer(value, obj.PartSizes[0], obj.ErasureBlockSize, obj.ErasureM); err != nil {
			return fmt.Errorf("object %s drive %d inline bitrot: %w", objectRel, drive, err)
		}
		return nil
	}
	dataDir := hexUUID(obj.DataDir)
	for i, partNum := range obj.PartNumbers {
		rel := fmt.Sprintf("%s/%s/part.%d", objectRel, dataDir, partNum)
		referenced[rel] = struct{}{}
		path := root + "/" + rel
		if err := xl2.VerifyBitrotFile(path, obj.PartSizes[i], obj.ErasureBlockSize, obj.ErasureM); err != nil {
			return fmt.Errorf("object %s drive %d part %d: %w", objectRel, drive, partNum, err)
		}
	}
	return nil
}

func hexUUID(id [16]byte) string {
	const hexDigits = "0123456789abcdef"
	out := make([]byte, 36)
	pos := 0
	for i, b := range id {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out[pos] = '-'
			pos++
		}
		out[pos] = hexDigits[b>>4]
		out[pos+1] = hexDigits[b&0x0f]
		pos += 2
	}
	return string(out)
}

func versionID(v osxl.Version) [16]byte {
	if v.Type == osxl.ObjectType && v.Object != nil {
		return v.Object.VersionID
	}
	if v.Type == osxl.DeleteType && v.DeleteMarker != nil {
		return v.DeleteMarker.VersionID
	}
	return [16]byte{}
}

func equalUint8Slices(a, b []uint8) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalIntSlices(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalInt64Slices(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalMetaSys(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || string(av) != string(bv) {
			return false
		}
	}
	return true
}

func equalMetaUser(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		if bv, ok := b[k]; !ok || av != bv {
			return false
		}
	}
	return true
}
