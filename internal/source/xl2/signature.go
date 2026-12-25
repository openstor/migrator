// SPDX-License-Identifier: AGPL-3.0-only
// MinIO-derived AGPLv3 material: format/signature/default definitions adapted from
// MinIO, Inc. (https://github.com/minio/minio),
// commit 7aac2a2c5b7c882e68c1ce017d8256be2feea27f, GNU AGPLv3.

package xl2

import (
	"encoding/binary"
	"errors"

	"github.com/cespare/xxhash/v2"
	"github.com/tinylib/msgp/msgp"
	"github.com/zeebo/xxh3"
)

func validateSignature(h Header, v Version) error {
	var want [4]byte
	switch v.Type {
	case 1:
		want = objectSignature(v.Object)
	case 2:
		want = deleteMarkerSignature(v.DeleteMarker)
	default:
		return errors.New("unsupported signature type")
	}
	if want != h.Signature {
		return errors.New("source signature mismatch")
	}
	return nil
}

func hashDeterministicString(m map[string]string) uint64 {
	crc := uint64(0xc2b40bbac11a7295)
	for k, v := range m {
		crc ^= (xxh3.HashString(k) ^ 0x4ee3bbaf7ab2506b) + (xxh3.HashString(v) ^ 0x8da4c8da66194257)
	}
	return crc
}

func hashDeterministicBytes(m map[string][]byte) uint64 {
	crc := uint64(0x1bbc7e1dde654743)
	for k, v := range m {
		crc ^= (xxh3.HashString(k) ^ 0x4ee3bbaf7ab2506b) + (xxh3.Hash(v) ^ 0x8da4c8da66194257)
	}
	return crc
}

func objectSignature(orig *Object) [4]byte {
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
	crc := hashDeterministicString(orig.MetaUser) ^ hashDeterministicBytes(orig.MetaSys)
	c.MetaSys = nil
	c.MetaUser = nil
	bts := marshalSourceObject(&c)
	crc ^= xxhash.Sum64(bts)
	var out [4]byte
	binary.LittleEndian.PutUint32(out[:], uint32(crc^(crc>>32)))
	return out
}

func deleteMarkerSignature(orig *DeleteMarker) [4]byte {
	c := *orig
	crc := hashDeterministicBytes(c.MetaSys)
	c.MetaSys = nil
	bts := marshalSourceDeleteMarker(&c)
	crc ^= xxhash.Sum64(bts)
	var out [4]byte
	binary.LittleEndian.PutUint32(out[:], uint32(crc^(crc>>32)))
	return out
}

func marshalSourceObject(o *Object) []byte {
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

func marshalSourceDeleteMarker(d *DeleteMarker) []byte {
	fieldCount := uint32(3)
	if d.MetaSys == nil {
		fieldCount--
	}
	var out []byte
	out = append(out, 0x80|byte(fieldCount))
	if fieldCount != 0 {
		out = append(out, 0xa2, 'I', 'D')
		out = msgp.AppendBytes(out, d.VersionID[:])
		out = append(out, 0xa5, 'M', 'T', 'i', 'm', 'e')
		out = msgp.AppendInt64(out, d.ModTime)
		if d.MetaSys != nil {
			out = append(out, 0xa7, 'M', 'e', 't', 'a', 'S', 'y', 's')
			out = msgp.AppendMapHeader(out, uint32(len(d.MetaSys)))
			for k, v := range d.MetaSys {
				out = msgp.AppendString(out, k)
				out = msgp.AppendBytes(out, v)
			}
		}
	}
	return out
}
