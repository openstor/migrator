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
	"os"

	"github.com/klauspost/reedsolomon"
	"github.com/openstor/openstor-kits/highwayhash"
)

const magicHighwayHash256Key = "\x4b\xe7\x34\xfa\x8e\x23\x8a\xcd\x26\x3e\x83\xe6\xbb\x96\x85\x52\x04\x0f\x93\x5d\xa3\x9f\x44\x14\x97\xe0\x9d\x13\x22\xde\x36\xa0"

const bitrotHashSize = 32

func ceilDiv(n, d int64) int64 {
	if n <= 0 {
		return 0
	}
	return (n + d - 1) / d
}

func shardSize(blockSize int64, dataBlocks int) int64 {
	return ceilDiv(blockSize, int64(dataBlocks))
}

func shardFileSize(partSize, blockSize int64, dataBlocks int) int64 {
	if partSize <= 0 {
		return 0
	}
	full := partSize / blockSize
	rem := partSize % blockSize
	sz := shardSize(blockSize, dataBlocks)
	return full*sz + ceilDiv(rem, int64(dataBlocks))
}

func blockShardLengths(partSize, blockSize int64, dataBlocks int) ([]int64, error) {
	if partSize < 0 || blockSize <= 0 || dataBlocks <= 0 {
		return nil, errors.New("invalid erasure geometry for part")
	}
	if partSize == 0 {
		return nil, nil
	}
	full := partSize / blockSize
	rem := partSize % blockSize
	out := make([]int64, 0, full+1)
	for i := int64(0); i < full; i++ {
		out = append(out, shardSize(blockSize, dataBlocks))
	}
	if rem > 0 {
		out = append(out, ceilDiv(rem, int64(dataBlocks)))
	}
	return out, nil
}

func encodedShardSize(partSize, blockSize int64, dataBlocks int) (int64, error) {
	blocks, err := blockShardLengths(partSize, blockSize, dataBlocks)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, n := range blocks {
		total += bitrotHashSize + n
	}
	return total, nil
}

func verifyBitrotChunk(hashBytes, data []byte) bool {
	h, err := highwayhash.New([]byte(magicHighwayHash256Key))
	if err != nil {
		return false
	}
	_, _ = h.Write(data)
	sum := h.Sum(nil)
	return bytes.Equal(sum, hashBytes)
}

// VerifyBitrotBuffer verifies one encoded inline or part buffer for a stored
// part size.
func VerifyBitrotBuffer(encoded []byte, partSize, blockSize int64, dataBlocks int) error {
	blocks, err := blockShardLengths(partSize, blockSize, dataBlocks)
	if err != nil {
		return err
	}
	pos := 0
	for _, n := range blocks {
		if n == 0 {
			continue
		}
		if len(encoded)-pos < bitrotHashSize+int(n) {
			return errors.New("truncated bitrot shard stream")
		}
		hashBytes := encoded[pos : pos+bitrotHashSize]
		pos += bitrotHashSize
		data := encoded[pos : pos+int(n)]
		pos += int(n)
		if !verifyBitrotChunk(hashBytes, data) {
			return errors.New("bitrot checksum mismatch")
		}
	}
	if pos != len(encoded) {
		return fmt.Errorf("trailing bitrot shard bytes: %d", len(encoded)-pos)
	}
	return nil
}

// VerifyBitrotFile verifies a part file on disk without loading it all at once.
func VerifyBitrotFile(path string, partSize, blockSize int64, dataBlocks int) error {
	blocks, err := blockShardLengths(partSize, blockSize, dataBlocks)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	want, err := encodedShardSize(partSize, blockSize, dataBlocks)
	if err != nil {
		return err
	}
	if st.Size() != want {
		return fmt.Errorf("part size %d, want %d", st.Size(), want)
	}
	h, err := highwayhash.New([]byte(magicHighwayHash256Key))
	if err != nil {
		return err
	}
	for _, n := range blocks {
		if n == 0 {
			continue
		}
		hashBytes := make([]byte, bitrotHashSize)
		if _, err := f.Read(hashBytes); err != nil {
			return err
		}
		data := make([]byte, int(n))
		if _, err := f.Read(data); err != nil {
			return err
		}
		h.Reset()
		_, _ = h.Write(data)
		if !bytes.Equal(h.Sum(nil), hashBytes) {
			return errors.New("bitrot checksum mismatch")
		}
	}
	// Ensure EOF and no trailing bytes.
	var extra [1]byte
	if n, _ := f.Read(extra[:]); n != 0 {
		return errors.New("trailing bitrot bytes")
	}
	if st.Size() != want {
		return fmt.Errorf("part size %d, want %d", st.Size(), want)
	}
	return nil
}

// ObjectSource describes one drive's view of an object.
type ObjectSource struct {
	DriveIndex int
	Root       string
	ObjectRel  string // relative to drive root, includes bucket
	Meta       *Meta
}

// DecodeSystemObjectContent reconstructs the logical stored bytes of the
// single null-version object on all drives. It supports inline and multipart
// erasure-coded objects and verifies bitrot and parity.
func DecodeSystemObjectContent(sources []ObjectSource) ([]byte, error) {
	if len(sources) < 2 {
		return nil, errors.New("source object requires at least 2 drives")
	}
	var baseObject *Object
	var baseHeader Header
	for i, src := range sources {
		if len(src.Meta.Entries) != 1 {
			return nil, fmt.Errorf("system object %s on drive %d has %d versions", src.ObjectRel, src.DriveIndex, len(src.Meta.Entries))
		}
		entry := src.Meta.Entries[0]
		if entry.Version.Type != 1 || entry.Version.Object == nil {
			return nil, fmt.Errorf("system object %s on drive %d is not an object", src.ObjectRel, src.DriveIndex)
		}
		if entry.Header.VersionID != [16]byte{} {
			return nil, fmt.Errorf("system object %s on drive %d is not a null version", src.ObjectRel, src.DriveIndex)
		}
		if i == 0 {
			baseObject = entry.Version.Object
			baseHeader = entry.Header
		} else {
			obj := entry.Version.Object
			if obj.ErasureM != baseObject.ErasureM || obj.ErasureN != baseObject.ErasureN ||
				obj.ErasureBlockSize != baseObject.ErasureBlockSize || obj.DataDir != baseObject.DataDir ||
				obj.Size != baseObject.Size || len(obj.PartNumbers) != len(baseObject.PartNumbers) {
				return nil, fmt.Errorf("system object %s metadata differs on drive %d", src.ObjectRel, src.DriveIndex)
			}
		}
	}
	m := baseObject.ErasureM
	n := baseObject.ErasureN
	if m <= 0 || n <= 0 || m+n != len(sources) {
		return nil, fmt.Errorf("system object %s erasure geometry %d/%d does not match %d drives", sources[0].ObjectRel, m, n, len(sources))
	}
	enc, err := reedsolomon.New(m, n)
	if err != nil {
		return nil, err
	}
	// Verify drive shard indexes are a permutation of 1..m+n.
	shardIndexByDrive := make(map[int]int, len(sources))
	seenShard := make(map[int]struct{}, len(sources))
	for _, src := range sources {
		idx := src.Meta.Entries[0].Version.Object.ErasureIndex
		if idx < 1 || idx > m+n {
			return nil, fmt.Errorf("invalid erasure index %d", idx)
		}
		if _, ok := seenShard[idx]; ok {
			return nil, fmt.Errorf("duplicate erasure index %d", idx)
		}
		seenShard[idx] = struct{}{}
		shardIndexByDrive[src.DriveIndex] = idx - 1
	}
	inline := len(sources[0].Meta.Inline) > 0 || baseHeader.Flags&0x04 != 0
	var out []byte
	for partIdx, partNum := range baseObject.PartNumbers {
		partSize := baseObject.PartSizes[partIdx]
		blocks, err := blockShardLengths(partSize, baseObject.ErasureBlockSize, m)
		if err != nil {
			return nil, err
		}
		blockShards := make([][][]byte, len(blocks))
		for b := range blocks {
			blockShards[b] = make([][]byte, m+n)
			for _, src := range sources {
				obj := src.Meta.Entries[0].Version.Object
				shardIdx := shardIndexByDrive[src.DriveIndex]
				var encoded []byte
				if inline {
					key := versionKey([16]byte{})
					var ok bool
					encoded, ok = src.Meta.Inline[key]
					if !ok {
						return nil, fmt.Errorf("inline data missing on drive %d", src.DriveIndex)
					}
					if len(baseObject.PartNumbers) != 1 {
						return nil, errors.New("inline system object with multiple parts")
					}
				} else {
					partPath := fmt.Sprintf("%s/%s/%s/part.%d", src.Root, src.ObjectRel, uuidString(obj.DataDir), partNum)
					encoded, err = os.ReadFile(partPath)
					if err != nil {
						return nil, err
					}
				}
				// Unwrap the requested block from the encoded shard stream.
				pos := int64(0)
				for bi, bl := range blocks {
					if bl == 0 {
						continue
					}
					chunkTotal := bitrotHashSize + bl
					if int64(len(encoded))-pos < chunkTotal {
						return nil, errors.New("truncated encoded shard stream")
					}
					hashBytes := encoded[pos : pos+bitrotHashSize]
					pos += bitrotHashSize
					data := encoded[pos : pos+bl]
					pos += bl
					if !verifyBitrotChunk(hashBytes, data) {
						return nil, fmt.Errorf("bitrot mismatch on drive %d", src.DriveIndex)
					}
					if bi == b {
						blockShards[b][shardIdx] = append([]byte(nil), data...)
					}
				}
				if pos != int64(len(encoded)) {
					return nil, errors.New("trailing encoded shard bytes")
				}
			}
			// Verify parity and reconstruct data shards.
			ok, err := enc.Verify(blockShards[b])
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, errors.New("erasure parity mismatch")
			}
		}
		// Reconstruct and join blocks in order.
		for b, blockLen := range blocks {
			if blockLen == 0 {
				continue
			}
			dataShardLen := ceilDiv(blockLen*int64(m), int64(m))
			_ = dataShardLen
			// Each shard has length blockLen (already equal in size).
			joined := make([]byte, 0, int(blockLen)*m)
			for i := 0; i < m; i++ {
				joined = append(joined, blockShards[b][i]...)
			}
			originalLen := baseObject.ErasureBlockSize
			if int64(len(blocks)) == 1 || b == len(blocks)-1 {
				rem := partSize % baseObject.ErasureBlockSize
				if rem > 0 {
					originalLen = rem
				}
			}
			if int64(len(joined)) < originalLen {
				return nil, errors.New("decoded block shorter than expected")
			}
			out = append(out, joined[:originalLen]...)
		}
	}
	if int64(len(out)) != baseObject.Size {
		return nil, fmt.Errorf("decoded system object size %d, want %d", len(out), baseObject.Size)
	}
	return out, nil
}

func uuidString(id [16]byte) string {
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

func init() {
	// Prevent accidental unused import errors if build tags change.
	_ = binary.LittleEndian
}
