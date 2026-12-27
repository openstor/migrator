// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openstor/migrator/internal/source/xl2"
	"github.com/openstor/openstor-kits/highwayhash"
	objectlock "github.com/openstor/openstor/pkg/bucket/object/lock"
	"github.com/openstor/openstor/pkg/migration"
	"github.com/openstor/openstor/pkg/osxl"
	"github.com/openstor/openstor/pkg/s3/checksum"
)

const (
	srcChecksumKey       = "x-minio-internal-s3-checksum-v1"
	srcPartStateKey      = "x-minio-internal-s3-part-checksums-v1"
	srcUploadIdentityKey = "x-minio-internal-s3-upload-identity-v1"
	srcLogicalPartsKey   = "x-minio-internal-s3-logical-parts-v1"
	srcEventHoldKey      = "x-minio-internal-s3-event-hold-v1"

	tgtChecksumKey       = "X-OpenStor-Internal-S3-Checksum-V1"
	tgtPartStateKey      = "X-OpenStor-Internal-S3-Part-Checksums-V1"
	tgtUploadIdentityKey = "X-OpenStor-Internal-S3-Upload-Identity-V1"
	tgtLogicalPartsKey   = "X-OpenStor-Internal-S3-Logical-Parts-V1"
	tgtEventHoldKey      = "X-OpenStor-Internal-s3-event-hold-v1"
)

const (
	validChecksumJSON = `{"version":1,"algorithm":"CRC32","type":"FULL_OBJECT","digest":"AAAAAA=="}`
	// Two zero-size logical parts keep the marker identity prerequisites active
	// while exercising a real inline zero-byte object conversion.
	validPartStateJSON = `{"version":1,"algorithm":"CRC32","type":"FULL_OBJECT","parts":[{"number":1,"size":0,"digest":"AAAAAA=="},{"number":2,"size":0,"digest":"AAAAAA=="}]}`
	validIdentityJSON  = `{"version":1,"uploadId":"upload-1","bucket":"mybucket","object":"obj","initiated":"2026-01-01T00:00:00Z","completed":true}`
	validEventHoldJSON = `{"Mode":"GOVERNANCE","State":"ON","Duration":{"Days":5},"ExplicitMin":"2026-01-01T00:00:00Z","HighWater":"2026-01-06T00:00:00Z","ReleasedAt":"0001-01-01T00:00:00Z"}`
)

func logicalMarker(partState string) string {
	sum := sha256.Sum256([]byte(partState))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func modernSourceMeta(metaSys map[string][]byte) []xl2.ObjectSource {
	sources := make([]xl2.ObjectSource, 4)
	for drive := 0; drive < 4; drive++ {
		copied := make(map[string][]byte, len(metaSys)+1)
		for k, v := range metaSys {
			copied[k] = append([]byte(nil), v...)
		}
		copied["x-minio-internal-inline-data"] = []byte("true")
		obj := &xl2.Object{
			VersionID:          [16]byte{},
			DataDir:            [16]byte{9},
			ErasureAlgorithm:   1,
			ErasureM:           2,
			ErasureN:           2,
			ErasureBlockSize:   10 << 20,
			ErasureIndex:       drive + 1,
			ErasureDist:        []uint8{1, 2, 3, 4},
			BitrotChecksumAlgo: 1,
			PartNumbers:        []int{1},
			PartETags:          []string{""},
			PartSizes:          []int64{0},
			PartActualSizes:    []int64{0},
			Size:               0,
			ModTime:            1767225600000000000,
			MetaSys:            copied,
			MetaUser:           map[string]string{"content-type": "application/octet-stream"},
		}
		entry := xl2.Entry{
			Header: xl2.Header{
				VersionID: [16]byte{},
				ModTime:   obj.ModTime,
				Type:      1,
				Flags:     0x04,
				EcN:       2,
				EcM:       2,
			},
			Version: xl2.Version{Type: 1, Object: obj},
		}
		sources[drive] = xl2.ObjectSource{
			DriveIndex: drive,
			Root:       "/unused",
			ObjectRel:  "mybucket/obj",
			Meta:       &xl2.Meta{Entries: []xl2.Entry{entry}, Inline: map[string][]byte{"null": {}}},
		}
	}
	return sources
}

func convertModernObjectWithState(t *testing.T, metaSys map[string][]byte, state bucketState) ([][]byte, error) {
	t.Helper()
	base := t.TempDir()
	drives := make([]Drive, 4)
	for i := range drives {
		root := filepath.Join(base, string(rune('a'+i)))
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		drives[i] = Drive{Index: i, Root: root}
	}
	metas, _, _, err := convertUserObject("mybucket/obj", "mybucket", "obj", modernSourceMeta(metaSys), drives, nil, state)
	return metas, err
}

func convertModernObject(t *testing.T, metaSys map[string][]byte) ([][]byte, error) {
	t.Helper()
	return convertModernObjectWithState(t, metaSys, bucketState{})
}

func decodeConvertedObject(t *testing.T, raw []byte) *osxl.Object {
	t.Helper()
	var meta osxl.Meta
	if err := meta.Load(raw); err != nil {
		t.Fatalf("load target metadata: %v", err)
	}
	if len(meta.Entries) != 1 {
		t.Fatalf("target entries = %d, want 1", len(meta.Entries))
	}
	version, err := osxl.DecodeEntry(meta.Entries[0])
	if err != nil {
		t.Fatalf("decode target entry: %v", err)
	}
	if version.Type != osxl.ObjectType || version.Object == nil {
		t.Fatalf("target version type = %d, want object", version.Type)
	}
	return version.Object
}

func TestModernStateMetadataRoundTripConversion(t *testing.T) {
	marker := logicalMarker(validPartStateJSON)
	source := map[string][]byte{
		srcChecksumKey:       []byte(validChecksumJSON),
		srcPartStateKey:      []byte(validPartStateJSON),
		srcUploadIdentityKey: []byte(validNullIdentityJSON),
		srcLogicalPartsKey:   []byte(marker),
		srcEventHoldKey:      []byte(validEventHoldJSON),
	}
	metas, err := convertModernObjectWithState(t, source, bucketState{lockEnabled: true, versioning: bucketVersioningEnabled})
	if err != nil {
		t.Fatalf("conversion rejected valid modern metadata: %v", err)
	}
	for drive, raw := range metas {
		obj := decodeConvertedObject(t, raw)
		for key, want := range map[string]string{
			tgtChecksumKey:       validChecksumJSON,
			tgtPartStateKey:      validPartStateJSON,
			tgtUploadIdentityKey: validNullIdentityJSON,
			tgtLogicalPartsKey:   marker,
			tgtEventHoldKey:      validEventHoldJSON,
		} {
			got, ok := obj.MetaSys[key]
			if !ok {
				t.Fatalf("drive %d missing target key %s (have %v)", drive, key, obj.MetaSys)
			}
			if string(got) != want {
				t.Fatalf("drive %d %s = %q, want %q", drive, key, got, want)
			}
		}
		if _, ok := obj.MetaSys["x-minio-internal-inline-data"]; ok {
			t.Fatalf("drive %d retained source inline sentinel", drive)
		}
		if _, ok := obj.MetaSys["x-openstor-internal-crc"]; ok {
			t.Fatalf("drive %d emitted unexpected crc metadata", drive)
		}
	}
}

func TestMinIOBitrotCRCNeverBecomesLogicalChecksumOrPassesThrough(t *testing.T) {
	if got, _, _, err := mapReservedKey("x-minio-internal-crc", []byte("opaque-bitrot-crc")); err == nil {
		t.Fatalf("x-minio-internal-crc accepted as %q; must fail closed and never become a logical checksum", got)
	}
	if _, err := mapObjectMetadata(map[string][]byte{"x-minio-internal-crc": []byte("opaque")}, nil); err == nil {
		t.Fatal("mapObjectMetadata accepted x-minio-internal-crc")
	}
	if _, err := convertModernObject(t, map[string][]byte{"x-minio-internal-crc": []byte("opaque")}); err == nil {
		t.Fatal("conversion accepted x-minio-internal-crc")
	}
}

func TestModernStateMetadataNonzeroLogicalSizeConversion(t *testing.T) {
	const magicKey = "\x4b\xe7\x34\xfa\x8e\x23\x8a\xcd\x26\x3e\x83\xe6\xbb\x96\x85\x52\x04\x0f\x93\x5d\xa3\x9f\x44\x14\x97\xe0\x9d\x13\x22\xde\x36\xa0"
	inlineForDrive := func(drive int) []byte {
		shard := []byte{byte(drive + 1), 0x11, 0x22, 0x33}
		h, err := highwayhash.New([]byte(magicKey))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = h.Write(shard)
		out := append([]byte(nil), h.Sum(nil)...)
		return append(out, shard...)
	}
	partDigest := func(seed byte) []byte {
		return []byte{seed, 0x01, 0x02, 0x03}
	}
	partState := checksum.PartState{
		Algorithm: checksum.CRC32,
		Type:      checksum.FULL_OBJECT,
		Parts: []checksum.PartChecksum{
			{Number: 1, Size: 4, Digest: partDigest(0x10)},
			{Number: 2, Size: 4, Digest: partDigest(0x20)},
		},
	}
	final, _, err := partState.Finalize([]int{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	encodedChecksum, err := checksum.EncodeChecksumMetadata(final)
	if err != nil {
		t.Fatal(err)
	}
	encodedParts, err := checksum.EncodePartState(partState)
	if err != nil {
		t.Fatal(err)
	}
	metaSys := map[string][]byte{
		srcChecksumKey:       []byte(encodedChecksum),
		srcPartStateKey:      []byte(encodedParts),
		srcUploadIdentityKey: []byte(validNullIdentityJSON),
		srcLogicalPartsKey:   []byte(logicalMarker(encodedParts)),
		srcEventHoldKey:      []byte(validEventHoldJSON),
	}
	sources := make([]xl2.ObjectSource, 4)
	for drive := 0; drive < 4; drive++ {
		copied := make(map[string][]byte, len(metaSys)+1)
		for k, v := range metaSys {
			copied[k] = append([]byte(nil), v...)
		}
		copied["x-minio-internal-inline-data"] = []byte("true")
		obj := &xl2.Object{
			VersionID:          [16]byte{},
			DataDir:            [16]byte{9},
			ErasureAlgorithm:   1,
			ErasureM:           2,
			ErasureN:           2,
			ErasureBlockSize:   10 << 20,
			ErasureIndex:       drive + 1,
			ErasureDist:        []uint8{1, 2, 3, 4},
			BitrotChecksumAlgo: 1,
			PartNumbers:        []int{1},
			PartETags:          []string{""},
			PartSizes:          []int64{8},
			PartActualSizes:    []int64{8},
			Size:               8,
			ModTime:            1767225600000000000,
			MetaSys:            copied,
			MetaUser:           map[string]string{"content-type": "application/octet-stream"},
		}
		sources[drive] = xl2.ObjectSource{
			DriveIndex: drive,
			Root:       "/unused",
			ObjectRel:  "mybucket/obj",
			Meta: &xl2.Meta{Entries: []xl2.Entry{{
				Header:  xl2.Header{VersionID: [16]byte{}, ModTime: obj.ModTime, Type: 1, Flags: 0x04, EcN: 2, EcM: 2},
				Version: xl2.Version{Type: 1, Object: obj},
			}}, Inline: map[string][]byte{"null": inlineForDrive(drive)}},
		}
	}
	base := t.TempDir()
	drives := make([]Drive, 4)
	for i := range drives {
		root := filepath.Join(base, string(rune('a'+i)))
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		drives[i] = Drive{Index: i, Root: root}
	}
	metas, _, _, err := convertUserObject("mybucket/obj", "mybucket", "obj", sources, drives, nil, bucketState{lockEnabled: true, versioning: bucketVersioningEnabled})
	if err != nil {
		t.Fatalf("nonzero state conversion failed: %v", err)
	}
	obj := decodeConvertedObject(t, metas[0])
	if string(obj.MetaSys[tgtChecksumKey]) != encodedChecksum || string(obj.MetaSys[tgtPartStateKey]) != encodedParts {
		t.Fatalf("nonzero checksum state changed: %v", obj.MetaSys)
	}
	if string(obj.MetaSys[tgtLogicalPartsKey]) != logicalMarker(encodedParts) {
		t.Fatalf("logical marker changed: %q", obj.MetaSys[tgtLogicalPartsKey])
	}
	if _, err := objectlock.DecodeEventHoldState(string(obj.MetaSys[tgtEventHoldKey])); err != nil {
		t.Fatalf("target event-hold metadata invalid: %v", err)
	}
}

func TestModernMetadataRejectsVersionedIdentityMismatch(t *testing.T) {
	sources := modernSourceMeta(map[string][]byte{
		srcUploadIdentityKey: []byte(`{"version":1,"uploadId":"u","bucket":"mybucket","object":"obj","versionId":"11111111-1111-4111-8111-111111111111","initiated":"2026-01-01T00:00:00Z","completed":true}`),
	})
	for drive := range sources {
		sources[drive].Meta.Entries[0].Header.VersionID = [16]byte{2}
		sources[drive].Meta.Entries[0].Version.Object.VersionID = [16]byte{2}
	}
	base := t.TempDir()
	drives := make([]Drive, 4)
	for i := range drives {
		root := filepath.Join(base, string(rune('a'+i)))
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		drives[i] = Drive{Index: i, Root: root}
	}
	if _, _, _, err := convertUserObject("mybucket/obj", "mybucket", "obj", sources, drives, nil, bucketState{}); err == nil {
		t.Fatal("conversion accepted upload identity version mismatch")
	}
}

func TestModernMetadataRejectsUnsupportedChecksumForms(t *testing.T) {
	cases := map[string]map[string][]byte{
		"checksum-unknown-field": {
			srcChecksumKey: []byte(`{"version":1,"algorithm":"CRC32","type":"FULL_OBJECT","digest":"AAAAAA==","extra":true}`),
		},
		"checksum-unsupported-version": {
			srcChecksumKey: []byte(`{"version":2,"algorithm":"CRC32","type":"FULL_OBJECT","digest":"AAAAAA=="}`),
		},
		"checksum-unsupported-algorithm": {
			srcChecksumKey: []byte(`{"version":1,"algorithm":"CRC64NVME","type":"COMPOSITE","digest":"AAAAAAAAAAA=-1"}`),
		},
		"checksum-invalid-digest": {
			srcChecksumKey: []byte(`{"version":1,"algorithm":"CRC32","type":"FULL_OBJECT","digest":"bad"}`),
		},
		"part-state-invalid-json": {
			srcChecksumKey:  []byte(validChecksumJSON),
			srcPartStateKey: []byte(`{"version":1,"algorithm":"CRC32","type":"FULL_OBJECT","parts":`),
		},
		"part-state-without-checksum": {
			srcPartStateKey: []byte(validPartStateJSON),
		},
		"checksum-part-state-mismatch": {
			srcChecksumKey:  []byte(`{"version":1,"algorithm":"CRC32C","type":"FULL_OBJECT","digest":"AAAAAA=="}`),
			srcPartStateKey: []byte(validPartStateJSON),
		},
		"checksum-digest-mismatch": {
			srcChecksumKey:  []byte(`{"version":1,"algorithm":"CRC32","type":"FULL_OBJECT","digest":"AQAAAA=="}`),
			srcPartStateKey: []byte(validPartStateJSON),
		},
		"part-state-non-consecutive": {
			srcChecksumKey:  []byte(validChecksumJSON),
			srcPartStateKey: []byte(`{"version":1,"algorithm":"CRC32","type":"FULL_OBJECT","parts":[{"number":1,"size":0,"digest":"AAAAAA=="},{"number":3,"size":0,"digest":"AAAAAA=="}]}`),
		},
		"upload-identity-incomplete": {
			srcUploadIdentityKey: []byte(`{"version":1,"uploadId":"u","bucket":"mybucket","object":"obj","initiated":"2026-01-01T00:00:00Z","completed":false}`),
		},
		"upload-identity-wrong-object": {
			srcUploadIdentityKey: []byte(`{"version":1,"uploadId":"u","bucket":"mybucket","object":"other","initiated":"2026-01-01T00:00:00Z","completed":true}`),
		},
		"upload-identity-wrong-bucket": {
			srcUploadIdentityKey: []byte(`{"version":1,"uploadId":"u","bucket":"other","object":"obj","initiated":"2026-01-01T00:00:00Z","completed":true}`),
		},
		"upload-identity-bad-null-state": {
			srcUploadIdentityKey: []byte(`{"version":1,"uploadId":"u","bucket":"mybucket","object":"obj","versionId":"null","initiated":"2026-01-01T00:00:00Z","completed":true}`),
		},
		"logical-marker-without-part-state": {
			srcLogicalPartsKey: []byte(logicalMarker(validPartStateJSON)),
		},
		"logical-marker-hash-mismatch": {
			srcChecksumKey:       []byte(validChecksumJSON),
			srcPartStateKey:      []byte(validPartStateJSON),
			srcUploadIdentityKey: []byte(validIdentityJSON),
			srcLogicalPartsKey:   []byte(logicalMarker("different")),
		},
		"logical-marker-missing-identity": {
			srcChecksumKey:     []byte(validChecksumJSON),
			srcPartStateKey:    []byte(validPartStateJSON),
			srcLogicalPartsKey: []byte(logicalMarker(validPartStateJSON)),
		},
		"logical-marker-incomplete-identity": {
			srcChecksumKey:       []byte(validChecksumJSON),
			srcPartStateKey:      []byte(validPartStateJSON),
			srcUploadIdentityKey: []byte(`{"version":1,"uploadId":"u","bucket":"mybucket","object":"obj","initiated":"2026-01-01T00:00:00Z","completed":false}`),
			srcLogicalPartsKey:   []byte(logicalMarker(validPartStateJSON)),
		},
		"minio-multipart-checksum-marker": {
			"x-minio-multipart-checksum":      []byte("CRC32"),
			"x-minio-multipart-checksum-type": []byte("FULL_OBJECT"),
		},
		"source-openstor-prefixed-key": {
			tgtChecksumKey: []byte(validChecksumJSON),
		},
	}
	for name, metaSys := range cases {
		t.Run(name, func(t *testing.T) {
			metaUser := map[string]string(nil)
			if strings.Contains(name, "multipart-checksum-marker") {
				metaUser = map[string]string{
					"x-minio-multipart-checksum":      "CRC32",
					"x-minio-multipart-checksum-type": "FULL_OBJECT",
				}
				metaSys = nil
			}
			if metaUser != nil {
				if _, err := mapObjectMetadata(metaSys, metaUser); err == nil {
					t.Fatal("mapObjectMetadata accepted unsupported multipart checksum metadata")
				}
				return
			}
			if _, err := convertModernObject(t, metaSys); err == nil {
				t.Fatal("conversion accepted unsupported checksum form")
			}
		})
	}
}

func TestModernMetadataRejectsUnsupportedEventHoldForms(t *testing.T) {
	cases := map[string]map[string][]byte{
		"invalid-json": {
			srcEventHoldKey: []byte(`{"Mode":"GOVERNANCE"`),
		},
		"unknown-field": {
			srcEventHoldKey: []byte(`{"Mode":"GOVERNANCE","State":"ON","Duration":{"Days":5},"Unknown":true}`),
		},
		"unsupported-mode": {
			srcEventHoldKey: []byte(`{"Mode":"ADMIN","State":"ON","Duration":{"Days":5}}`),
		},
		"unsupported-state": {
			srcEventHoldKey: []byte(`{"Mode":"GOVERNANCE","State":"PAUSED","Duration":{"Days":5}}`),
		},
		"on-without-duration": {
			srcEventHoldKey: []byte(`{"Mode":"GOVERNANCE","State":"ON"}`),
		},
		"duration-both-units": {
			srcEventHoldKey: []byte(`{"Mode":"GOVERNANCE","State":"ON","Duration":{"Days":1,"Years":1}}`),
		},
		"duration-over-limit": {
			srcEventHoldKey: []byte(`{"Mode":"GOVERNANCE","State":"ON","Duration":{"Days":36501}}`),
		},
		"off-missing-released-at": {
			srcEventHoldKey: []byte(`{"Mode":"GOVERNANCE","State":"OFF","Duration":{"Days":5},"HighWater":"2026-01-06T00:00:00Z"}`),
		},
		"unknown-event-hold-key-version": {
			"x-minio-internal-s3-event-hold-v2": []byte(validEventHoldJSON),
		},
		"legacy-event-hold-key": {
			"x-minio-internal-s3-event-hold": []byte(validEventHoldJSON),
		},
	}
	for name, metaSys := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := mapObjectMetadata(metaSys, nil); err == nil {
				t.Fatal("mapObjectMetadata accepted unsupported event-hold form")
			}
			if _, err := convertModernObject(t, metaSys); err == nil {
				t.Fatal("conversion accepted unsupported event-hold form")
			}
		})
	}
}

func TestModernMetadataRejectsStateOnDeleteMarker(t *testing.T) {
	for _, key := range []string{srcChecksumKey, srcPartStateKey, srcUploadIdentityKey, srcLogicalPartsKey, srcEventHoldKey} {
		value := []byte(`{}`)
		switch key {
		case srcChecksumKey:
			value = []byte(validChecksumJSON)
		case srcPartStateKey:
			value = []byte(validPartStateJSON)
		case srcUploadIdentityKey:
			value = []byte(validIdentityJSON)
		case srcLogicalPartsKey:
			value = []byte(logicalMarker(validPartStateJSON))
		case srcEventHoldKey:
			value = []byte(validEventHoldJSON)
		}
		metaSys := map[string][]byte{
			key: value,
		}
		if _, err := mapObjectMetadata(metaSys, nil); err != nil {
			t.Fatalf("fixture event key %s invalid before delete marker check: %v", key, err)
		}
		if _, _, _, err := convertDeleteMarkerMetadataForTest(t, metaSys); err == nil {
			t.Fatalf("delete marker accepted state key %s", key)
		}
	}
}

func convertDeleteMarkerMetadataForTest(t *testing.T, metaSys map[string][]byte) (single, duplicate, other bool, err error) {
	t.Helper()
	// Mirror convertUserObject's delete-marker mapping path.
	dm := &xl2.DeleteMarker{
		VersionID: [16]byte{4},
		ModTime:   1767225600000000000,
		MetaSys:   metaSys,
	}
	sources := make([]xl2.ObjectSource, 4)
	for drive := 0; drive < 4; drive++ {
		copied := make(map[string][]byte, len(metaSys))
		for k, v := range metaSys {
			copied[k] = append([]byte(nil), v...)
		}
		entry := xl2.Entry{
			Header: xl2.Header{
				VersionID: dm.VersionID,
				ModTime:   dm.ModTime,
				Type:      2,
				Flags:     0,
				EcN:       2,
				EcM:       2,
			},
			Version: xl2.Version{Type: 2, DeleteMarker: &xl2.DeleteMarker{VersionID: dm.VersionID, ModTime: dm.ModTime, MetaSys: copied}},
		}
		sources[drive] = xl2.ObjectSource{DriveIndex: drive, Root: "/unused", ObjectRel: "mybucket/obj", Meta: &xl2.Meta{Entries: []xl2.Entry{entry}}}
	}
	base := t.TempDir()
	drives := make([]Drive, 4)
	for i := range drives {
		root := filepath.Join(base, string(rune('a'+i)))
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		drives[i] = Drive{Index: i, Root: root}
	}
	_, _, _, err = convertUserObject("mybucket/obj", "mybucket", "obj", sources, drives, nil, bucketState{})
	return false, false, false, err
}

func TestTargetFormatVersionUnchanged(t *testing.T) {
	if migration.TargetFormatVersion != 1 {
		t.Fatalf("TargetFormatVersion = %d, want 1 (must require separate approval to change)", migration.TargetFormatVersion)
	}
}

func TestActiveMultipartStateRemainsFailClosed(t *testing.T) {
	base := t.TempDir()
	ids := []string{
		"11111111-1111-4111-8111-111111111111",
		"22222222-2222-4222-8222-222222222222",
		"33333333-3333-4333-8333-333333333333",
		"44444444-4444-4444-8444-444444444444",
	}
	roots := make([]string, 4)
	for i := 0; i < 4; i++ {
		root := filepath.Join(base, "disk"+string(rune('1'+i)))
		roots[i] = root
		if err := os.MkdirAll(filepath.Join(root, ".minio.sys", "multipart", "mybucket", "obj"), 0o755); err != nil {
			t.Fatal(err)
		}
		doc := map[string]any{
			"version": "1", "format": "xl",
			"id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
			"xl": map[string]any{
				"version": "3", "this": ids[i], "sets": [][]string{ids},
				"distributionAlgo": "SIPMOD+PARITY",
			},
		}
		data, _ := json.Marshal(doc)
		if err := os.WriteFile(filepath.Join(root, ".minio.sys", "format.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".minio.sys", "multipart", "mybucket", "obj", "uploads.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Preflight(Options{Roots: roots}); err == nil {
		t.Fatal("Preflight accepted active multipart upload state")
	}
}
