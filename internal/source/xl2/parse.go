// SPDX-License-Identifier: AGPL-3.0-only
// MinIO-derived AGPLv3 material: format/signature/default definitions adapted from
// MinIO, Inc. (https://github.com/minio/minio),
// commit 7aac2a2c5b7c882e68c1ce017d8256be2feea27f, GNU AGPLv3.

package xl2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/cespare/xxhash/v2"
	"github.com/tinylib/msgp/msgp"
)

const (
	SourceMajor = 1
	SourceMinor = 3
)

func Parse(data []byte) (*Meta, error) {
	if len(data) < 9 || !bytes.Equal(data[:4], []byte("XL2 ")) {
		return nil, errors.New("xl2: invalid header magic")
	}
	major := binary.LittleEndian.Uint16(data[4:6])
	minor := binary.LittleEndian.Uint16(data[6:8])
	if major != SourceMajor || minor != SourceMinor {
		return nil, fmt.Errorf("xl2: unsupported version %d.%d", major, minor)
	}
	rest := data[8:]
	if len(rest) < 5 || rest[0] != 0xc6 {
		return nil, errors.New("xl2: metadata block must be msgpack bin32")
	}
	metaLen := binary.BigEndian.Uint32(rest[1:5])
	rest = rest[5:]
	if uint64(metaLen) > uint64(len(rest)) {
		return nil, errors.New("xl2: truncated metadata block")
	}
	metaBlock := rest[:metaLen]
	rest = rest[metaLen:]
	if len(rest) < 5 || rest[0] != 0xce {
		return nil, errors.New("xl2: metadata checksum must be msgpack uint32")
	}
	wantCRC := binary.BigEndian.Uint32(rest[1:5])
	rest = rest[5:]
	if got := uint32(xxhash.Sum64(metaBlock)); got != wantCRC {
		return nil, fmt.Errorf("xl2: metadata checksum mismatch: got 0x%x want 0x%x", got, wantCRC)
	}
	inline, err := parseInline(rest)
	if err != nil {
		return nil, err
	}
	entries, err := parseIndexed(metaBlock, inline)
	if err != nil {
		return nil, err
	}
	return &Meta{Entries: entries, Inline: inline}, nil
}

func parseIndexed(metaBlock []byte, inline map[string][]byte) ([]Entry, error) {
	rest := metaBlock
	hdrVer, rest, err := msgp.ReadUint8Bytes(rest)
	if err != nil {
		return nil, fmt.Errorf("xl2: header version: %w", err)
	}
	if hdrVer != 3 {
		return nil, fmt.Errorf("xl2: unsupported header version %d", hdrVer)
	}
	metaVer, rest, err := msgp.ReadUint8Bytes(rest)
	if err != nil {
		return nil, fmt.Errorf("xl2: metadata version: %w", err)
	}
	if metaVer != 3 {
		return nil, fmt.Errorf("xl2: unsupported metadata version %d", metaVer)
	}
	count, rest, err := msgp.ReadIntBytes(rest)
	if err != nil {
		return nil, fmt.Errorf("xl2: version count: %w", err)
	}
	if count < 0 || uint64(count) > uint64(len(rest)) {
		return nil, fmt.Errorf("xl2: invalid version count %d", count)
	}
	entries := make([]Entry, 0, count)
	seenIDs := make(map[[16]byte]struct{}, count)
	for i := 0; i < count; i++ {
		var hdrBytes []byte
		hdrBytes, rest, err = msgp.ReadBytesZC(rest)
		if err != nil {
			return nil, fmt.Errorf("xl2: entry %d header: %w", i, err)
		}
		var payload []byte
		payload, rest, err = msgp.ReadBytesZC(rest)
		if err != nil {
			return nil, fmt.Errorf("xl2: entry %d payload: %w", i, err)
		}
		header, err := parseHeader(hdrBytes)
		if err != nil {
			return nil, fmt.Errorf("xl2: entry %d header: %w", i, err)
		}
		version, err := parseVersion(payload)
		if err != nil {
			return nil, fmt.Errorf("xl2: entry %d payload: %w", i, err)
		}
		if err := validateHeaderPayload(header, version, inline); err != nil {
			return nil, fmt.Errorf("xl2: entry %d: %w", i, err)
		}
		if _, ok := seenIDs[header.VersionID]; ok {
			return nil, fmt.Errorf("xl2: duplicate version id %x", header.VersionID)
		}
		seenIDs[header.VersionID] = struct{}{}
		entries = append(entries, Entry{Header: header, Version: version})
	}
	if len(rest) != 0 {
		return nil, errors.New("xl2: trailing metadata bytes")
	}
	inlineEntries := make(map[string]Entry, len(entries))
	for _, entry := range entries {
		key := versionKey(entry.Header.VersionID)
		if entry.Header.Flags&0x04 != 0 {
			inlineEntries[key] = entry
		}
	}
	for key := range inline {
		entry, ok := inlineEntries[key]
		if !ok {
			return nil, fmt.Errorf("xl2: orphan inline key %q", key)
		}
		if entry.Version.Object == nil {
			return nil, fmt.Errorf("xl2: inline data attached to non-object version %s", key)
		}
	}
	for key := range inlineEntries {
		if _, ok := inline[key]; !ok {
			return nil, fmt.Errorf("xl2: missing inline data for version %s", key)
		}
	}
	return entries, nil
}

func parseHeader(data []byte) (Header, error) {
	var h Header
	rest := data
	arrayLen, rest, err := msgp.ReadArrayHeaderBytes(rest)
	if err != nil {
		return h, err
	}
	if arrayLen != 7 {
		return h, fmt.Errorf("header tuple length %d, want 7", arrayLen)
	}
	rest, err = msgp.ReadExactBytes(rest, h.VersionID[:])
	if err != nil {
		return h, err
	}
	h.ModTime, rest, err = msgp.ReadInt64Bytes(rest)
	if err != nil {
		return h, err
	}
	rest, err = msgp.ReadExactBytes(rest, h.Signature[:])
	if err != nil {
		return h, err
	}
	h.Type, rest, err = msgp.ReadUint8Bytes(rest)
	if err != nil {
		return h, err
	}
	h.Flags, rest, err = msgp.ReadUint8Bytes(rest)
	if err != nil {
		return h, err
	}
	h.EcN, rest, err = msgp.ReadUint8Bytes(rest)
	if err != nil {
		return h, err
	}
	h.EcM, rest, err = msgp.ReadUint8Bytes(rest)
	if err != nil {
		return h, err
	}
	if len(rest) != 0 {
		return h, errors.New("trailing header bytes")
	}
	return h, nil
}

func parseVersion(data []byte) (Version, error) {
	var v Version
	rest := data
	count, rest, err := msgp.ReadMapHeaderBytes(rest)
	if err != nil {
		return v, err
	}
	if uint64(count) > uint64(len(rest)) {
		return v, fmt.Errorf("invalid payload map count %d", count)
	}
	seen := make(map[string]struct{}, count)
	hasType := false
	for i := uint32(0); i < count; i++ {
		var key []byte
		key, rest, err = msgp.ReadMapKeyZC(rest)
		if err != nil {
			return v, err
		}
		ks := string(key)
		if _, dup := seen[ks]; dup {
			return v, fmt.Errorf("duplicate payload field %q", ks)
		}
		seen[ks] = struct{}{}
		switch ks {
		case "Type":
			v.Type, rest, err = msgp.ReadUint8Bytes(rest)
			hasType = true
		case "V1Obj":
			if !msgp.IsNil(rest) {
				return v, errors.New("legacy V1Obj is unsupported")
			}
			rest = rest[1:]
		case "V2Obj":
			if msgp.IsNil(rest) {
				return v, errors.New("nil V2Obj")
			}
			var obj *Object
			obj, rest, err = parseObject(rest)
			v.Object = obj
		case "DelObj":
			if msgp.IsNil(rest) {
				return v, errors.New("nil DelObj")
			}
			var dm *DeleteMarker
			dm, rest, err = parseDeleteMarker(rest)
			v.DeleteMarker = dm
		case "v":
			v.WrittenByVersion, rest, err = msgp.ReadUint64Bytes(rest)
		default:
			return v, fmt.Errorf("unknown payload field %q", ks)
		}
		if err != nil {
			return v, fmt.Errorf("field %s: %w", ks, err)
		}
	}
	if len(rest) != 0 {
		return v, errors.New("trailing payload bytes")
	}
	if !hasType {
		return v, errors.New("missing Type field")
	}
	if _, ok := seen["v"]; !ok {
		return v, errors.New("missing v field")
	}
	if v.WrittenByVersion != 0 && (v.WrittenByVersion < 1500000000 || v.WrittenByVersion > 4102444800) {
		return v, fmt.Errorf("implausible source written-by version %d", v.WrittenByVersion)
	}
	switch v.Type {
	case 1:
		if v.Object == nil || v.DeleteMarker != nil {
			return v, errors.New("ObjectType union mismatch")
		}
	case 2:
		if v.DeleteMarker == nil || v.Object != nil {
			return v, errors.New("DeleteType union mismatch")
		}
	default:
		return v, fmt.Errorf("unsupported version type %d", v.Type)
	}
	return v, nil
}

func parseObject(data []byte) (*Object, []byte, error) {
	obj := &Object{}
	rest := data
	count, rest, err := msgp.ReadMapHeaderBytes(rest)
	if err != nil {
		return nil, nil, err
	}
	if uint64(count) > uint64(len(rest)) {
		return nil, nil, fmt.Errorf("invalid object map count %d", count)
	}
	seen := make(map[string]struct{}, count)
	required := map[string]bool{
		"ID": false, "DDir": false, "EcAlgo": false, "EcM": false, "EcN": false,
		"EcBSize": false, "EcIndex": false, "EcDist": false, "CSumAlgo": false,
		"PartNums": false, "PartETags": false, "PartSizes": false, "PartASizes": false,
		"Size": false, "MTime": false, "MetaSys": false, "MetaUsr": false,
	}
	for i := uint32(0); i < count; i++ {
		var key []byte
		key, rest, err = msgp.ReadMapKeyZC(rest)
		if err != nil {
			return nil, nil, err
		}
		ks := string(key)
		if _, dup := seen[ks]; dup {
			return nil, nil, fmt.Errorf("duplicate object field %q", ks)
		}
		seen[ks] = struct{}{}
		if _, ok := required[ks]; ok {
			required[ks] = true
		}
		switch ks {
		case "ID":
			rest, err = msgp.ReadExactBytes(rest, obj.VersionID[:])
		case "DDir":
			rest, err = msgp.ReadExactBytes(rest, obj.DataDir[:])
		case "EcAlgo":
			obj.ErasureAlgorithm, rest, err = msgp.ReadUint8Bytes(rest)
		case "EcM":
			obj.ErasureM, rest, err = msgp.ReadIntBytes(rest)
		case "EcN":
			obj.ErasureN, rest, err = msgp.ReadIntBytes(rest)
		case "EcBSize":
			obj.ErasureBlockSize, rest, err = msgp.ReadInt64Bytes(rest)
		case "EcIndex":
			obj.ErasureIndex, rest, err = msgp.ReadIntBytes(rest)
		case "EcDist":
			obj.ErasureDist, rest, err = readUint8Array(rest)
		case "CSumAlgo":
			obj.BitrotChecksumAlgo, rest, err = msgp.ReadUint8Bytes(rest)
		case "PartNums":
			obj.PartNumbers, rest, err = readIntArray(rest)
		case "PartETags":
			obj.PartETags, rest, err = readStringArray(rest)
		case "PartSizes":
			obj.PartSizes, rest, err = readInt64Array(rest)
		case "PartASizes":
			obj.PartActualSizes, rest, err = readInt64Array(rest)
		case "PartIdx":
			obj.PartIndices, rest, err = readBytesArray(rest)
		case "Size":
			obj.Size, rest, err = msgp.ReadInt64Bytes(rest)
		case "MTime":
			obj.ModTime, rest, err = msgp.ReadInt64Bytes(rest)
		case "MetaSys":
			obj.MetaSys, rest, err = readBytesMap(rest)
		case "MetaUsr":
			obj.MetaUser, rest, err = readStringMap(rest)
		default:
			return nil, nil, fmt.Errorf("unknown object field %q", ks)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("field %s: %w", ks, err)
		}
	}
	for name, present := range required {
		if !present {
			return nil, nil, fmt.Errorf("missing object field %q", name)
		}
	}
	if obj.ModTime <= 0 || obj.Size < 0 || obj.ErasureM <= 0 || obj.ErasureN <= 0 ||
		obj.ErasureBlockSize <= 0 || len(obj.ErasureDist) != obj.ErasureM+obj.ErasureN {
		return nil, nil, errors.New("invalid object fields")
	}
	if obj.PartIndices != nil && len(obj.PartIndices) != len(obj.PartNumbers) {
		return nil, nil, errors.New("PartIdx length mismatch")
	}
	return obj, rest, nil
}

func parseDeleteMarker(data []byte) (*DeleteMarker, []byte, error) {
	dm := &DeleteMarker{}
	rest := data
	count, rest, err := msgp.ReadMapHeaderBytes(rest)
	if err != nil {
		return nil, nil, err
	}
	if uint64(count) > uint64(len(rest)) {
		return nil, nil, fmt.Errorf("invalid delete marker map count %d", count)
	}
	seen := make(map[string]struct{}, count)
	for i := uint32(0); i < count; i++ {
		var key []byte
		key, rest, err = msgp.ReadMapKeyZC(rest)
		if err != nil {
			return nil, nil, err
		}
		ks := string(key)
		if _, dup := seen[ks]; dup {
			return nil, nil, fmt.Errorf("duplicate delete marker field %q", ks)
		}
		seen[ks] = struct{}{}
		switch ks {
		case "ID":
			rest, err = msgp.ReadExactBytes(rest, dm.VersionID[:])
		case "MTime":
			dm.ModTime, rest, err = msgp.ReadInt64Bytes(rest)
		case "MetaSys":
			dm.MetaSys, rest, err = readBytesMap(rest)
		default:
			return nil, nil, fmt.Errorf("unknown delete marker field %q", ks)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	if _, ok := seen["ID"]; !ok {
		return nil, nil, errors.New("missing ID")
	}
	if _, ok := seen["MTime"]; !ok {
		return nil, nil, errors.New("missing MTime")
	}
	if dm.ModTime <= 0 {
		return nil, nil, errors.New("invalid delete marker modtime")
	}
	return dm, rest, nil
}

func parseInline(data []byte) (map[string][]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}
	if data[0] != 1 {
		return nil, fmt.Errorf("xl2: unsupported inline version %d", data[0])
	}
	rest := data[1:]
	count, rest, err := msgp.ReadMapHeaderBytes(rest)
	if err != nil {
		return nil, fmt.Errorf("xl2: inline map: %w", err)
	}
	if uint64(count) > uint64(len(rest)) {
		return nil, fmt.Errorf("xl2: invalid inline map count %d", count)
	}
	out := make(map[string][]byte, count)
	for i := uint32(0); i < count; i++ {
		var key []byte
		key, rest, err = msgp.ReadMapKeyZC(rest)
		if err != nil {
			return nil, fmt.Errorf("xl2: inline key: %w", err)
		}
		if len(key) == 0 {
			return nil, errors.New("xl2: empty inline key")
		}
		if _, dup := out[string(key)]; dup {
			return nil, fmt.Errorf("xl2: duplicate inline key %q", string(key))
		}
		var value []byte
		value, rest, err = msgp.ReadBytesZC(rest)
		if err != nil {
			return nil, fmt.Errorf("xl2: inline value: %w", err)
		}
		out[string(key)] = append([]byte(nil), value...)
	}
	if len(rest) != 0 {
		return nil, errors.New("xl2: trailing inline bytes")
	}
	return out, nil
}

func validateHeaderPayload(h Header, v Version, inline map[string][]byte) error {
	if h.Type != v.Type {
		return fmt.Errorf("header type %d != payload type %d", h.Type, v.Type)
	}
	var id [16]byte
	var modTime int64
	var metaSys map[string][]byte
	var metaUser map[string]string
	switch v.Type {
	case 1:
		if v.Object == nil {
			return errors.New("missing object")
		}
		id = v.Object.VersionID
		modTime = v.Object.ModTime
		metaSys = v.Object.MetaSys
		metaUser = v.Object.MetaUser
		if h.EcM != uint8(v.Object.ErasureM) || h.EcN != uint8(v.Object.ErasureN) {
			return fmt.Errorf("header erasure %d/%d != payload %d/%d", h.EcM, h.EcN, v.Object.ErasureM, v.Object.ErasureN)
		}
		if v.Object.ErasureM > 255 || v.Object.ErasureN > 255 {
			return errors.New("erasure geometry exceeds uint8")
		}
	case 2:
		if v.DeleteMarker == nil {
			return errors.New("missing delete marker")
		}
		id = v.DeleteMarker.VersionID
		modTime = v.DeleteMarker.ModTime
		metaSys = v.DeleteMarker.MetaSys
		if h.EcM != 0 || h.EcN != 0 {
			return errors.New("delete marker header has erasure blocks")
		}
	}
	if h.VersionID != id {
		return errors.New("header version id mismatch")
	}
	if h.ModTime != modTime {
		return errors.New("header modtime mismatch")
	}
	if h.Flags&^uint8(0x07) != 0 {
		return fmt.Errorf("unknown source flags 0x%x", h.Flags)
	}
	if h.Flags&0x01 != 0 {
		return errors.New("free-version flags are unsupported")
	}
	if v.Type == 2 && h.Flags != 0 {
		return fmt.Errorf("delete marker has non-zero flags 0x%x", h.Flags)
	}
	hasInlineKey := false
	for k := range metaSys {
		if equalFold(k, "x-minio-internal-inline-data") {
			hasInlineKey = true
			break
		}
	}
	if (h.Flags&0x04 != 0) != hasInlineKey {
		return errors.New("inline flag does not match inline metadata key")
	}
	key := versionKey(h.VersionID)
	if hasInlineKey {
		if _, ok := inline[key]; !ok {
			return fmt.Errorf("inline data missing for version %s", key)
		}
	}
	// Reject reserved/wrapped prefixes in source MetaUser at parse time.
	for k := range metaUser {
		lower := lowerString(k)
		if hasAnyPrefix(lower, "x-minio-internal-", "x-openstor-internal-", "x-amz-meta-x-minio-internal-", "x-amz-meta-x-openstor-internal-") {
			return fmt.Errorf("reserved metadata key in MetaUser: %q", k)
		}
	}
	if err := validateSignature(h, v); err != nil {
		return err
	}
	return nil
}

func versionKey(id [16]byte) string {
	var zero [16]byte
	if id == zero {
		return "null"
	}
	const hex = "0123456789abcdef"
	out := make([]byte, 36)
	pos := 0
	for i, b := range id {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out[pos] = '-'
			pos++
		}
		out[pos] = hex[b>>4]
		out[pos+1] = hex[b&0x0f]
		pos += 2
	}
	return string(out)
}

func lowerString(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

func equalFold(a, b string) bool { return lowerString(a) == lowerString(b) }

func hasAnyPrefix(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if len(s) >= len(p) && s[:len(p)] == p {
			return true
		}
	}
	return false
}

func readUint8Array(data []byte) ([]uint8, []byte, error) {
	count, rest, err := msgp.ReadArrayHeaderBytes(data)
	if err != nil {
		return nil, nil, err
	}
	if uint64(count) > uint64(len(rest)) {
		return nil, nil, fmt.Errorf("array count %d exceeds input", count)
	}
	out := make([]uint8, count)
	for i := range out {
		out[i], rest, err = msgp.ReadUint8Bytes(rest)
		if err != nil {
			return nil, nil, err
		}
	}
	return out, rest, nil
}

func readIntArray(data []byte) ([]int, []byte, error) {
	count, rest, err := msgp.ReadArrayHeaderBytes(data)
	if err != nil {
		return nil, nil, err
	}
	if uint64(count) > uint64(len(rest)) {
		return nil, nil, fmt.Errorf("array count %d exceeds input", count)
	}
	out := make([]int, count)
	for i := range out {
		out[i], rest, err = msgp.ReadIntBytes(rest)
		if err != nil {
			return nil, nil, err
		}
	}
	return out, rest, nil
}

func readInt64Array(data []byte) ([]int64, []byte, error) {
	if msgp.IsNil(data) {
		return nil, data[1:], nil
	}
	count, rest, err := msgp.ReadArrayHeaderBytes(data)
	if err != nil {
		return nil, nil, err
	}
	if uint64(count) > uint64(len(rest)) {
		return nil, nil, fmt.Errorf("array count %d exceeds input", count)
	}
	out := make([]int64, count)
	for i := range out {
		out[i], rest, err = msgp.ReadInt64Bytes(rest)
		if err != nil {
			return nil, nil, err
		}
	}
	return out, rest, nil
}

func readStringArray(data []byte) ([]string, []byte, error) {
	if msgp.IsNil(data) {
		return nil, data[1:], nil
	}
	count, rest, err := msgp.ReadArrayHeaderBytes(data)
	if err != nil {
		return nil, nil, err
	}
	if uint64(count) > uint64(len(rest)) {
		return nil, nil, fmt.Errorf("array count %d exceeds input", count)
	}
	out := make([]string, count)
	for i := range out {
		out[i], rest, err = msgp.ReadStringBytes(rest)
		if err != nil {
			return nil, nil, err
		}
	}
	return out, rest, nil
}

func readBytesArray(data []byte) ([][]byte, []byte, error) {
	if msgp.IsNil(data) {
		return nil, data[1:], nil
	}
	count, rest, err := msgp.ReadArrayHeaderBytes(data)
	if err != nil {
		return nil, nil, err
	}
	if uint64(count) > uint64(len(rest)) {
		return nil, nil, fmt.Errorf("array count %d exceeds input", count)
	}
	out := make([][]byte, count)
	for i := range out {
		out[i], rest, err = msgp.ReadBytesBytes(rest, nil)
		if err != nil {
			return nil, nil, err
		}
	}
	return out, rest, nil
}

func readBytesMap(data []byte) (map[string][]byte, []byte, error) {
	if msgp.IsNil(data) {
		return nil, data[1:], nil
	}
	count, rest, err := msgp.ReadMapHeaderBytes(data)
	if err != nil {
		return nil, nil, err
	}
	if uint64(count) > uint64(len(rest)) {
		return nil, nil, fmt.Errorf("map count %d exceeds input", count)
	}
	out := make(map[string][]byte, count)
	for i := uint32(0); i < count; i++ {
		var key []byte
		key, rest, err = msgp.ReadMapKeyZC(rest)
		if err != nil {
			return nil, nil, err
		}
		if _, dup := out[string(key)]; dup {
			return nil, nil, fmt.Errorf("duplicate map key %q", string(key))
		}
		var value []byte
		value, rest, err = msgp.ReadBytesBytes(rest, nil)
		if err != nil {
			return nil, nil, err
		}
		out[string(key)] = value
	}
	return out, rest, nil
}

func readStringMap(data []byte) (map[string]string, []byte, error) {
	if msgp.IsNil(data) {
		return nil, data[1:], nil
	}
	count, rest, err := msgp.ReadMapHeaderBytes(data)
	if err != nil {
		return nil, nil, err
	}
	if uint64(count) > uint64(len(rest)) {
		return nil, nil, fmt.Errorf("map count %d exceeds input", count)
	}
	out := make(map[string]string, count)
	for i := uint32(0); i < count; i++ {
		var key []byte
		key, rest, err = msgp.ReadMapKeyZC(rest)
		if err != nil {
			return nil, nil, err
		}
		if _, dup := out[string(key)]; dup {
			return nil, nil, fmt.Errorf("duplicate map key %q", string(key))
		}
		var value string
		value, rest, err = msgp.ReadStringBytes(rest)
		if err != nil {
			return nil, nil, err
		}
		out[string(key)] = value
	}
	return out, rest, nil
}
