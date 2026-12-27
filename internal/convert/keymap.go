// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	objectlock "github.com/openstor/openstor/pkg/bucket/object/lock"
	"github.com/openstor/openstor/pkg/s3/checksum"
)

const (
	sourcePrefixLower = "x-minio-internal-"
	targetPrefixLower = "x-openstor-internal-"
	sourcePrefixUpper = "X-Minio-Internal-"
	targetPrefixUpper = "X-OpenStor-Internal-"
)

type mappedMeta struct {
	MetaSys        map[string][]byte
	MetaUser       map[string]string
	NeedsMasterKey bool
	HasSSEC        bool
	HasSSE         bool
	HasCompression bool
	InlineSentinel bool
	Notes          []string
}

func mapObjectMetadata(metaSys map[string][]byte, metaUser map[string]string) (mappedMeta, error) {
	out := mappedMeta{
		MetaSys:  make(map[string][]byte),
		MetaUser: make(map[string]string, len(metaUser)),
	}
	if len(metaSys) > 0 {
		out.MetaSys = make(map[string][]byte, len(metaSys))
	}
	seenLower := make(map[string]string)
	for k, v := range metaSys {
		if !utf8.ValidString(k) {
			return mappedMeta{}, fmt.Errorf("non-UTF-8 reserved metadata key")
		}
		if !utf8.Valid(v) {
			return mappedMeta{}, fmt.Errorf("non-UTF-8 reserved metadata value for %q", k)
		}
		targetKey, drop, kind, err := mapReservedKey(k, v)
		if err != nil {
			return mappedMeta{}, err
		}
		if drop {
			out.InlineSentinel = true
			continue
		}
		lower := strings.ToLower(targetKey)
		if prev, ok := seenLower[lower]; ok && prev != targetKey {
			return mappedMeta{}, fmt.Errorf("metadata key collision: %q and %q map to %q", prev, targetKey, targetKey)
		}
		seenLower[lower] = targetKey
		if _, exists := out.MetaSys[targetKey]; exists {
			return mappedMeta{}, fmt.Errorf("duplicate target metadata key %q", targetKey)
		}
		out.MetaSys[targetKey] = append([]byte(nil), v...)
		switch kind {
		case keyCompression:
			out.HasCompression = true
		case keySSEC:
			out.HasSSEC = true
		case keySSE:
			out.HasSSE = true
		case keyMasterKey:
			out.NeedsMasterKey = true
		}
	}
	seenUserLower := make(map[string]string, len(metaUser))
	for k, v := range metaUser {
		if !utf8.ValidString(k) || !utf8.ValidString(v) {
			return mappedMeta{}, fmt.Errorf("non-UTF-8 user metadata entry %q", k)
		}
		lower := strings.ToLower(k)
		if strings.HasPrefix(lower, sourcePrefixLower) || strings.HasPrefix(lower, targetPrefixLower) ||
			strings.HasPrefix(lower, "x-amz-meta-"+sourcePrefixLower) || strings.HasPrefix(lower, "x-amz-meta-"+targetPrefixLower) {
			return mappedMeta{}, fmt.Errorf("reserved user metadata key %q", k)
		}
		if lower == "x-minio-multipart-checksum" || lower == "x-minio-multipart-checksum-type" {
			return mappedMeta{}, fmt.Errorf("unsupported active multipart checksum metadata key %q", k)
		}
		if prev, ok := seenUserLower[lower]; ok && prev != k {
			return mappedMeta{}, fmt.Errorf("case-colliding user metadata keys %q and %q", prev, k)
		}
		seenUserLower[lower] = k
		out.MetaUser[k] = v
	}
	if err := validateEncryptionMetadata(out); err != nil {
		return mappedMeta{}, err
	}
	return out, nil
}

func validateEncryptionMetadata(m mappedMeta) error {
	const (
		prefix       = targetPrefixUpper
		ivKey        = prefix + "Server-Side-Encryption-Iv"
		algoKey      = prefix + "Server-Side-Encryption-Seal-Algorithm"
		ssecKey      = prefix + "Server-Side-Encryption-Sealed-Key"
		s3Key        = prefix + "Server-Side-Encryption-S3-Sealed-Key"
		kmsKeyID     = prefix + "Server-Side-Encryption-S3-Kms-Key-Id"
		kmsSealedKey = prefix + "Server-Side-Encryption-S3-Kms-Sealed-Key"
	)
	has := func(k string) bool { _, ok := m.MetaSys[k]; return ok }
	hasSSEC := has(ssecKey)
	hasS3 := has(s3Key)
	hasKMSKeyID := has(kmsKeyID)
	hasKMSSealed := has(kmsSealedKey)
	if hasSSEC && (hasS3 || hasKMSKeyID || hasKMSSealed) {
		return fmt.Errorf("mixed SSE-C and SSE-S3 metadata markers")
	}
	if hasKMSKeyID != hasKMSSealed {
		return fmt.Errorf("incomplete local SSE-S3 KMS metadata")
	}
	if hasS3 && !hasKMSKeyID {
		return fmt.Errorf("SSE-S3 metadata missing local KMS fields")
	}
	if hasKMSSealed && !hasS3 {
		return fmt.Errorf("local SSE-S3 KMS metadata missing sealed object key")
	}
	if !hasSSEC && !hasS3 {
		if has(ivKey) || has(algoKey) || hasKMSKeyID || hasKMSSealed {
			return fmt.Errorf("partial SSE metadata without encryption scheme")
		}
		return nil
	}
	if !has(ivKey) || !has(algoKey) {
		return fmt.Errorf("encryption metadata missing IV or seal algorithm")
	}
	iv, err := base64.StdEncoding.DecodeString(string(m.MetaSys[ivKey]))
	if err != nil || len(iv) != 32 {
		return fmt.Errorf("invalid encryption metadata IV")
	}
	algo := string(m.MetaSys[algoKey])
	if algo != "DAREv2-HMAC-SHA256" && algo != "DARE-SHA256" {
		return fmt.Errorf("unsupported encryption seal algorithm %q", algo)
	}
	sealedKey := ssecKey
	if hasS3 {
		sealedKey = s3Key
	}
	sealed, err := base64.StdEncoding.DecodeString(string(m.MetaSys[sealedKey]))
	if err != nil || len(sealed) != 64 {
		return fmt.Errorf("invalid sealed object key metadata")
	}
	if hasS3 {
		if string(m.MetaSys[kmsKeyID]) == "" {
			return fmt.Errorf("empty local SSE-S3 key id")
		}
		if _, err := base64.StdEncoding.DecodeString(string(m.MetaSys[kmsSealedKey])); err != nil {
			return fmt.Errorf("invalid local SSE-S3 sealed KMS data key")
		}
	}
	return nil
}

type keyKind int

const (
	keyUnknown keyKind = iota
	keyCompression
	keySSEC
	keySSE
	keyMasterKey
)

func mapReservedKey(k string, v []byte) (target string, drop bool, kind keyKind, err error) {
	lower := strings.ToLower(k)
	if !strings.HasPrefix(lower, sourcePrefixLower) {
		if strings.HasPrefix(lower, targetPrefixLower) {
			return "", false, keyUnknown, fmt.Errorf("source already contains target reserved metadata key %q", k)
		}
		return "", false, keyUnknown, fmt.Errorf("source MetaSys key %q is not a reserved MinIO key", k)
	}
	switch lower {
	case sourcePrefixLower + "inline-data":
		return "", true, keyUnknown, nil
	case sourcePrefixLower + "purgestatus":
		return "purgestatus", false, keyUnknown, nil
	case sourcePrefixLower + "replication-status", sourcePrefixLower + "replica-status":
		val := strings.ToUpper(string(v))
		switch val {
		case "PENDING", "COMPLETED", "FAILED", "REPLICA":
			return "X-Amz-Replication-Status", false, keyUnknown, nil
		default:
			return "", false, keyUnknown, fmt.Errorf("unsupported replication status value %q", string(v))
		}
	case sourcePrefixLower + "replication-timestamp":
		return targetPrefixUpper + "Replication-Timestamp", false, keyUnknown, nil
	case sourcePrefixLower + "replica-timestamp":
		return targetPrefixUpper + "Replica-Timestamp", false, keyUnknown, nil
	case sourcePrefixLower + "crc":
		return "", false, keyUnknown, fmt.Errorf("unsupported reserved source metadata key %q: MinIO internal crc is not an S3 logical checksum", k)
	case sourcePrefixLower + "s3-checksum-v1":
		if _, err := checksum.DecodeChecksumMetadata(string(v)); err != nil {
			return "", false, keyUnknown, fmt.Errorf("invalid source checksum metadata %q: %w", k, err)
		}
		return checksum.ChecksumMetadataKey, false, keyUnknown, nil
	case sourcePrefixLower + "s3-part-checksums-v1":
		if _, err := checksum.DecodePartState(string(v)); err != nil {
			return "", false, keyUnknown, fmt.Errorf("invalid source part checksum metadata %q: %w", k, err)
		}
		return checksum.PartStateMetadataKey, false, keyUnknown, nil
	case sourcePrefixLower + "s3-upload-identity-v1":
		if _, err := checksum.DecodeUploadIdentity(string(v)); err != nil {
			return "", false, keyUnknown, fmt.Errorf("invalid source upload identity metadata %q: %w", k, err)
		}
		return checksum.UploadIdentityMetadataKey, false, keyUnknown, nil
	case sourcePrefixLower + "s3-logical-parts-v1":
		marker, err := base64.StdEncoding.DecodeString(string(v))
		if err != nil || len(marker) != sha256.Size || base64.StdEncoding.EncodeToString(marker) != string(v) {
			return "", false, keyUnknown, fmt.Errorf("invalid source logical part state marker %q", k)
		}
		return checksum.LogicalPartStateMetadataKey, false, keyUnknown, nil
	case sourcePrefixLower + "s3-event-hold-v1":
		if _, err := objectlock.DecodeEventHoldState(string(v)); err != nil {
			return "", false, keyUnknown, fmt.Errorf("invalid source event-hold metadata %q: %w", k, err)
		}
		return objectlock.EventHoldMetadataKey, false, keyUnknown, nil
	case sourcePrefixLower + "compression":
		val := string(v)
		if val != "klauspost/compress/s2" && val != "golang/snappy/LZ77" {
			return "", false, keyUnknown, fmt.Errorf("unsupported compression algorithm %q", val)
		}
		return targetPrefixUpper + "compression", false, keyCompression, nil
	case sourcePrefixLower + "actual-size":
		if _, err := strconv.ParseInt(string(v), 10, 64); err != nil {
			return "", false, keyUnknown, fmt.Errorf("invalid actual-size metadata value: %w", err)
		}
		return targetPrefixUpper + "actual-size", false, keyUnknown, nil
	case sourcePrefixLower + "encrypted-multipart", sourcePrefixLower + "encryptedmultipart":
		return targetPrefixUpper + "Encrypted-Multipart", false, keySSE, nil
	case sourcePrefixLower + "server-side-encryption-iv":
		return targetPrefixUpper + "Server-Side-Encryption-Iv", false, keySSE, nil
	case sourcePrefixLower + "server-side-encryption-seal-algorithm":
		val := string(v)
		if val != "DAREv2-HMAC-SHA256" && val != "DARE-SHA256" {
			return "", false, keyUnknown, fmt.Errorf("unsupported encryption seal algorithm %q", val)
		}
		return targetPrefixUpper + "Server-Side-Encryption-Seal-Algorithm", false, keySSE, nil
	case sourcePrefixLower + "server-side-encryption-sealed-key":
		return targetPrefixUpper + "Server-Side-Encryption-Sealed-Key", false, keySSEC, nil
	case sourcePrefixLower + "server-side-encryption-s3-sealed-key":
		return targetPrefixUpper + "Server-Side-Encryption-S3-Sealed-Key", false, keySSE, nil
	case sourcePrefixLower + "server-side-encryption-s3-kms-key-id":
		return targetPrefixUpper + "Server-Side-Encryption-S3-Kms-Key-Id", false, keyMasterKey, nil
	case sourcePrefixLower + "server-side-encryption-s3-kms-sealed-key":
		return targetPrefixUpper + "Server-Side-Encryption-S3-Kms-Sealed-Key", false, keyMasterKey, nil
	case sourcePrefixLower + "server-side-encryption-kms-sealed-key",
		sourcePrefixLower + "server-side-encryption-context":
		return "", false, keyUnknown, fmt.Errorf("SSE-KMS metadata %q is unsupported", k)
	default:
		return "", false, keyUnknown, fmt.Errorf("unsupported reserved source metadata key %q", k)
	}
}
