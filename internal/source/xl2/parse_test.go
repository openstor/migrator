// SPDX-License-Identifier: AGPL-3.0-only

package xl2

import (
	"bytes"
	"testing"

	"github.com/tinylib/msgp/msgp"
)

func TestParseRejectsInvalidEnvelopeAndVersions(t *testing.T) {
	for _, data := range [][]byte{
		nil,
		[]byte("XL2 "),
		[]byte("NOPE\x01\x00\x03\x00"),
		[]byte("XL2 \x02\x00\x03\x00"),
		[]byte("XL2 \x01\x00\x03\x00\x00"),
	} {
		if _, err := Parse(data); err == nil {
			t.Fatalf("expected parse error for %x", data)
		}
	}
}

func TestParseHeaderStrictTuple(t *testing.T) {
	var buf []byte
	buf = msgp.AppendArrayHeader(buf, 7)
	buf = msgp.AppendBytes(buf, make([]byte, 16))
	buf = msgp.AppendInt64(buf, 123)
	buf = msgp.AppendBytes(buf, []byte{1, 2, 3, 4})
	buf = msgp.AppendUint8(buf, 1)
	buf = msgp.AppendUint8(buf, 4)
	buf = msgp.AppendUint8(buf, 2)
	buf = msgp.AppendUint8(buf, 2)
	h, err := parseHeader(buf)
	if err != nil {
		t.Fatal(err)
	}
	if h.Type != 1 || h.Flags != 4 || h.EcM != 2 || h.EcN != 2 || h.ModTime != 123 {
		t.Fatalf("unexpected header %+v", h)
	}
	if _, err := parseHeader(append(buf, 0)); err == nil {
		t.Fatal("expected trailing header rejection")
	}
	bad := append([]byte(nil), buf...)
	bad[0] = 0x98
	if _, err := parseHeader(bad); err == nil {
		t.Fatal("expected tuple length rejection")
	}
}

func TestParseInlineStrict(t *testing.T) {
	var good []byte
	good = append(good, 1)
	good = msgp.AppendMapHeader(good, 1)
	good = msgp.AppendString(good, "null")
	good = msgp.AppendBytes(good, []byte("data"))
	inline, err := parseInline(good)
	if err != nil || !bytes.Equal(inline["null"], []byte("data")) {
		t.Fatalf("inline=%v err=%v", inline, err)
	}
	if _, err := parseInline([]byte{2}); err == nil {
		t.Fatal("expected unsupported inline version rejection")
	}
	var dup []byte
	dup = append(dup, 1)
	dup = msgp.AppendMapHeader(dup, 2)
	dup = msgp.AppendString(dup, "null")
	dup = msgp.AppendBytes(dup, nil)
	dup = msgp.AppendString(dup, "null")
	dup = msgp.AppendBytes(dup, nil)
	if _, err := parseInline(dup); err == nil {
		t.Fatal("expected duplicate inline key rejection")
	}
	if _, err := parseInline(append(good, 0)); err == nil {
		t.Fatal("expected trailing inline bytes rejection")
	}
}

func TestObjectSignatureIgnoresDriveIndexAndDetectsChange(t *testing.T) {
	obj := &Object{
		VersionID: [16]byte{1}, DataDir: [16]byte{2},
		ErasureAlgorithm: 1, ErasureM: 2, ErasureN: 2,
		ErasureBlockSize: 10 << 20, ErasureIndex: 1,
		ErasureDist: []uint8{1, 2, 3, 4}, BitrotChecksumAlgo: 1,
		PartNumbers: []int{1}, PartETags: []string{"etag"},
		PartSizes: []int64{10}, PartActualSizes: []int64{10},
		Size: 10, ModTime: 123,
		MetaUser: map[string]string{"k": "v"},
		MetaSys:  map[string][]byte{"x-minio-internal-inline-data": []byte("true")},
	}
	sig1 := objectSignature(obj)
	obj.ErasureIndex = 4
	if sig2 := objectSignature(obj); sig2 != sig1 {
		t.Fatalf("drive index changed signature: %x != %x", sig1, sig2)
	}
	obj.MetaUser["k"] = "changed"
	if sig3 := objectSignature(obj); sig3 == sig1 {
		t.Fatal("metadata change did not change signature")
	}
}

func TestBitrotVerificationRejectsTamper(t *testing.T) {
	if err := VerifyBitrotBuffer([]byte("short"), 100, 10, 2); err == nil {
		t.Fatal("expected truncated bitrot stream rejection")
	}
}
