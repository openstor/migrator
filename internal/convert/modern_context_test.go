// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/klauspost/reedsolomon"
	"github.com/openstor/migrator/internal/source/xl2"
	"github.com/openstor/openstor-kits/highwayhash"
	kitsio "github.com/openstor/openstor-kits/sio"
	"github.com/openstor/openstor/pkg/osxl"
	"github.com/openstor/openstor/pkg/s3/checksum"
	"github.com/tinylib/msgp/msgp"
	"github.com/zeebo/xxh3"
)

const testMagicHighwayHash256Key = "\x4b\xe7\x34\xfa\x8e\x23\x8a\xcd\x26\x3e\x83\xe6\xbb\x96\x85\x52\x04\x0f\x93\x5d\xa3\x9f\x44\x14\x97\xe0\x9d\x13\x22\xde\x36\xa0"

const (
	testEnabledObjectLockConfigXML = `<ObjectLockConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><ObjectLockEnabled>Enabled</ObjectLockEnabled></ObjectLockConfiguration>`
	enabledVersioningXML           = `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Enabled</Status></VersioningConfiguration>`
	suspendedVersioningXML         = `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Suspended</Status></VersioningConfiguration>`
	validNullIdentityJSON          = `{"version":1,"uploadId":"upload-1","bucket":"mybucket","object":"obj","versionId":"null","nullVersion":true,"initiated":"2026-01-01T00:00:00Z","completed":true}`
)

type fixtureBucketSpec struct {
	name          string
	lockEnabled   bool
	objectLockXML []byte
	versioningXML []byte
}

type fixtureObjectSpec struct {
	bucket          string
	object          string
	versionID       [16]byte
	metaSys         map[string][]byte
	metaUser        map[string]string
	partNumbers     []int
	partSizes       []int64
	partActualSizes []int64
	partETags       []string
	size            int64
	inline          bool
}

func testSourceObjectSignature(orig *xl2.Object) [4]byte {
	c := *orig
	c.ErasureIndex = 0
	allEmpty := true
	for _, tag := range c.PartETags {
		if len(tag) != 0 {
			allEmpty = false
			break
		}
	}
	if allEmpty {
		c.PartETags = nil
	}
	if len(c.PartActualSizes) == 0 {
		c.PartActualSizes = nil
	}
	crc := testHashDeterministicString(orig.MetaUser) ^ testHashDeterministicBytes(orig.MetaSys)
	c.MetaSys = nil
	c.MetaUser = nil
	crc ^= xxhash.Sum64(testMarshalSourceObject(&c))
	var out [4]byte
	binary.LittleEndian.PutUint32(out[:], uint32(crc^(crc>>32)))
	return out
}

func testHashDeterministicString(m map[string]string) uint64 {
	crc := uint64(0xc2b40bbac11a7295)
	for k, v := range m {
		crc ^= (xxh3.HashString(k) ^ 0x4ee3bbaf7ab2506b) + (xxh3.HashString(v) ^ 0x8da4c8da66194257)
	}
	return crc
}

func testHashDeterministicBytes(m map[string][]byte) uint64 {
	crc := uint64(0x1bbc7e1dde654743)
	for k, v := range m {
		crc ^= (xxh3.HashString(k) ^ 0x4ee3bbaf7ab2506b) + (xxh3.Hash(v) ^ 0x8da4c8da66194257)
	}
	return crc
}

func testMarshalSourceObject(o *xl2.Object) []byte {
	fieldCount := uint32(18)
	if o.PartIndices == nil {
		fieldCount--
	}
	var out []byte
	out = msgp.AppendMapHeader(out, fieldCount)
	if fieldCount == 0 {
		return out
	}
	out = append(out, 0xa2, 'I', 'D')
	out = msgp.AppendBytes(out, o.VersionID[:])
	out = append(out, 0xa4, 'D', 'D', 'i', 'r')
	out = msgp.AppendBytes(out, o.DataDir[:])
	out = append(out, 0xa6, 'E', 'c', 'A', 'l', 'g', 'o')
	out = msgp.AppendUint8(out, o.ErasureAlgorithm)
	out = append(out, 0xa3, 'E', 'c', 'M')
	out = msgp.AppendInt(out, o.ErasureM)
	out = append(out, 0xa3, 'E', 'c', 'N')
	out = msgp.AppendInt(out, o.ErasureN)
	out = append(out, 0xa7, 'E', 'c', 'B', 'S', 'i', 'z', 'e')
	out = msgp.AppendInt64(out, o.ErasureBlockSize)
	out = append(out, 0xa7, 'E', 'c', 'I', 'n', 'd', 'e', 'x')
	out = msgp.AppendInt(out, o.ErasureIndex)
	out = append(out, 0xa6, 'E', 'c', 'D', 'i', 's', 't')
	out = msgp.AppendArrayHeader(out, uint32(len(o.ErasureDist)))
	for _, v := range o.ErasureDist {
		out = msgp.AppendUint8(out, v)
	}
	out = append(out, 0xa8, 'C', 'S', 'u', 'm', 'A', 'l', 'g', 'o')
	out = msgp.AppendUint8(out, o.BitrotChecksumAlgo)
	out = append(out, 0xa8, 'P', 'a', 'r', 't', 'N', 'u', 'm', 's')
	out = msgp.AppendArrayHeader(out, uint32(len(o.PartNumbers)))
	for _, v := range o.PartNumbers {
		out = msgp.AppendInt(out, v)
	}
	out = append(out, 0xa9, 'P', 'a', 'r', 't', 'E', 'T', 'a', 'g', 's')
	if o.PartETags == nil {
		out = msgp.AppendNil(out)
	} else {
		out = msgp.AppendArrayHeader(out, uint32(len(o.PartETags)))
		for _, v := range o.PartETags {
			out = msgp.AppendString(out, v)
		}
	}
	out = append(out, 0xa9, 'P', 'a', 'r', 't', 'S', 'i', 'z', 'e', 's')
	out = msgp.AppendArrayHeader(out, uint32(len(o.PartSizes)))
	for _, v := range o.PartSizes {
		out = msgp.AppendInt64(out, v)
	}
	out = append(out, 0xaa, 'P', 'a', 'r', 't', 'A', 'S', 'i', 'z', 'e', 's')
	if o.PartActualSizes == nil {
		out = msgp.AppendNil(out)
	} else {
		out = msgp.AppendArrayHeader(out, uint32(len(o.PartActualSizes)))
		for _, v := range o.PartActualSizes {
			out = msgp.AppendInt64(out, v)
		}
	}
	if o.PartIndices != nil {
		out = append(out, 0xa7, 'P', 'a', 'r', 't', 'I', 'd', 'x')
		out = msgp.AppendArrayHeader(out, uint32(len(o.PartIndices)))
		for _, v := range o.PartIndices {
			out = msgp.AppendBytes(out, v)
		}
	}
	out = append(out, 0xa4, 'S', 'i', 'z', 'e')
	out = msgp.AppendInt64(out, o.Size)
	out = append(out, 0xa5, 'M', 'T', 'i', 'm', 'e')
	out = msgp.AppendInt64(out, o.ModTime)
	out = append(out, 0xa7, 'M', 'e', 't', 'a', 'S', 'y', 's')
	if o.MetaSys == nil {
		out = msgp.AppendNil(out)
	} else {
		out = msgp.AppendMapHeader(out, uint32(len(o.MetaSys)))
		for k, v := range o.MetaSys {
			out = msgp.AppendString(out, k)
			out = msgp.AppendBytes(out, v)
		}
	}
	out = append(out, 0xa7, 'M', 'e', 't', 'a', 'U', 's', 'r')
	if o.MetaUser == nil {
		out = msgp.AppendNil(out)
	} else {
		out = msgp.AppendMapHeader(out, uint32(len(o.MetaUser)))
		for k, v := range o.MetaUser {
			out = msgp.AppendString(out, k)
			out = msgp.AppendString(out, v)
		}
	}
	return out
}

func testVersionKey(id [16]byte) string {
	var zero [16]byte
	if id == zero {
		return "null"
	}
	return hexUUID(id)
}

func testSourceXL2(t *testing.T, obj *xl2.Object, flags uint8, inline map[string][]byte) []byte {
	t.Helper()
	payload := testMarshalSourceObject(obj)
	var versionPayload []byte
	versionPayload = msgp.AppendMapHeader(versionPayload, 3)
	versionPayload = append(versionPayload, 0xa4, 'T', 'y', 'p', 'e')
	versionPayload = msgp.AppendUint8(versionPayload, 1)
	versionPayload = append(versionPayload, 0xa5, 'V', '2', 'O', 'b', 'j')
	versionPayload = append(versionPayload, payload...)
	versionPayload = append(versionPayload, 0xa1, 'v')
	versionPayload = msgp.AppendUint64(versionPayload, 0)

	sig := testSourceObjectSignature(obj)
	var header []byte
	header = msgp.AppendArrayHeader(header, 7)
	header = msgp.AppendBytes(header, obj.VersionID[:])
	header = msgp.AppendInt64(header, obj.ModTime)
	header = msgp.AppendBytes(header, sig[:])
	header = msgp.AppendUint8(header, 1)
	header = msgp.AppendUint8(header, flags)
	header = msgp.AppendUint8(header, 2)
	header = msgp.AppendUint8(header, 2)

	var metaBlock []byte
	metaBlock = msgp.AppendUint8(metaBlock, 3)
	metaBlock = msgp.AppendUint8(metaBlock, 3)
	metaBlock = msgp.AppendInt(metaBlock, 1)
	metaBlock = msgp.AppendBytes(metaBlock, header)
	metaBlock = msgp.AppendBytes(metaBlock, versionPayload)

	var out []byte
	out = append(out, "XL2 "...)
	var ver [4]byte
	binary.LittleEndian.PutUint16(ver[0:2], xl2.SourceMajor)
	binary.LittleEndian.PutUint16(ver[2:4], xl2.SourceMinor)
	out = append(out, ver[:]...)
	out = append(out, 0xc6)
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(metaBlock)))
	out = append(out, length[:]...)
	out = append(out, metaBlock...)
	out = append(out, 0xce)
	var crc [4]byte
	binary.BigEndian.PutUint32(crc[:], uint32(xxhash.Sum64(metaBlock)))
	out = append(out, crc[:]...)
	if len(inline) > 0 {
		out = append(out, 1)
		out = msgp.AppendMapHeader(out, uint32(len(inline)))
		for k, v := range inline {
			out = msgp.AppendString(out, k)
			out = msgp.AppendBytes(out, v)
		}
	}
	return out
}

func testBitrotShard(t *testing.T, size int64, drive int) []byte {
	t.Helper()
	if size == 0 {
		return []byte{}
	}
	if size > 10<<20 {
		t.Fatalf("test part size %d exceeds one block", size)
	}
	shardLen := (size + 1) / 2
	shard := bytes.Repeat([]byte{byte(drive + 1)}, int(shardLen))
	h, err := highwayhash.New([]byte(testMagicHighwayHash256Key))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = h.Write(shard)
	return append(append([]byte(nil), h.Sum(nil)...), shard...)
}

func testCopyMetaSys(in map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(in)+1)
	for k, v := range in {
		out[k] = append([]byte(nil), v...)
	}
	return out
}

func testEncodeBucketMetadata(t *testing.T, bucket fixtureBucketSpec) []byte {
	t.Helper()
	created := time.Unix(1767225600, 0).UTC()
	out := []byte{1, 0, 1, 0}
	out = msgp.AppendMapHeader(out, 25)
	appendString := func(key, value string) {
		out = msgp.AppendString(out, key)
		out = msgp.AppendString(out, value)
	}
	appendBytes := func(key string, value []byte) {
		out = msgp.AppendString(out, key)
		out = msgp.AppendBytes(out, value)
	}
	appendBool := func(key string, value bool) {
		out = msgp.AppendString(out, key)
		out = msgp.AppendBool(out, value)
	}
	appendTime := func(key string, value time.Time) {
		out = msgp.AppendString(out, key)
		out = msgp.AppendTime(out, value)
	}
	name := bucket.name
	appendString("Name", name)
	appendTime("Created", created)
	appendBool("LockEnabled", bucket.lockEnabled)
	appendBytes("PolicyConfigJSON", nil)
	appendBytes("NotificationConfigXML", nil)
	appendBytes("LifecycleConfigXML", nil)
	appendBytes("ObjectLockConfigXML", bucket.objectLockXML)
	appendBytes("VersioningConfigXML", bucket.versioningXML)
	appendBytes("EncryptionConfigXML", nil)
	appendBytes("TaggingConfigXML", nil)
	appendBytes("QuotaConfigJSON", nil)
	appendBytes("ReplicationConfigXML", nil)
	appendBytes("BucketTargetsConfigJSON", nil)
	appendBytes("BucketTargetsConfigMetaJSON", nil)
	for _, key := range []string{
		"PolicyConfigUpdatedAt", "ObjectLockConfigUpdatedAt", "EncryptionConfigUpdatedAt",
		"TaggingConfigUpdatedAt", "QuotaConfigUpdatedAt", "ReplicationConfigUpdatedAt",
		"VersioningConfigUpdatedAt", "LifecycleConfigUpdatedAt", "NotificationConfigUpdatedAt",
		"BucketTargetsConfigUpdatedAt", "BucketTargetsConfigMetaUpdatedAt",
	} {
		appendTime(key, time.Time{})
	}
	return out
}

func testErasureInlineShards(t *testing.T, data []byte) [][]byte {
	t.Helper()
	const m, n = 2, 2
	shardLen := (len(data) + m - 1) / m
	shards := make([][]byte, m+n)
	for i := range shards {
		shards[i] = make([]byte, shardLen)
	}
	for i := 0; i < m; i++ {
		start := i * shardLen
		if start >= len(data) {
			continue
		}
		end := start + shardLen
		if end > len(data) {
			end = len(data)
		}
		copy(shards[i], data[start:end])
	}
	enc, err := reedsolomon.New(m, n)
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(shards); err != nil {
		t.Fatal(err)
	}
	encoded := make([][]byte, len(shards))
	for i, shard := range shards {
		h, err := highwayhash.New([]byte(testMagicHighwayHash256Key))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = h.Write(shard)
		encoded[i] = append(append([]byte(nil), h.Sum(nil)...), shard...)
	}
	return encoded
}

func testWriteSystemBucketMetadata(t *testing.T, roots []string, bucket fixtureBucketSpec) {
	t.Helper()
	data := testEncodeBucketMetadata(t, bucket)
	shards := testErasureInlineShards(t, data)
	for drive, root := range roots {
		metaSys := map[string][]byte{"x-minio-internal-inline-data": []byte("true")}
		obj := &xl2.Object{
			VersionID:          [16]byte{},
			DataDir:            [16]byte{7},
			ErasureAlgorithm:   1,
			ErasureM:           2,
			ErasureN:           2,
			ErasureBlockSize:   10 << 20,
			ErasureIndex:       drive + 1,
			ErasureDist:        []uint8{1, 2, 3, 4},
			BitrotChecksumAlgo: 1,
			PartNumbers:        []int{1},
			PartETags:          []string{""},
			PartSizes:          []int64{int64(len(data))},
			PartActualSizes:    []int64{int64(len(data))},
			Size:               int64(len(data)),
			ModTime:            1767225600000000000,
			MetaSys:            metaSys,
		}
		raw := testSourceXL2(t, obj, 0x04, map[string][]byte{"null": shards[drive]})
		dir := filepath.Join(root, ".minio.sys", "buckets", bucket.name, ".metadata.bin")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "xl.meta"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func testWriteUserObject(t *testing.T, root string, spec fixtureObjectSpec, drive int) {
	t.Helper()
	bucket := spec.bucket
	if bucket == "" {
		bucket = "mybucket"
	}
	object := spec.object
	if object == "" {
		object = "obj"
	}
	partSizes := append([]int64(nil), spec.partSizes...)
	if len(partSizes) == 0 {
		partSizes = []int64{0}
	}
	partNumbers := append([]int(nil), spec.partNumbers...)
	if len(partNumbers) == 0 {
		partNumbers = make([]int, len(partSizes))
		for i := range partNumbers {
			partNumbers[i] = i + 1
		}
	}
	partActualSizes := append([]int64(nil), spec.partActualSizes...)
	if len(partActualSizes) == 0 {
		partActualSizes = make([]int64, len(partNumbers))
	}
	partETags := append([]string(nil), spec.partETags...)
	if len(partETags) == 0 {
		partETags = make([]string, len(partNumbers))
	}
	metaSys := testCopyMetaSys(spec.metaSys)
	flags := uint8(0)
	var inline map[string][]byte
	if spec.inline {
		flags = 0x04
		metaSys["x-minio-internal-inline-data"] = []byte("true")
		inline = map[string][]byte{testVersionKey(spec.versionID): testBitrotShard(t, partSizes[0], drive)}
	} else {
		dataDir := hexUUID([16]byte{9})
		dir := filepath.Join(root, bucket, object, dataDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i, number := range partNumbers {
			data := testBitrotShard(t, partSizes[i], drive)
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("part.%d", number)), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	obj := &xl2.Object{
		VersionID:          spec.versionID,
		DataDir:            [16]byte{9},
		ErasureAlgorithm:   1,
		ErasureM:           2,
		ErasureN:           2,
		ErasureBlockSize:   10 << 20,
		ErasureIndex:       drive + 1,
		ErasureDist:        []uint8{1, 2, 3, 4},
		BitrotChecksumAlgo: 1,
		PartNumbers:        partNumbers,
		PartETags:          partETags,
		PartSizes:          partSizes,
		PartActualSizes:    partActualSizes,
		Size:               spec.size,
		ModTime:            1767225600000000000,
		MetaSys:            metaSys,
		MetaUser:           spec.metaUser,
	}
	raw := testSourceXL2(t, obj, flags, inline)
	dir := filepath.Join(root, bucket, object)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "xl.meta"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func testFixtureRoots(t *testing.T, bucket fixtureBucketSpec, object fixtureObjectSpec) []string {
	t.Helper()
	if bucket.name == "" {
		bucket.name = "mybucket"
	}
	base := t.TempDir()
	ids := []string{
		"11111111-1111-4111-8111-111111111111",
		"22222222-2222-4222-8222-222222222222",
		"33333333-3333-4333-8333-333333333333",
		"44444444-4444-4444-8444-444444444444",
	}
	roots := make([]string, 4)
	for i := 0; i < 4; i++ {
		root := filepath.Join(base, fmt.Sprintf("disk%d", i+1))
		roots[i] = root
		if err := os.MkdirAll(filepath.Join(root, ".minio.sys"), 0o755); err != nil {
			t.Fatal(err)
		}
		formatDoc := map[string]any{
			"version": "1",
			"format":  "xl",
			"id":      "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
			"xl": map[string]any{
				"version": "3", "this": ids[i], "sets": [][]string{ids},
				"distributionAlgo": "SIPMOD+PARITY",
			},
		}
		data, _ := json.Marshal(formatDoc)
		if err := os.WriteFile(filepath.Join(root, ".minio.sys", "format.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testWriteSystemBucketMetadata(t, roots, bucket)
	for drive, root := range roots {
		testWriteUserObject(t, root, object, drive)
	}
	return roots
}

func testSnapshotRoots(t *testing.T, roots []string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			out[path] = hex.EncodeToString(sum[:])
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func testAssertRootsUnchanged(t *testing.T, roots []string, before map[string]string) {
	t.Helper()
	after := testSnapshotRoots(t, roots)
	if len(after) != len(before) {
		t.Fatalf("source file count changed: %d -> %d", len(before), len(after))
	}
	for path, sum := range before {
		if after[path] != sum {
			t.Fatalf("source file changed: %s", path)
		}
	}
	for _, root := range roots {
		if _, err := os.Stat(filepath.Join(root, ".openstor.sys")); !os.IsNotExist(err) {
			t.Fatalf("preflight wrote target system root in %s", root)
		}
	}
}

func testRunPreflight(t *testing.T, bucket fixtureBucketSpec, object fixtureObjectSpec) (*Plan, []string, map[string]string, error) {
	t.Helper()
	roots := testFixtureRoots(t, bucket, object)
	before := testSnapshotRoots(t, roots)
	plan, err := Preflight(Options{Roots: roots})
	return plan, roots, before, err
}

func testRequirePreflightReject(t *testing.T, bucket fixtureBucketSpec, object fixtureObjectSpec, contains string) {
	t.Helper()
	plan, roots, before, err := testRunPreflight(t, bucket, object)
	if err == nil {
		t.Fatalf("Preflight accepted invalid fixture (plan objects=%d)", plan.Manifest.Objects)
	}
	if contains != "" && !strings.Contains(err.Error(), contains) {
		t.Fatalf("Preflight error %q does not contain %q", err, contains)
	}
	testAssertRootsUnchanged(t, roots, before)
}

func testMetadataState(t *testing.T, typ checksum.ChecksumType, sizes []int64) (string, string, string, checksum.PartState) {
	t.Helper()
	parts := make([]checksum.PartChecksum, len(sizes))
	numbers := make([]int, len(sizes))
	for i, size := range sizes {
		digest := make([]byte, checksum.CRC32.RawSize())
		digest[0] = byte(i + 1)
		digest[len(digest)-1] = 0x5a
		parts[i] = checksum.PartChecksum{Number: i + 1, Size: size, Digest: digest}
		numbers[i] = i + 1
	}
	state := checksum.PartState{Algorithm: checksum.CRC32, Type: typ, Parts: parts}
	final, _, err := state.Finalize(numbers)
	if err != nil {
		t.Fatal(err)
	}
	encodedChecksum, err := checksum.EncodeChecksumMetadata(final)
	if err != nil {
		t.Fatal(err)
	}
	encodedParts, err := checksum.EncodePartState(state)
	if err != nil {
		t.Fatal(err)
	}
	return encodedChecksum, encodedParts, checksum.LogicalPartStateMarker(encodedParts), state
}

func testDecodePlanObject(t *testing.T, plan *Plan, rel string) *osxl.Object {
	t.Helper()
	raw := plan.Drives[0].ObjectMeta[rel+"/xl.meta"]
	if len(raw) == 0 {
		t.Fatalf("plan missing object %s", rel)
	}
	var targetMeta osxl.Meta
	if err := targetMeta.Load(raw); err != nil {
		t.Fatalf("load target metadata: %v", err)
	}
	version, err := osxl.DecodeEntry(targetMeta.Entries[0])
	if err != nil {
		t.Fatalf("decode target entry: %v", err)
	}
	return version.Object
}

func TestPreflightEventHoldRequiresEnabledBucketLock(t *testing.T) {
	eventHold := map[string][]byte{srcEventHoldKey: []byte(validEventHoldJSON)}
	object := fixtureObjectSpec{metaSys: eventHold, inline: true, partSizes: []int64{0}, partActualSizes: []int64{0}, size: 0}
	for _, tc := range []struct {
		name   string
		bucket fixtureBucketSpec
	}{
		{name: "missing-lock-config", bucket: fixtureBucketSpec{name: "mybucket", versioningXML: []byte(enabledVersioningXML)}},
		{name: "legacy-lock-bool-only", bucket: fixtureBucketSpec{name: "mybucket", lockEnabled: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testRequirePreflightReject(t, tc.bucket, object, "Object Lock")
		})
	}
	t.Run("enabled-lock-positive-conversion", func(t *testing.T) {
		bucket := fixtureBucketSpec{name: "mybucket", lockEnabled: true, objectLockXML: []byte(testEnabledObjectLockConfigXML), versioningXML: []byte(enabledVersioningXML)}
		plan, roots, before, err := testRunPreflight(t, bucket, object)
		if err != nil {
			t.Fatalf("Preflight rejected event hold with enabled bucket Object Lock: %v", err)
		}
		testAssertRootsUnchanged(t, roots, before)
		obj := testDecodePlanObject(t, plan, "mybucket/obj")
		if string(obj.MetaSys[tgtEventHoldKey]) != validEventHoldJSON {
			t.Fatalf("converted event-hold metadata = %q, want %q", obj.MetaSys[tgtEventHoldKey], validEventHoldJSON)
		}
	})
}

func TestPreflightZeroVersionIdentityMatchesBucketVersioning(t *testing.T) {
	cases := []struct {
		name          string
		versioning    []byte
		objectLockXML []byte
		identity      string
		wantErr       bool
	}{
		{name: "unversioned-empty", identity: validIdentityJSON},
		{name: "unversioned-null-rejected", identity: validNullIdentityJSON, wantErr: true},
		{name: "enabled-null", versioning: []byte(enabledVersioningXML), identity: validNullIdentityJSON},
		{name: "enabled-empty-rejected", versioning: []byte(enabledVersioningXML), identity: validIdentityJSON, wantErr: true},
		{name: "suspended-null", versioning: []byte(suspendedVersioningXML), identity: validNullIdentityJSON},
		{name: "suspended-empty-rejected", versioning: []byte(suspendedVersioningXML), identity: validIdentityJSON, wantErr: true},
		{name: "object-lock-forces-enabled-null", objectLockXML: []byte(testEnabledObjectLockConfigXML), identity: validNullIdentityJSON},
		{name: "object-lock-forces-enabled-empty-rejected", objectLockXML: []byte(testEnabledObjectLockConfigXML), identity: validIdentityJSON, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bucket := fixtureBucketSpec{name: "mybucket", versioningXML: tc.versioning, objectLockXML: tc.objectLockXML}
			object := fixtureObjectSpec{
				metaSys:         map[string][]byte{srcUploadIdentityKey: []byte(tc.identity)},
				inline:          true,
				partSizes:       []int64{0},
				partActualSizes: []int64{0},
				size:            0,
			}
			plan, roots, before, err := testRunPreflight(t, bucket, object)
			if tc.wantErr {
				if err == nil {
					t.Fatal("Preflight accepted zero-version identity that disagrees with bucket versioning")
				}
				testAssertRootsUnchanged(t, roots, before)
				return
			}
			if err != nil {
				t.Fatalf("Preflight rejected valid zero-version identity: %v", err)
			}
			testAssertRootsUnchanged(t, roots, before)
			obj := testDecodePlanObject(t, plan, "mybucket/obj")
			if string(obj.MetaSys[tgtUploadIdentityKey]) != tc.identity {
				t.Fatalf("identity = %q, want %q", obj.MetaSys[tgtUploadIdentityKey], tc.identity)
			}
		})
	}
}

func TestModernPartStatePhysicalLayoutValidation(t *testing.T) {
	checksumJSON, partJSON, marker, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{4, 4})
	checksumSingle, partSingle, markerSingle, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{8})
	baseStateMeta := func(checksum, part, marker string) map[string][]byte {
		out := map[string][]byte{
			srcChecksumKey:  []byte(checksum),
			srcPartStateKey: []byte(part),
		}
		if marker != "" {
			out[srcLogicalPartsKey] = []byte(marker)
		}
		return out
	}
	multiIdentity := validIdentityJSON

	positive := []struct {
		name   string
		object fixtureObjectSpec
	}{
		{
			name: "unmarked-matching-multipart",
			object: fixtureObjectSpec{
				metaSys:         baseStateMeta(checksumJSON, partJSON, ""),
				partSizes:       []int64{4, 4},
				partActualSizes: []int64{4, 4},
				size:            8,
			},
		},
		{
			name: "legacy-plaintext-actual-size-fallback",
			object: fixtureObjectSpec{
				metaSys:         baseStateMeta(checksumSingle, partSingle, ""),
				partSizes:       []int64{8},
				partActualSizes: []int64{0},
				size:            8,
			},
		},
		{
			name: "marked-compacted-single-physical-part",
			object: fixtureObjectSpec{
				metaSys: func() map[string][]byte {
					m := baseStateMeta(checksumJSON, partJSON, marker)
					m[srcUploadIdentityKey] = []byte(multiIdentity)
					return m
				}(),
				partSizes:       []int64{8},
				partActualSizes: []int64{8},
				size:            8,
			},
		},
		{
			name: "marked-matching-multipart",
			object: fixtureObjectSpec{
				metaSys: func() map[string][]byte {
					m := baseStateMeta(checksumJSON, partJSON, marker)
					m[srcUploadIdentityKey] = []byte(multiIdentity)
					return m
				}(),
				partSizes:       []int64{4, 4},
				partActualSizes: []int64{4, 4},
				size:            8,
			},
		},
	}
	for _, tc := range positive {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := testRunPreflight(t, fixtureBucketSpec{name: "mybucket"}, tc.object); err != nil {
				t.Fatalf("Preflight rejected valid part-state layout: %v", err)
			}
		})
	}

	negative := []struct {
		name   string
		object fixtureObjectSpec
	}{
		{
			name: "unmarked-single-physical-two-logical",
			object: fixtureObjectSpec{
				metaSys:         baseStateMeta(checksumJSON, partJSON, ""),
				partSizes:       []int64{8},
				partActualSizes: []int64{8},
				size:            8,
			},
		},
		{
			name: "unmarked-part-size-mismatch",
			object: fixtureObjectSpec{
				metaSys:         baseStateMeta(checksumJSON, partJSON, ""),
				partSizes:       []int64{8, 0},
				partActualSizes: []int64{3, 5},
				size:            8,
			},
		},
		{
			name: "legacy-plaintext-shape-mismatch",
			object: fixtureObjectSpec{
				metaSys:         baseStateMeta(checksumJSON, partJSON, ""),
				partSizes:       []int64{8},
				partActualSizes: []int64{0},
				size:            8,
			},
		},
		{
			name: "marked-single-physical-wrong-part-number",
			object: fixtureObjectSpec{
				metaSys: func() map[string][]byte {
					m := baseStateMeta(checksumJSON, partJSON, marker)
					m[srcUploadIdentityKey] = []byte(multiIdentity)
					return m
				}(),
				partNumbers:     []int{2},
				partSizes:       []int64{8},
				partActualSizes: []int64{8},
				size:            8,
			},
		},
		{
			name: "marked-single-physical-size-not-logical",
			object: fixtureObjectSpec{
				metaSys: func() map[string][]byte {
					m := baseStateMeta(checksumSingle, partSingle, markerSingle)
					return m
				}(),
				partSizes:       []int64{8},
				partActualSizes: []int64{7},
				size:            8,
			},
		},
		{
			name: "marked-multipart-state-size-mismatch",
			object: fixtureObjectSpec{
				metaSys: func() map[string][]byte {
					checksumAlt, partAlt, markerAlt, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{3, 5})
					m := baseStateMeta(checksumAlt, partAlt, markerAlt)
					m[srcUploadIdentityKey] = []byte(multiIdentity)
					return m
				}(),
				partSizes:       []int64{4, 4},
				partActualSizes: []int64{4, 4},
				size:            8,
			},
		},
		{
			name: "marked-multipart-single-state",
			object: fixtureObjectSpec{
				metaSys: func() map[string][]byte {
					checksumEight, partEight, markerEight, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{8})
					m := baseStateMeta(checksumEight, partEight, markerEight)
					return m
				}(),
				partSizes:       []int64{4, 4},
				partActualSizes: []int64{4, 4},
				size:            8,
			},
		},
	}
	for _, tc := range negative {
		t.Run(tc.name, func(t *testing.T) {
			testRequirePreflightReject(t, fixtureBucketSpec{name: "mybucket"}, tc.object, "")
		})
	}
}

func TestCompressedAndEncryptedLogicalSizeStateValidation(t *testing.T) {
	encSize8, err := kitsio.EncryptedSize(8)
	if err != nil {
		t.Fatal(err)
	}
	encSize4, err := kitsio.EncryptedSize(4)
	if err != nil {
		t.Fatal(err)
	}
	lockedBucket := fixtureBucketSpec{name: "mybucket", lockEnabled: true, objectLockXML: []byte(testEnabledObjectLockConfigXML), versioningXML: []byte(enabledVersioningXML)}
	unlockedBucket := fixtureBucketSpec{name: "mybucket"}
	sseC := map[string][]byte{
		"x-minio-internal-server-side-encryption-iv":             []byte(base64Zero(32)),
		"x-minio-internal-server-side-encryption-seal-algorithm": []byte("DAREv2-HMAC-SHA256"),
		"x-minio-internal-server-side-encryption-sealed-key":     []byte(base64Zero(64)),
	}
	merge := func(maps ...map[string][]byte) map[string][]byte {
		out := make(map[string][]byte)
		for _, m := range maps {
			for k, v := range m {
				out[k] = append([]byte(nil), v...)
			}
		}
		return out
	}
	compressedState := func() map[string][]byte {
		checksumJSON, partJSON, _, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{8, 8})
		return map[string][]byte{
			"x-minio-internal-compression": []byte("klauspost/compress/s2"),
			"x-minio-internal-actual-size": []byte("16"),
			srcChecksumKey:                 []byte(checksumJSON),
			srcPartStateKey:                []byte(partJSON),
		}
	}
	encryptedChecksum, encryptedPart, _, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{8})
	encryptedMeta := func() map[string][]byte {
		return merge(sseC, map[string][]byte{
			srcChecksumKey:  []byte(encryptedChecksum),
			srcPartStateKey: []byte(encryptedPart),
		})
	}

	t.Run("compressed-roundtrip-with-modern-state", func(t *testing.T) {
		meta := compressedState()
		meta[srcUploadIdentityKey] = []byte(validNullIdentityJSON)
		meta[srcEventHoldKey] = []byte(validEventHoldJSON)
		object := fixtureObjectSpec{
			metaSys:         meta,
			partSizes:       []int64{5, 6},
			partActualSizes: []int64{8, 8},
			size:            11,
		}
		plan, roots, before, err := testRunPreflight(t, lockedBucket, object)
		if err != nil {
			t.Fatalf("Preflight rejected valid compressed modern state: %v", err)
		}
		testAssertRootsUnchanged(t, roots, before)
		converted := testDecodePlanObject(t, plan, "mybucket/obj")
		for _, key := range []string{"X-OpenStor-Internal-compression", "X-OpenStor-Internal-actual-size", tgtChecksumKey, tgtPartStateKey, tgtUploadIdentityKey, tgtEventHoldKey} {
			if string(converted.MetaSys[key]) == "" {
				t.Fatalf("converted compressed object missing %s", key)
			}
		}
	})

	t.Run("encrypted-noncompressed-roundtrip-with-modern-state", func(t *testing.T) {
		meta := encryptedMeta()
		meta[srcUploadIdentityKey] = []byte(validNullIdentityJSON)
		meta[srcEventHoldKey] = []byte(validEventHoldJSON)
		object := fixtureObjectSpec{
			metaSys:         meta,
			partSizes:       []int64{int64(encSize8)},
			partActualSizes: []int64{8},
			size:            int64(encSize8),
		}
		plan, roots, before, err := testRunPreflight(t, lockedBucket, object)
		if err != nil {
			t.Fatalf("Preflight rejected valid encrypted modern state: %v", err)
		}
		testAssertRootsUnchanged(t, roots, before)
		converted := testDecodePlanObject(t, plan, "mybucket/obj")
		for _, key := range []string{tgtChecksumKey, tgtPartStateKey, tgtUploadIdentityKey, tgtEventHoldKey} {
			if string(converted.MetaSys[key]) == "" {
				t.Fatalf("converted encrypted object missing %s", key)
			}
		}
	})

	t.Run("encrypted-multipart-roundtrip-with-modern-state", func(t *testing.T) {
		checksumMP, partMP, _, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{4, 4})
		meta := merge(sseC, map[string][]byte{
			"x-minio-internal-encrypted-multipart": []byte(""),
			srcChecksumKey:                         []byte(checksumMP),
			srcPartStateKey:                        []byte(partMP),
			srcUploadIdentityKey:                   []byte(validNullIdentityJSON),
			srcEventHoldKey:                        []byte(validEventHoldJSON),
		})
		object := fixtureObjectSpec{
			metaSys:         meta,
			metaUser:        map[string]string{"etag": strings.Repeat("ab", 32) + "-2"},
			partSizes:       []int64{int64(encSize4), int64(encSize4)},
			partActualSizes: []int64{4, 4},
			size:            int64(encSize4 * 2),
		}
		if _, _, _, err := testRunPreflight(t, lockedBucket, object); err != nil {
			t.Fatalf("Preflight rejected valid encrypted multipart modern state: %v", err)
		}
	})

	negative := []struct {
		name   string
		bucket fixtureBucketSpec
		object fixtureObjectSpec
	}{
		{
			name:   "compressed-state-physical-layout-mismatch",
			bucket: unlockedBucket,
			object: fixtureObjectSpec{
				metaSys: func() map[string][]byte {
					checksumSingle, partSingle, _, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{16})
					return map[string][]byte{
						"x-minio-internal-compression": []byte("klauspost/compress/s2"),
						"x-minio-internal-actual-size": []byte("16"),
						srcChecksumKey:                 []byte(checksumSingle),
						srcPartStateKey:                []byte(partSingle),
					}
				}(),
				partSizes:       []int64{5, 6},
				partActualSizes: []int64{8, 8},
				size:            11,
			},
		},
		{
			name:   "encrypted-noncompressed-actual-size-disagrees-with-decrypted-size",
			bucket: unlockedBucket,
			object: fixtureObjectSpec{
				metaSys: func() map[string][]byte {
					checksumSeven, partSeven, _, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{7})
					return merge(sseC, map[string][]byte{
						srcChecksumKey:  []byte(checksumSeven),
						srcPartStateKey: []byte(partSeven),
					})
				}(),
				partSizes:       []int64{int64(encSize8)},
				partActualSizes: []int64{7},
				size:            int64(encSize8),
			},
		},
		{
			name:   "encrypted-noncompressed-invalid-ciphertext-size",
			bucket: unlockedBucket,
			object: fixtureObjectSpec{
				metaSys:         merge(sseC, nil),
				partSizes:       []int64{1},
				partActualSizes: []int64{0},
				size:            1,
			},
		},
		{
			name:   "encrypted-multipart-state-size-mismatch",
			bucket: unlockedBucket,
			object: fixtureObjectSpec{
				metaSys: func() map[string][]byte {
					checksumAlt, partAlt, _, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{3, 5})
					return merge(sseC, map[string][]byte{
						"x-minio-internal-encrypted-multipart": []byte(""),
						srcChecksumKey:                         []byte(checksumAlt),
						srcPartStateKey:                        []byte(partAlt),
					})
				}(),
				metaUser:        map[string]string{"etag": strings.Repeat("ab", 32) + "-2"},
				partSizes:       []int64{int64(encSize4), int64(encSize4)},
				partActualSizes: []int64{4, 4},
				size:            int64(encSize4 * 2),
			},
		},
	}
	for _, tc := range negative {
		t.Run(tc.name, func(t *testing.T) {
			testRequirePreflightReject(t, tc.bucket, tc.object, "")
		})
	}

	baseCompressed := fixtureObjectSpec{
		metaSys: func() map[string][]byte {
			meta := compressedState()
			meta[srcUploadIdentityKey] = []byte(validIdentityJSON)
			return meta
		}(),
		partSizes:       []int64{5, 6},
		partActualSizes: []int64{8, 8},
		size:            11,
	}
	baseEncrypted := encryptedMeta()
	baseEncrypted = merge(baseEncrypted, map[string][]byte{srcUploadIdentityKey: []byte(validIdentityJSON)})
	baseEncryptedObject := fixtureObjectSpec{
		metaSys:         baseEncrypted,
		partSizes:       []int64{int64(encSize8)},
		partActualSizes: []int64{8},
		size:            int64(encSize8),
	}
	stateMutationCases := []struct {
		name   string
		base   fixtureObjectSpec
		mutate func(map[string][]byte)
	}{
		{
			name: "compressed-bad-checksum",
			base: baseCompressed,
			mutate: func(m map[string][]byte) {
				m[srcChecksumKey] = []byte(`{"version":1,"algorithm":"CRC32","type":"FULL_OBJECT","digest":"AQAAAA=="}`)
			},
		},
		{
			name: "compressed-part-state-shape",
			base: baseCompressed,
			mutate: func(m map[string][]byte) {
				checksumSingle, partSingle, _, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{16})
				m[srcChecksumKey] = []byte(checksumSingle)
				m[srcPartStateKey] = []byte(partSingle)
			},
		},
		{
			name: "compressed-identity-null-on-unversioned",
			base: baseCompressed,
			mutate: func(m map[string][]byte) {
				m[srcUploadIdentityKey] = []byte(validNullIdentityJSON)
			},
		},
		{
			name: "compressed-event-hold-on-unlocked-bucket",
			base: baseCompressed,
			mutate: func(m map[string][]byte) {
				m[srcEventHoldKey] = []byte(validEventHoldJSON)
			},
		},
		{
			name: "encrypted-bad-checksum",
			base: baseEncryptedObject,
			mutate: func(m map[string][]byte) {
				m[srcChecksumKey] = []byte(`{"version":1,"algorithm":"CRC32","type":"FULL_OBJECT","digest":"AQAAAA=="}`)
			},
		},
		{
			name: "encrypted-part-state-shape",
			base: baseEncryptedObject,
			mutate: func(m map[string][]byte) {
				checksumAlt, partAlt, _, _ := testMetadataState(t, checksum.FULL_OBJECT, []int64{7})
				m[srcChecksumKey] = []byte(checksumAlt)
				m[srcPartStateKey] = []byte(partAlt)
			},
		},
		{
			name: "encrypted-identity-null-on-unversioned",
			base: baseEncryptedObject,
			mutate: func(m map[string][]byte) {
				m[srcUploadIdentityKey] = []byte(validNullIdentityJSON)
			},
		},
		{
			name: "encrypted-event-hold-on-unlocked-bucket",
			base: baseEncryptedObject,
			mutate: func(m map[string][]byte) {
				m[srcEventHoldKey] = []byte(validEventHoldJSON)
			},
		},
	}
	for _, tc := range stateMutationCases {
		t.Run(tc.name, func(t *testing.T) {
			meta := testCopyMetaSys(tc.base.metaSys)
			tc.mutate(meta)
			object := tc.base
			object.metaSys = meta
			testRequirePreflightReject(t, unlockedBucket, object, "")
		})
	}
}

func base64Zero(n int) string {
	return base64.StdEncoding.EncodeToString(make([]byte, n))
}
