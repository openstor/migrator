// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/openstor/openstor/pkg/migration"
	"github.com/tinylib/msgp/msgp"
)

type SourceBucketMetadata struct {
	Name                             string
	Created                          time.Time
	LockEnabled                      bool
	PolicyConfigJSON                 []byte
	NotificationConfigXML            []byte
	LifecycleConfigXML               []byte
	ObjectLockConfigXML              []byte
	VersioningConfigXML              []byte
	EncryptionConfigXML              []byte
	TaggingConfigXML                 []byte
	QuotaConfigJSON                  []byte
	ReplicationConfigXML             []byte
	BucketTargetsConfigJSON          []byte
	BucketTargetsConfigMetaJSON      []byte
	PolicyConfigUpdatedAt            time.Time
	ObjectLockConfigUpdatedAt        time.Time
	EncryptionConfigUpdatedAt        time.Time
	TaggingConfigUpdatedAt           time.Time
	QuotaConfigUpdatedAt             time.Time
	ReplicationConfigUpdatedAt       time.Time
	VersioningConfigUpdatedAt        time.Time
	LifecycleConfigUpdatedAt         time.Time
	NotificationConfigUpdatedAt      time.Time
	BucketTargetsConfigUpdatedAt     time.Time
	BucketTargetsConfigMetaUpdatedAt time.Time
}

var sourceBucketMetadataFields = []string{
	"Name", "Created", "LockEnabled", "PolicyConfigJSON", "NotificationConfigXML",
	"LifecycleConfigXML", "ObjectLockConfigXML", "VersioningConfigXML",
	"EncryptionConfigXML", "TaggingConfigXML", "QuotaConfigJSON",
	"ReplicationConfigXML", "BucketTargetsConfigJSON", "BucketTargetsConfigMetaJSON",
	"PolicyConfigUpdatedAt", "ObjectLockConfigUpdatedAt", "EncryptionConfigUpdatedAt",
	"TaggingConfigUpdatedAt", "QuotaConfigUpdatedAt", "ReplicationConfigUpdatedAt",
	"VersioningConfigUpdatedAt", "LifecycleConfigUpdatedAt", "NotificationConfigUpdatedAt",
	"BucketTargetsConfigUpdatedAt", "BucketTargetsConfigMetaUpdatedAt",
}

func decodeSourceBucketMetadata(data []byte) (SourceBucketMetadata, error) {
	var out SourceBucketMetadata
	if len(data) <= 4 || binary.LittleEndian.Uint16(data[0:2]) != 1 || binary.LittleEndian.Uint16(data[2:4]) != 1 {
		return out, errors.New("unsupported source bucket metadata header")
	}
	rest := data[4:]
	count, rest, err := msgp.ReadMapHeaderBytes(rest)
	if err != nil {
		return out, err
	}
	allowed := make(map[string]struct{}, len(sourceBucketMetadataFields))
	for _, f := range sourceBucketMetadataFields {
		allowed[f] = struct{}{}
	}
	seen := make(map[string]struct{}, count)
	for i := uint32(0); i < count; i++ {
		var key []byte
		key, rest, err = msgp.ReadMapKeyZC(rest)
		if err != nil {
			return out, err
		}
		ks := string(key)
		if _, ok := allowed[ks]; !ok {
			return out, fmt.Errorf("unknown source bucket metadata field %q", ks)
		}
		if _, dup := seen[ks]; dup {
			return out, fmt.Errorf("duplicate source bucket metadata field %q", ks)
		}
		seen[ks] = struct{}{}
		switch ks {
		case "Name":
			out.Name, rest, err = msgp.ReadStringBytes(rest)
		case "Created":
			out.Created, rest, err = msgp.ReadTimeBytes(rest)
		case "LockEnabled":
			out.LockEnabled, rest, err = msgp.ReadBoolBytes(rest)
		case "PolicyConfigJSON":
			out.PolicyConfigJSON, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "NotificationConfigXML":
			out.NotificationConfigXML, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "LifecycleConfigXML":
			out.LifecycleConfigXML, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "ObjectLockConfigXML":
			out.ObjectLockConfigXML, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "VersioningConfigXML":
			out.VersioningConfigXML, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "EncryptionConfigXML":
			out.EncryptionConfigXML, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "TaggingConfigXML":
			out.TaggingConfigXML, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "QuotaConfigJSON":
			out.QuotaConfigJSON, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "ReplicationConfigXML":
			out.ReplicationConfigXML, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "BucketTargetsConfigJSON":
			out.BucketTargetsConfigJSON, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "BucketTargetsConfigMetaJSON":
			out.BucketTargetsConfigMetaJSON, rest, err = msgp.ReadBytesBytes(rest, nil)
		case "PolicyConfigUpdatedAt":
			out.PolicyConfigUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		case "ObjectLockConfigUpdatedAt":
			out.ObjectLockConfigUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		case "EncryptionConfigUpdatedAt":
			out.EncryptionConfigUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		case "TaggingConfigUpdatedAt":
			out.TaggingConfigUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		case "QuotaConfigUpdatedAt":
			out.QuotaConfigUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		case "ReplicationConfigUpdatedAt":
			out.ReplicationConfigUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		case "VersioningConfigUpdatedAt":
			out.VersioningConfigUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		case "LifecycleConfigUpdatedAt":
			out.LifecycleConfigUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		case "NotificationConfigUpdatedAt":
			out.NotificationConfigUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		case "BucketTargetsConfigUpdatedAt":
			out.BucketTargetsConfigUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		case "BucketTargetsConfigMetaUpdatedAt":
			out.BucketTargetsConfigMetaUpdatedAt, rest, err = msgp.ReadTimeBytes(rest)
		}
		if err != nil {
			return out, fmt.Errorf("field %s: %w", ks, err)
		}
	}
	if len(rest) != 0 {
		return out, errors.New("trailing source bucket metadata bytes")
	}
	for _, f := range sourceBucketMetadataFields {
		if _, ok := seen[f]; !ok {
			return out, fmt.Errorf("missing source bucket metadata field %q", f)
		}
	}
	return out, nil
}

func decodeStrictJSON(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("trailing JSON value")
		}
		return err
	}
	return nil
}

type sourceCredentials struct {
	AccessKey    string         `json:"accessKey,omitempty"`
	SecretKey    string         `json:"secretKey,omitempty"`
	Expiration   time.Time      `json:"expiration,omitempty"`
	SessionToken string         `json:"sessionToken,omitempty"`
	Status       string         `json:"status,omitempty"`
	ParentUser   string         `json:"parentUser,omitempty"`
	Groups       []string       `json:"groups,omitempty"`
	Claims       map[string]any `json:"claims,omitempty"`
	Name         string         `json:"name,omitempty"`
	Description  string         `json:"description,omitempty"`
	Comment      string         `json:"comment,omitempty"`
}

type sourceUserIdentity struct {
	Version     int               `json:"version"`
	Credentials sourceCredentials `json:"credentials"`
	UpdatedAt   time.Time         `json:"updatedAt"`
}

type sourceGroupInfo struct {
	Version   int       `json:"version"`
	Status    string    `json:"status"`
	Members   []string  `json:"members"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type sourceMappedPolicy struct {
	Version   int       `json:"version"`
	Policies  string    `json:"policy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type sourcePolicyDoc struct {
	Version    int             `json:"Version,omitempty"`
	Policy     json.RawMessage `json:"Policy"`
	CreateDate time.Time       `json:"CreateDate"`
	UpdateDate time.Time       `json:"UpdateDate"`
}

func convertSourceUserIdentity(data []byte, serviceAccount bool, targetRootSecret string) ([]byte, error) {
	var src sourceUserIdentity
	if err := decodeStrictJSON(data, &src); err != nil {
		return nil, fmt.Errorf("source IAM identity: %w", err)
	}
	if src.Version != 1 {
		return nil, fmt.Errorf("unsupported source IAM identity version %d", src.Version)
	}
	// Names/descriptions/comments are display-only MinIO credential metadata;
	// target credentials have no field for them. Reject non-empty unknown
	// claims rather than silently losing authorization semantics.
	if len(src.Credentials.Claims) != 0 {
		return nil, fmt.Errorf("unsupported IAM credential claims: %v", src.Credentials.Claims)
	}
	if src.Credentials.Name != "" || src.Credentials.Description != "" || src.Credentials.Comment != "" {
		return nil, errors.New("unsupported IAM credential display metadata")
	}
	out := migration.IAMUserIdentityV1{
		Version:     1,
		Credentials: authCredentialsFromSource(src.Credentials),
	}
	if serviceAccount {
		if targetRootSecret == "" {
			return nil, errors.New("service account identity requires target root credentials for session token re-signing")
		}
		if out.Credentials.ParentUser == "" || out.Credentials.SessionToken == "" {
			return nil, errors.New("service account identity is missing parent user or session token")
		}
		token, err := resignServiceAccountToken(out.Credentials.AccessKey, out.Credentials.ParentUser, out.Credentials.SecretKey, out.Credentials.SessionToken, targetRootSecret)
		if err != nil {
			return nil, err
		}
		out.Credentials.SessionToken = token
	}
	return migration.EncodeIAMUserIdentity(out)
}

func authCredentialsFromSource(src sourceCredentials) (out migration.IAMCredentialsV1) {
	out.AccessKey = src.AccessKey
	out.SecretKey = src.SecretKey
	out.Expiration = src.Expiration
	out.SessionToken = src.SessionToken
	out.Status = src.Status
	out.ParentUser = src.ParentUser
	out.Groups = append([]string(nil), src.Groups...)
	return out
}

func convertSourceGroup(data []byte) ([]byte, error) {
	var src sourceGroupInfo
	if err := decodeStrictJSON(data, &src); err != nil {
		return nil, fmt.Errorf("source IAM group: %w", err)
	}
	if src.Version != 1 {
		return nil, fmt.Errorf("unsupported source IAM group version %d", src.Version)
	}
	out := migration.IAMGroupV1{Version: 1, Status: src.Status, Members: src.Members}
	return migration.EncodeIAMGroup(out)
}

func convertSourceMappedPolicy(data []byte) ([]byte, error) {
	var src sourceMappedPolicy
	if err := decodeStrictJSON(data, &src); err != nil {
		return nil, fmt.Errorf("source IAM mapped policy: %w", err)
	}
	if src.Version != 1 {
		return nil, fmt.Errorf("unsupported source IAM mapped policy version %d", src.Version)
	}
	out := migration.IAMMappedPolicyV1{Version: 1, Policies: src.Policies}
	return migration.EncodeIAMMappedPolicy(out)
}

func convertSourcePolicy(data []byte) ([]byte, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("source IAM policy: %w", err)
	}
	policyJSON := data
	if _, hasPolicy := raw["Policy"]; hasPolicy {
		allowed := map[string]bool{"Version": true, "Policy": true, "CreateDate": true, "UpdateDate": true}
		for k := range raw {
			if !allowed[k] {
				return nil, fmt.Errorf("unknown source IAM policy document field %q", k)
			}
		}
		var doc sourcePolicyDoc
		if err := decodeStrictJSON(data, &doc); err != nil {
			return nil, fmt.Errorf("source IAM policy wrapper: %w", err)
		}
		policyJSON = doc.Policy
	}
	policy, err := migration.DecodeIAMPolicy(policyJSON)
	if err != nil {
		return nil, err
	}
	return migration.EncodeIAMPolicy(policy)
}

func convertSourceFormatJSON(data []byte) ([]byte, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	for k := range raw {
		switch k {
		case "version", "format", "id", "xl":
		default:
			return nil, fmt.Errorf("unknown source format.json field %q", k)
		}
	}
	var src migration.FormatErasureV3
	if err := decodeStrictJSON(data, &src); err != nil {
		return nil, fmt.Errorf("source format.json: %w", err)
	}
	if src.Format != "xl" {
		return nil, fmt.Errorf("source backend format %q is unsupported", src.Format)
	}
	if src.XL.Version != "3" {
		return nil, fmt.Errorf("source xl format version %q is unsupported", src.XL.Version)
	}
	if len(src.XL.Sets) != 1 || len(src.XL.Sets[0]) != 4 {
		return nil, fmt.Errorf("source topology must be one 4-drive set: %v", src.XL.Sets)
	}
	if src.XL.DistributionAlgo != "SIPMOD+PARITY" {
		return nil, fmt.Errorf("source distribution algorithm %q is unsupported", src.XL.DistributionAlgo)
	}
	return migration.EncodeFormatJSON(src)
}

func resignServiceAccountToken(accessKey, parentUser, sourceSecret, sourceToken, targetRootSecret string) (string, error) {
	parts := strings.Split(sourceToken, ".")
	if len(parts) != 3 {
		return "", errors.New("service account session token is not a JWT")
	}
	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", fmt.Errorf("service account token header: %w", err)
	}
	var hdr struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	if err := decodeStrictJSON(header, &hdr); err != nil || hdr.Alg != "HS512" {
		return "", errors.New("service account session token must use HS512")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("service account token payload: %w", err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", fmt.Errorf("service account token signature: %w", err)
	}
	// MinIO signs service-account session tokens with the service account's
	// own secret key. Verify that signature before trusting token claims.
	mac := hmac.New(sha512.New, []byte(sourceSecret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(mac.Sum(nil), sig) {
		return "", errors.New("service account session token signature does not match source secret")
	}
	var claims map[string]any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&claims); err != nil {
		return "", fmt.Errorf("service account token claims: %w", err)
	}
	if len(claims) == 0 {
		return "", errors.New("service account token has no claims")
	}
	if ak, _ := claims["accessKey"].(string); ak != accessKey {
		return "", errors.New("service account token accessKey claim mismatch")
	}
	if parent, _ := claims["parent"].(string); parent != parentUser {
		return "", errors.New("service account token parent claim mismatch")
	}
	saPolicy, _ := claims["sa-policy"].(string)
	if saPolicy != "embedded-policy" && saPolicy != "inherited-policy" {
		return "", fmt.Errorf("unsupported service account policy type %q", saPolicy)
	}
	if saPolicy == "embedded-policy" {
		encoded, _ := claims["sessionPolicy"].(string)
		policyBytes, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return "", fmt.Errorf("service account embedded policy encoding: %w", err)
		}
		if _, err := migration.DecodeIAMPolicy(policyBytes); err != nil {
			return "", fmt.Errorf("service account embedded policy: %w", err)
		}
	} else if _, exists := claims["sessionPolicy"]; exists {
		return "", errors.New("inherited service account token unexpectedly carries a session policy")
	}
	newPayload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS512","typ":"JWT"}`))
	body := base64.RawURLEncoding.EncodeToString(newPayload)
	signingInput := head + "." + body
	mac = hmac.New(sha512.New, []byte(targetRootSecret))
	mac.Write([]byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
