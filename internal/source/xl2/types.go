// SPDX-License-Identifier: AGPL-3.0-only
// MinIO-derived AGPLv3 material: format/signature/default definitions adapted from
// MinIO, Inc. (https://github.com/minio/minio),
// commit 7aac2a2c5b7c882e68c1ce017d8256be2feea27f, GNU AGPLv3.

package xl2

// Header is the decoded XL2 version-3 tuple header.
type Header struct {
	VersionID [16]byte
	ModTime   int64
	Signature [4]byte
	Type      uint8
	Flags     uint8
	EcN       uint8
	EcM       uint8
}

// Object is the decoded XL2 v2 object payload.
type Object struct {
	VersionID          [16]byte
	DataDir            [16]byte
	ErasureAlgorithm   uint8
	ErasureM           int
	ErasureN           int
	ErasureBlockSize   int64
	ErasureIndex       int
	ErasureDist        []uint8
	BitrotChecksumAlgo uint8
	PartNumbers        []int
	PartETags          []string
	PartSizes          []int64
	PartActualSizes    []int64
	PartIndices        [][]byte
	Size               int64
	ModTime            int64
	MetaSys            map[string][]byte
	MetaUser           map[string]string
}

// DeleteMarker is the decoded XL2 delete marker payload.
type DeleteMarker struct {
	VersionID [16]byte
	ModTime   int64
	MetaSys   map[string][]byte
}

// Version is a decoded XL2 version entry.
type Version struct {
	Type             uint8
	Object           *Object
	DeleteMarker     *DeleteMarker
	WrittenByVersion uint64
}

// Entry pairs a decoded header with its decoded payload.
type Entry struct {
	Header  Header
	Version Version
}

// Meta is a decoded XL2 1.3 xl.meta file.
type Meta struct {
	Entries []Entry
	Inline  map[string][]byte
}
