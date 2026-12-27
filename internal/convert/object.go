// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/openstor/migrator/internal/source/xl2"
	"github.com/openstor/openstor-kits/sio"
	objectlock "github.com/openstor/openstor/pkg/bucket/object/lock"
	"github.com/openstor/openstor/pkg/migration"
	"github.com/openstor/openstor/pkg/osxl"
	"github.com/openstor/openstor/pkg/s3/checksum"
)

type bucketVersioningState uint8

const (
	bucketVersioningUnversioned bucketVersioningState = iota
	bucketVersioningEnabled
	bucketVersioningSuspended
)

type bucketState struct {
	lockEnabled bool
	versioning  bucketVersioningState
}

// enabledObjectLockConfigXML is the exact target object-lock document that
// also forces bucket versioning enabled during target metadata loading.
const enabledObjectLockConfigXML = `<ObjectLockConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><ObjectLockEnabled>Enabled</ObjectLockEnabled></ObjectLockConfiguration>`

func bucketStateFromConvertedMetadata(data []byte) (bucketState, error) {
	input, err := migration.DecodeBucketMetadata(data)
	if err != nil {
		return bucketState{}, err
	}
	var state bucketState
	if len(input.ObjectLockConfigXML) != 0 {
		cfg, err := objectlock.ParseObjectLockConfig(bytes.NewReader(input.ObjectLockConfigXML))
		if err != nil {
			return bucketState{}, err
		}
		state.lockEnabled = cfg.ObjectLockEnabled == "Enabled"
	}
	if len(input.VersioningConfigXML) != 0 {
		var doc struct {
			XMLName xml.Name `xml:"VersioningConfiguration"`
			Status  string   `xml:"Status"`
		}
		if err := xml.Unmarshal(input.VersioningConfigXML, &doc); err != nil {
			return bucketState{}, err
		}
		switch doc.Status {
		case "Enabled":
			state.versioning = bucketVersioningEnabled
		case "Suspended":
			state.versioning = bucketVersioningSuspended
		default:
			return bucketState{}, fmt.Errorf("unsupported converted bucket versioning status %q", doc.Status)
		}
	}
	if bytes.Equal(input.ObjectLockConfigXML, []byte(enabledObjectLockConfigXML)) {
		state.versioning = bucketVersioningEnabled
	}
	return state, nil
}

func convertUserObject(objectRel string, bucket, object string, sources []xl2.ObjectSource, drives []Drive, mk *masterKey, bucketState bucketState) ([][]byte, map[string]struct{}, bool, error) {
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
			version, inline, err := convertSourceEntry(entry, srcMeta, drive, objectRel, bucket, object, preMapped[i], bucketState)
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

func convertSourceEntry(entry xl2.Entry, meta *xl2.Meta, drive int, objectRel, bucket, object string, mapped mappedMeta, bucketState bucketState) (osxl.Version, bool, error) {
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
		layout, err := validateObjectLayout(obj, mapped)
		if err != nil {
			return osxl.Version{}, false, fmt.Errorf("object %s: %w", objectRel, err)
		}
		if err := validateObjectStateMetadata(mapped.MetaSys, bucket, object, obj.VersionID, obj, layout, bucketState); err != nil {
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
		if err := validateDeleteMarkerStateMetadata(mapped.MetaSys); err != nil {
			return osxl.Version{}, false, fmt.Errorf("delete marker %s: %w", objectRel, err)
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

func lookupMappedMetadata(metaSys map[string][]byte, key string) (string, bool) {
	for candidate, value := range metaSys {
		if strings.EqualFold(candidate, key) {
			return string(value), true
		}
	}
	return "", false
}

func validateDeleteMarkerStateMetadata(metaSys map[string][]byte) error {
	for _, key := range []string{
		checksum.ChecksumMetadataKey,
		checksum.PartStateMetadataKey,
		checksum.UploadIdentityMetadataKey,
		checksum.LogicalPartStateMetadataKey,
		objectlock.EventHoldMetadataKey,
	} {
		if _, ok := lookupMappedMetadata(metaSys, key); ok {
			return fmt.Errorf("unsupported metadata key %s on delete marker", key)
		}
	}
	return nil
}

type objectLayout struct {
	logicalSize      int64
	logicalPartSizes []int64
}

const (
	targetCompressionKey        = "X-OpenStor-Internal-compression"
	targetActualSizeKey         = "X-OpenStor-Internal-actual-size"
	targetEncryptedMultipartKey = "X-OpenStor-Internal-Encrypted-Multipart"
)

func validateObjectLayout(obj *xl2.Object, mapped mappedMeta) (objectLayout, error) {
	partLogical := make([]int64, len(obj.PartNumbers))
	if mapped.HasCompression {
		raw, ok := mapped.MetaSys[targetActualSizeKey]
		if !ok {
			return objectLayout{}, errors.New("compression metadata missing actual-size")
		}
		declared, err := strconv.ParseInt(string(raw), 10, 64)
		if err != nil || declared < 0 {
			return objectLayout{}, errors.New("invalid compression actual-size metadata")
		}
		maxInt64 := int64(^uint64(0) >> 1)
		var sum int64
		for _, size := range obj.PartActualSizes {
			if size < 0 || size > maxInt64-sum {
				return objectLayout{}, errors.New("invalid compressed part actual size")
			}
			sum += size
		}
		if sum != declared {
			return objectLayout{}, fmt.Errorf("compressed part actual sizes sum %d != actual-size %d", sum, declared)
		}
		copy(partLogical, obj.PartActualSizes)
		return objectLayout{logicalSize: declared, logicalPartSizes: partLogical}, nil
	}
	if hasEncryptionMetadata(mapped.MetaSys) {
		encryptedMultipart := false
		if len(obj.PartNumbers) > 0 {
			if _, ok := mapped.MetaSys[targetEncryptedMultipartKey]; ok {
				validParts := true
				for _, size := range obj.PartSizes {
					if _, err := sio.DecryptedSize(uint64(size)); err != nil {
						validParts = false
						break
					}
				}
				if validParts {
					etag := ""
					if value, ok := mapped.MetaUser["md5Sum"]; ok {
						etag = value
					} else if value, ok := mapped.MetaUser["etag"]; ok {
						etag = value
					}
					encryptedMultipart = len(etag) != 32
				}
			}
		}
		maxInt64 := int64(^uint64(0) >> 1)
		var logicalSize int64
		if encryptedMultipart {
			var total int64
			for _, size := range obj.PartSizes {
				decrypted, err := sio.DecryptedSize(uint64(size))
				if err != nil {
					return objectLayout{}, fmt.Errorf("invalid encrypted multipart part size %d: %w", size, err)
				}
				if decrypted > uint64(maxInt64) || int64(decrypted) > maxInt64-total {
					return objectLayout{}, errors.New("encrypted multipart logical size overflow")
				}
				total += int64(decrypted)
			}
			logicalSize = total
		} else {
			decrypted, err := sio.DecryptedSize(uint64(obj.Size))
			if err != nil {
				return objectLayout{}, fmt.Errorf("invalid encrypted object size %d: %w", obj.Size, err)
			}
			if decrypted > uint64(maxInt64) {
				return objectLayout{}, errors.New("encrypted object logical size overflow")
			}
			logicalSize = int64(decrypted)
		}
		copy(partLogical, obj.PartActualSizes)
		return objectLayout{logicalSize: logicalSize, logicalPartSizes: partLogical}, nil
	}
	for i := range obj.PartNumbers {
		if obj.PartActualSizes[i] != 0 || obj.PartSizes[i] == 0 {
			partLogical[i] = obj.PartActualSizes[i]
		} else {
			partLogical[i] = obj.PartSizes[i]
		}
	}
	return objectLayout{logicalSize: obj.Size, logicalPartSizes: partLogical}, nil
}

func hasEncryptionMetadata(metaSys map[string][]byte) bool {
	for _, key := range []string{
		"X-OpenStor-Internal-Server-Side-Encryption-S3-Sealed-Key",
		"X-OpenStor-Internal-Server-Side-Encryption-Sealed-Key",
		targetEncryptedMultipartKey,
		"X-OpenStor-Internal-Server-Side-Encryption-Iv",
		"X-OpenStor-Internal-Server-Side-Encryption-Seal-Algorithm",
		"X-OpenStor-Internal-Server-Side-Encryption-S3-Kms-Key-Id",
		"X-OpenStor-Internal-Server-Side-Encryption-S3-Kms-Sealed-Key",
	} {
		if _, ok := metaSys[key]; ok {
			return true
		}
	}
	return false
}

func validateObjectStateMetadata(metaSys map[string][]byte, bucket, object string, versionID [16]byte, obj *xl2.Object, layout objectLayout, bucketState bucketState) error {
	rawChecksum, hasChecksum := lookupMappedMetadata(metaSys, checksum.ChecksumMetadataKey)
	rawPartState, hasPartState := lookupMappedMetadata(metaSys, checksum.PartStateMetadataKey)
	rawIdentity, hasIdentity := lookupMappedMetadata(metaSys, checksum.UploadIdentityMetadataKey)
	rawMarker, hasMarker := lookupMappedMetadata(metaSys, checksum.LogicalPartStateMetadataKey)
	rawEventHold, hasEventHold := lookupMappedMetadata(metaSys, objectlock.EventHoldMetadataKey)

	var final checksum.ChecksumMetadata
	if hasChecksum {
		decoded, err := checksum.DecodeChecksumMetadata(rawChecksum)
		if err != nil {
			return fmt.Errorf("invalid checksum metadata: %w", err)
		}
		final = decoded
	}
	var state checksum.PartState
	if hasPartState {
		decoded, err := checksum.DecodePartState(rawPartState)
		if err != nil {
			return fmt.Errorf("invalid part checksum metadata: %w", err)
		}
		state = decoded
	}
	if hasIdentity {
		identity, err := checksum.DecodeUploadIdentity(rawIdentity)
		if err != nil {
			return fmt.Errorf("invalid upload identity metadata: %w", err)
		}
		if err := validateUploadIdentityState(identity, bucket, object, versionID, bucketState.versioning); err != nil {
			return err
		}
	}
	if hasEventHold {
		if !bucketState.lockEnabled {
			return errors.New("event-hold metadata requires enabled bucket Object Lock")
		}
		if _, err := objectlock.DecodeEventHoldState(rawEventHold); err != nil {
			return fmt.Errorf("invalid event-hold metadata: %w", err)
		}
	}
	if hasPartState && !hasChecksum {
		return errors.New("part checksum metadata requires checksum metadata")
	}
	if hasChecksum && hasPartState {
		if final.Algorithm != state.Algorithm || final.Type != state.Type {
			return errors.New("checksum metadata and part checksum metadata disagree on algorithm or type")
		}
		if len(state.Parts) == 0 {
			return errors.New("completed object part checksum metadata has no parts")
		}
		numbers := make([]int, len(state.Parts))
		var total int64
		for i, part := range state.Parts {
			if part.Number != i+1 {
				return fmt.Errorf("completed part checksum sequence is not consecutive: part %d at position %d", part.Number, i)
			}
			if part.Size < 0 || part.Size > int64(^uint64(0)>>1)-total {
				return fmt.Errorf("invalid part checksum size for part %d", part.Number)
			}
			total += part.Size
			numbers[i] = part.Number
		}
		if total != layout.logicalSize {
			return fmt.Errorf("part checksum sizes total %d != logical object size %d", total, layout.logicalSize)
		}
		computed, _, err := state.Finalize(numbers)
		if err != nil {
			return fmt.Errorf("part checksum state finalization: %w", err)
		}
		if computed.Algorithm != final.Algorithm || computed.Type != final.Type || computed.Digest != final.Digest {
			return errors.New("checksum metadata digest does not match part checksum metadata")
		}
		if err := validatePartStateShape(obj, layout, state, hasMarker); err != nil {
			return err
		}
	}
	if hasChecksum && !hasPartState {
		if final.Type == checksum.COMPOSITE {
			return errors.New("composite checksum metadata requires part checksum metadata")
		}
		if hasMarker {
			return errors.New("logical part state marker requires part checksum metadata")
		}
		if final.Type == checksum.FULL_OBJECT {
			if len(obj.PartNumbers) > 1 {
				return errors.New("full-object checksum metadata without part checksum metadata cannot describe multiple physical parts")
			}
			if len(obj.PartNumbers) == 1 {
				if obj.PartNumbers[0] != 1 || layout.logicalPartSizes[0] != layout.logicalSize {
					return errors.New("full-object checksum metadata without part checksum metadata does not match logical object size")
				}
			}
			if final.Algorithm.SupportsFullObject() && hasIdentity {
				return errors.New("full-object checksum metadata with upload identity requires part checksum metadata")
			}
		}
	}
	if hasMarker {
		if !hasPartState {
			return errors.New("logical part state marker requires part checksum metadata")
		}
		if rawMarker != checksum.LogicalPartStateMarker(rawPartState) {
			return errors.New("logical part state marker does not match part checksum metadata")
		}
		if len(state.Parts) > 1 && !hasIdentity {
			return errors.New("multi-part logical part state marker requires upload identity metadata")
		}
	}
	return nil
}

func validatePartStateShape(obj *xl2.Object, layout objectLayout, state checksum.PartState, marked bool) error {
	n := len(obj.PartNumbers)
	if n != len(layout.logicalPartSizes) {
		return errors.New("object physical part layout does not match logical part sizes")
	}
	if marked {
		switch {
		case n > 1:
			if len(state.Parts) != n {
				return fmt.Errorf("marked logical part state has %d parts, physical object has %d", len(state.Parts), n)
			}
			for i := 0; i < n; i++ {
				if state.Parts[i].Number != obj.PartNumbers[i] || state.Parts[i].Size != layout.logicalPartSizes[i] {
					return fmt.Errorf("marked logical part state part %d does not match physical part %d", state.Parts[i].Number, obj.PartNumbers[i])
				}
			}
		case n == 1:
			if obj.PartNumbers[0] != 1 || layout.logicalPartSizes[0] != layout.logicalSize {
				return errors.New("marked logical part state with one physical part requires part 1 covering the whole logical object size")
			}
		}
		return nil
	}
	switch {
	case n > 0:
		if len(state.Parts) != n {
			return fmt.Errorf("logical part state has %d parts, physical object has %d", len(state.Parts), n)
		}
		for i := 0; i < n; i++ {
			if state.Parts[i].Number != obj.PartNumbers[i] || state.Parts[i].Size != layout.logicalPartSizes[i] {
				return fmt.Errorf("logical part state part %d does not match physical part %d", state.Parts[i].Number, obj.PartNumbers[i])
			}
		}
	case n == 0:
		if state.Type != checksum.FULL_OBJECT {
			return errors.New("composite logical part state requires physical parts")
		}
		if len(state.Parts) != 1 || state.Parts[0].Number != 1 || state.Parts[0].Size != layout.logicalSize {
			return errors.New("logical part state without physical parts must describe part 1 covering the whole logical object size")
		}
	}
	return nil
}

func validateUploadIdentityState(identity checksum.UploadIdentity, bucket, object string, versionID [16]byte, versioning bucketVersioningState) error {
	if !identity.Completed {
		return errors.New("upload identity metadata is not completed")
	}
	if identity.Bucket != bucket || identity.Object != object {
		return fmt.Errorf("upload identity metadata refers to %s/%s, want %s/%s", identity.Bucket, identity.Object, bucket, object)
	}
	if versionID == ([16]byte{}) {
		switch versioning {
		case bucketVersioningUnversioned:
			if identity.VersionID != "" || identity.NullVersion {
				return fmt.Errorf("upload identity version %q/null=%v must use the empty unversioned form for an unversioned bucket", identity.VersionID, identity.NullVersion)
			}
		case bucketVersioningEnabled, bucketVersioningSuspended:
			if identity.VersionID != "null" || !identity.NullVersion {
				return fmt.Errorf("upload identity version %q/null=%v must use the literal null form for a versioned or suspended bucket", identity.VersionID, identity.NullVersion)
			}
		default:
			return errors.New("invalid converted bucket versioning state")
		}
		return nil
	}
	want := hexUUID(versionID)
	if identity.NullVersion || identity.VersionID != want {
		return fmt.Errorf("upload identity version %q/null=%v does not match object version %s", identity.VersionID, identity.NullVersion, want)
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
