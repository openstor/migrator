// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/openstor/openstor-kits/sio"
	secsio "github.com/secure-io/sio-go"
	"golang.org/x/crypto/argon2"
)

type kmsContext map[string]string

func (c kmsContext) MarshalText() ([]byte, error) {
	return json.Marshal(map[string]string(c))
}

type masterKey struct {
	id  string
	key [32]byte
}

func parseMasterKey(value string) (*masterKey, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	parts := strings.SplitN(value, ":", 2)
	if len(parts) != 2 || parts[0] == "" {
		return nil, errors.New("master key must be KEY_ID:64_HEX_CHARS")
	}
	if len(parts[1]) != 64 {
		return nil, errors.New("master key must be 64 hex characters")
	}
	var key [32]byte
	if _, err := hex.Decode(key[:], []byte(parts[1])); err != nil {
		return nil, fmt.Errorf("master key hex: %w", err)
	}
	return &masterKey{id: parts[0], key: key}, nil
}

func sourceMinioBuiltinDecrypt(master [32]byte, ciphertext []byte, associatedData []byte) ([]byte, error) {
	if len(ciphertext) == 0 {
		return nil, errors.New("empty KMS ciphertext")
	}
	algorithm := "AES-256-GCM-HMAC-SHA-256"
	var iv, nonce, body []byte
	if ciphertext[0] == '{' && ciphertext[len(ciphertext)-1] == '}' {
		var legacy struct {
			AEAD  string `json:"aead"`
			IV    []byte `json:"iv"`
			Nonce []byte `json:"nonce"`
			Bytes []byte `json:"bytes"`
		}
		if err := json.Unmarshal(ciphertext, &legacy); err != nil {
			return nil, fmt.Errorf("KMS ciphertext JSON: %w", err)
		}
		if legacy.AEAD != "" {
			algorithm = legacy.AEAD
		}
		iv, nonce, body = legacy.IV, legacy.Nonce, legacy.Bytes
	} else {
		if len(ciphertext) < 28+16 {
			return nil, errors.New("truncated KMS ciphertext")
		}
		body = ciphertext[:len(ciphertext)-28]
		iv = ciphertext[len(ciphertext)-28 : len(ciphertext)-12]
		nonce = ciphertext[len(ciphertext)-12:]
	}
	if len(iv) != 16 || len(nonce) != 12 {
		return nil, errors.New("invalid KMS ciphertext IV/nonce length")
	}
	var block cipher.AEAD
	switch algorithm {
	case "AES-256-GCM-HMAC-SHA-256":
		mac := hmac.New(sha256.New, master[:])
		mac.Write(iv)
		sealingKey := mac.Sum(nil)
		c, err := aes.NewCipher(sealingKey)
		if err != nil {
			return nil, err
		}
		block, err = cipher.NewGCM(c)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported source KMS ciphertext algorithm %q", algorithm)
	}
	plaintext, err := block.Open(nil, nonce, body, associatedData)
	if err != nil {
		return nil, fmt.Errorf("decrypt source KMS data key: %w", err)
	}
	if len(plaintext) != 32 {
		return nil, fmt.Errorf("source KMS data key length %d, want 32", len(plaintext))
	}
	return plaintext, nil
}

type sourceEncryptedConfigMetadata struct {
	KeyID     string           `json:"keyid"`
	KMSKey    []byte           `json:"kmskey"`
	Algorithm secsio.Algorithm `json:"algorithm"`
	Nonce     []byte           `json:"nonce"`
}

// decryptSourceMinioSystemDocument decrypts MinIO server config and IAM
// documents encrypted by the built-in static KMS (MINIO_KMS_SECRET_KEY).
// Plaintext UTF-8 documents are returned unchanged. Encrypted documents use
// MinIO's config encryption envelope and authenticated sio stream.
func decryptSourceMinioSystemDocument(data []byte, objectKey string, mk *masterKey, sourcePassword string) ([]byte, error) {
	if utf8.Valid(data) {
		return data, nil
	}
	if mk == nil && sourcePassword == "" {
		return nil, fmt.Errorf("encrypted source system object %s requires the source local master key or source root credentials", objectKey)
	}
	if mk != nil {
		if plaintext, err := decryptSourceKMSDocument(data, objectKey, mk); err == nil {
			return plaintext, nil
		}
	}
	if sourcePassword != "" {
		if plaintext, err := decryptSourceMadminDocument(sourcePassword, data); err == nil && utf8.Valid(plaintext) {
			return plaintext, nil
		}
	}
	return nil, fmt.Errorf("decrypt source system object %s: unsupported or mismatched encryption credentials", objectKey)
}

func decryptSourceKMSDocument(data []byte, objectKey string, mk *masterKey) ([]byte, error) {
	const maxMetadataSize = 1 << 20
	if len(data) < 5 {
		return nil, fmt.Errorf("encrypted source system object %s is truncated", objectKey)
	}
	if data[0] != 1 {
		return nil, fmt.Errorf("unsupported source config encryption version %d for %s", data[0], objectKey)
	}
	metaLen := binary.LittleEndian.Uint32(data[1:5])
	if metaLen == 0 || metaLen > maxMetadataSize || uint64(5+metaLen) > uint64(len(data)) {
		return nil, fmt.Errorf("invalid source config encryption metadata length for %s", objectKey)
	}
	var metadata sourceEncryptedConfigMetadata
	if err := json.Unmarshal(data[5:5+metaLen], &metadata); err != nil {
		return nil, fmt.Errorf("decode source config encryption metadata for %s: %w", objectKey, err)
	}
	if metadata.KeyID == "" || len(metadata.KMSKey) == 0 || metadata.Algorithm == "" || len(metadata.Nonce) == 0 {
		return nil, fmt.Errorf("incomplete source config encryption metadata for %s", objectKey)
	}
	if metadata.KeyID != mk.id {
		return nil, fmt.Errorf("source system object %s uses KMS key %q, master key is %q", objectKey, metadata.KeyID, mk.id)
	}
	contexts := []kmsContext{
		{".minio.sys": path.Join(".minio.sys", objectKey)},
		{".minio.sys": objectKey},
	}
	var lastErr error
	for _, ctx := range contexts {
		associatedData, err := ctx.MarshalText()
		if err != nil {
			return nil, err
		}
		dek, err := sourceMinioBuiltinDecrypt(mk.key, metadata.KMSKey, associatedData)
		if err != nil {
			lastErr = err
			continue
		}
		stream, err := metadata.Algorithm.Stream(dek)
		if err != nil {
			return nil, fmt.Errorf("source config encryption algorithm %q: %w", metadata.Algorithm, err)
		}
		if stream.NonceSize() != len(metadata.Nonce) {
			return nil, fmt.Errorf("source config encryption nonce length %d, want %d", len(metadata.Nonce), stream.NonceSize())
		}
		reader := stream.DecryptReader(bytes.NewReader(data[5+metaLen:]), metadata.Nonce, nil)
		plaintext, err := io.ReadAll(reader)
		if err != nil {
			lastErr = err
			continue
		}
		if !utf8.Valid(plaintext) {
			lastErr = errors.New("decrypted source config is not valid UTF-8")
			continue
		}
		return plaintext, nil
	}
	if lastErr == nil {
		lastErr = errors.New("decryption failed")
	}
	return nil, fmt.Errorf("decrypt source system object %s: %w", objectKey, lastErr)
}

// decryptSourceMadminDocument decrypts MinIO/OpenStor legacy
// root-credential-protected config or IAM documents. The envelope is
// salt(32) | AEAD ID(1) | nonce(8) | authenticated encrypted stream.
func decryptSourceMadminDocument(password string, data []byte) ([]byte, error) {
	const headerSize = 32 + 1 + 8
	if len(data) <= headerSize {
		return nil, errors.New("truncated root-credential encrypted document")
	}
	salt := data[:32]
	id := data[32]
	nonce := data[33:41]
	key := argon2.IDKey([]byte(password), salt, 1, 64*1024, 4, 32)
	var algorithm secsio.Algorithm
	switch id {
	case 0:
		algorithm = secsio.AES_256_GCM
	case 1:
		algorithm = secsio.ChaCha20Poly1305
	default:
		return nil, fmt.Errorf("unsupported root-credential encryption algorithm id %d", id)
	}
	stream, err := algorithm.Stream(key)
	if err != nil {
		return nil, err
	}
	if stream.NonceSize() != len(nonce) {
		return nil, errors.New("invalid root-credential encryption nonce")
	}
	plaintext, err := io.ReadAll(stream.DecryptReader(bytes.NewReader(data[headerSize:]), nonce, nil))
	if err != nil {
		return nil, errors.New("root-credential document authentication failed")
	}
	if !utf8.Valid(plaintext) {
		return nil, errors.New("decrypted root-credential document is not valid UTF-8")
	}
	return plaintext, nil
}

func targetMasterKeySeal(master [32]byte, keyID string, plaintext []byte, ctx kmsContext) ([]byte, error) {
	ctxBytes, err := ctx.MarshalText()
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, master[:])
	mac.Write([]byte(keyID))
	mac.Write(ctxBytes)
	var derived [32]byte
	copy(derived[:], mac.Sum(nil))
	var out bytes.Buffer
	if _, err := sio.Encrypt(&out, bytes.NewReader(plaintext), sio.Config{Key: derived[:]}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func rewriteLocalSSE3Meta(metaSys map[string][]byte, bucket, object string, mk *masterKey) error {
	const (
		keyIDKey     = "X-OpenStor-Internal-Server-Side-Encryption-S3-Kms-Key-Id"
		sealedDEK    = "X-OpenStor-Internal-Server-Side-Encryption-S3-Kms-Sealed-Key"
		sealedObjKey = "X-OpenStor-Internal-Server-Side-Encryption-S3-Sealed-Key"
	)
	sealedBytes, ok := metaSys[sealedDEK]
	if !ok {
		if _, hasKeyID := metaSys[keyIDKey]; hasKeyID {
			return errors.New("SSE-S3 key ID present without sealed KMS data key")
		}
		if _, hasSealed := metaSys[sealedObjKey]; hasSealed {
			return errors.New("SSE-S3 sealed object key present without local KMS data key")
		}
		return nil
	}
	if mk == nil {
		return errors.New("SSE-S3 object requires a local master key")
	}
	keyID := string(metaSys[keyIDKey])
	if keyID == "" {
		return errors.New("SSE-S3 sealed KMS data key present without key ID")
	}
	kmsCiphertext, err := base64.StdEncoding.DecodeString(string(sealedBytes))
	if err != nil {
		return fmt.Errorf("decode S3-Kms-Sealed-Key: %w", err)
	}
	associatedData, err := (kmsContext{bucket: path.Join(bucket, object)}).MarshalText()
	if err != nil {
		return err
	}
	plaintext, err := sourceMinioBuiltinDecrypt(mk.key, kmsCiphertext, associatedData)
	if err != nil {
		return err
	}
	targetCiphertext, err := targetMasterKeySeal(mk.key, keyID, plaintext, kmsContext{bucket: path.Join(bucket, object)})
	if err != nil {
		return err
	}
	metaSys[sealedDEK] = []byte(base64.StdEncoding.EncodeToString(targetCiphertext))
	return nil
}
