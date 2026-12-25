// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMapReservedKeyMappings(t *testing.T) {
	cases := []struct {
		key     string
		val     string
		want    string
		drop    bool
		wantErr bool
	}{
		{"x-minio-internal-inline-data", "true", "", true, false},
		{"x-minio-internal-purgestatus", "PENDING", "purgestatus", false, false},
		{"x-minio-internal-crc", "abc", "x-openstor-internal-crc", false, false},
		{"x-minio-internal-compression", "klauspost/compress/s2", "X-OpenStor-Internal-compression", false, false},
		{"x-minio-internal-compression", "unknown/codec", "", false, true},
		{"x-minio-internal-actual-size", "123", "X-OpenStor-Internal-actual-size", false, false},
		{"x-minio-internal-actual-size", "not-a-number", "", false, true},
		{"x-minio-internal-server-side-encryption-iv", "AAAA", "X-OpenStor-Internal-Server-Side-Encryption-Iv", false, false},
		{"x-minio-internal-server-side-encryption-kms-sealed-key", "abc", "", false, true},
		{"x-openstor-internal-crc", "abc", "", false, true},
		{"ordinary-key", "abc", "", false, true},
		{"x-minio-internal-unknown", "abc", "", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.key+"/"+tc.val, func(t *testing.T) {
			got, drop, _, err := mapReservedKey(tc.key, []byte(tc.val))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want || drop != tc.drop {
				t.Fatalf("got (%q,%v), want (%q,%v)", got, drop, tc.want, tc.drop)
			}
		})
	}
}

func TestMetadataInjectionAndEncryptionValidation(t *testing.T) {
	for _, key := range []string{
		"x-minio-internal-secret", "X-OpenStor-Internal-secret",
		"x-amz-meta-x-minio-internal-secret", "X-Amz-Meta-X-OpenStor-Internal-secret",
	} {
		if _, err := mapObjectMetadata(nil, map[string]string{key: "v"}); err == nil {
			t.Fatalf("expected rejected MetaUser key %q", key)
		}
	}
	if _, err := mapObjectMetadata(nil, map[string]string{"Key": "a", "key": "b"}); err == nil {
		t.Fatal("expected case-colliding user metadata rejection")
	}
	iv := base64.StdEncoding.EncodeToString(make([]byte, 32))
	sealed := base64.StdEncoding.EncodeToString(make([]byte, 64))
	kms := base64.StdEncoding.EncodeToString([]byte("sealed-data-key"))
	validSSEC := map[string][]byte{
		"x-minio-internal-server-side-encryption-iv":             []byte(iv),
		"x-minio-internal-server-side-encryption-seal-algorithm": []byte("DAREv2-HMAC-SHA256"),
		"x-minio-internal-server-side-encryption-sealed-key":     []byte(sealed),
	}
	if _, err := mapObjectMetadata(validSSEC, nil); err != nil {
		t.Fatalf("valid SSE-C metadata rejected: %v", err)
	}
	validSSE := map[string][]byte{
		"x-minio-internal-server-side-encryption-iv":                []byte(iv),
		"x-minio-internal-server-side-encryption-seal-algorithm":    []byte("DAREv2-HMAC-SHA256"),
		"x-minio-internal-server-side-encryption-s3-sealed-key":     []byte(sealed),
		"x-minio-internal-server-side-encryption-s3-kms-key-id":     []byte("key-id"),
		"x-minio-internal-server-side-encryption-s3-kms-sealed-key": []byte(kms),
	}
	if _, err := mapObjectMetadata(validSSE, nil); err != nil {
		t.Fatalf("valid SSE-S3 metadata rejected: %v", err)
	}
	bad := map[string][]byte{}
	for k, v := range validSSEC {
		bad[k] = v
	}
	for k, v := range validSSE {
		bad[k] = v
	}
	if _, err := mapObjectMetadata(bad, nil); err == nil {
		t.Fatal("expected mixed SSE-C/SSE-S3 rejection")
	}
	invalidIV := map[string][]byte{}
	for k, v := range validSSEC {
		invalidIV[k] = v
	}
	invalidIV["x-minio-internal-server-side-encryption-iv"] = []byte("short")
	if _, err := mapObjectMetadata(invalidIV, nil); err == nil {
		t.Fatal("expected invalid IV rejection")
	}
}

func TestNotificationConversionAllowlist(t *testing.T) {
	valid := []byte(`<NotificationConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><QueueConfiguration><Id>1</Id><Queue>arn:minio:sqs:us-east-1:1:webhook</Queue><Event>s3:ObjectCreated:*</Event><Filter><S3Key><FilterRule><Name>prefix</Name><Value>images/</Value></FilterRule></S3Key></Filter></QueueConfiguration></NotificationConfiguration>`)
	out, ids, err := convertNotificationXML(valid)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "1" || !bytes.Contains(out, []byte("arn:openstor:sqs:us-east-1:1:webhook")) {
		t.Fatalf("converted notification = %s ids=%v", out, ids)
	}
	rejects := []string{
		`<NotificationConfiguration><QueueConfiguration><Id>1</Id><Queue>arn:minio:sqs:us-east-1:1:amqp</Queue><Event>s3:ObjectCreated:*</Event></QueueConfiguration></NotificationConfiguration>`,
		`<NotificationConfiguration><QueueConfiguration><Id>1</Id><Queue>arn:aws:sqs:us-east-1:1:webhook</Queue><Event>s3:ObjectCreated:*</Event></QueueConfiguration></NotificationConfiguration>`,
		`<NotificationConfiguration><TopicConfiguration><Id>1</Id><Topic>arn:minio:sqs:us-east-1:1:webhook</Topic><Event>s3:ObjectCreated:*</Event></TopicConfiguration></NotificationConfiguration>`,
		`<NotificationConfiguration><QueueConfiguration><Id>1</Id><Queue>arn:minio:sqs:us-east-1:1:webhook</Queue><Event>s3:ObjectCreated:*</Event><Unknown>true</Unknown></QueueConfiguration></NotificationConfiguration>`,
	}
	for _, xmlDoc := range rejects {
		if _, _, err := convertNotificationXML([]byte(xmlDoc)); err == nil {
			t.Fatalf("expected rejection for %s", xmlDoc)
		}
	}
	_ = strings.Contains
}

func TestLifecycleSanitizeAndTransitionReject(t *testing.T) {
	data := []byte(`<LifecycleConfiguration><Rule><ID>r</ID><Status>Enabled</Status><Filter><Prefix>logs/</Prefix></Filter><Expiration><Days>7</Days></Expiration></Rule><ExpiryUpdatedAt>2026-01-01T00:00:00Z</ExpiryUpdatedAt></LifecycleConfiguration>`)
	clean, err := sanitizeSourceLifecycleXML(data)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(clean, []byte("ExpiryUpdatedAt")) || !bytes.Contains(clean, []byte("<Rule>")) {
		t.Fatalf("unexpected sanitized lifecycle: %s", clean)
	}
	has, err := lifecycleXMLHasTransitions(clean)
	if err != nil || has {
		t.Fatalf("hasTransition=%v err=%v", has, err)
	}
	withTransition := []byte(`<LifecycleConfiguration><Rule><ID>r</ID><Status>Enabled</Status><Transition><Days>1</Days><StorageClass>TIER</StorageClass></Transition></Rule></LifecycleConfiguration>`)
	if has, err := lifecycleXMLHasTransitions(withTransition); err != nil || !has {
		t.Fatalf("transition detection: has=%v err=%v", has, err)
	}
}

func TestQuotaConversion(t *testing.T) {
	out, err := convertSourceQuotaJSON([]byte(`{"quota":0,"size":1024,"rate":0,"requests":0,"quotatype":"hard"}`))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["quota"].(float64) != 1024 || got["quotatype"] != "hard" {
		t.Fatalf("quota output = %s", out)
	}
	if out, err := convertSourceQuotaJSON([]byte(`{"quota":0,"size":0,"rate":0,"requests":0}`)); err != nil || len(out) != 0 {
		t.Fatalf("empty quota = %s err=%v", out, err)
	}
	for _, bad := range []string{
		`{"quota":10,"size":20,"quotatype":"hard"}`,
		`{"quota":10,"quotatype":"hard","rate":1}`,
		`{"quota":10,"quotatype":"fifo"}`,
		`{"quota":10,"quotatype":"hard","unknown":true}`,
	} {
		if _, err := convertSourceQuotaJSON([]byte(bad)); err == nil {
			t.Fatalf("expected quota rejection for %s", bad)
		}
	}
}

func TestServerConfigFiltering(t *testing.T) {
	defaultOnly := []byte(`{"region":{"_":[{"key":"name","value":""}]},"browser":{"_":[{"key":"csp_policy","value":"default-src 'self' 'unsafe-eval' 'unsafe-inline'; script-src 'self' https://unpkg.com;  connect-src 'self' https://unpkg.com;"}]}}`)
	out, err := convertSourceServerConfig(defaultOnly)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "{}" {
		t.Fatalf("default-only config = %s, want {}", out)
	}
	active := []byte(`{"region":{"_":[{"key":"name","value":"us-east-1"}]},"notify_webhook":{"1":[{"key":"enable","value":"on"},{"key":"endpoint","value":"http://127.0.0.1:18080/hook"},{"key":"auth_token","value":"token"}]}}`)
	out, err = convertSourceServerConfig(active)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("us-east-1")) || !bytes.Contains(out, []byte("notify_webhook")) {
		t.Fatalf("active config = %s", out)
	}
	if _, err := convertSourceServerConfig([]byte(`{"etcd":{"_":[{"key":"endpoints","value":"http://etcd:2379"}]}}`)); err == nil {
		t.Fatal("expected active etcd config rejection")
	}
	if _, err := convertSourceServerConfig([]byte(`{"api":{"_":[{"key":"requests_max","value":"7"}]}}`)); err != nil {
		t.Fatalf("supported active api key rejected: %v", err)
	}
	if _, err := convertSourceServerConfig([]byte(`{"api":{"_":[{"key":"unknown_key","value":"7"}]}}`)); err == nil {
		t.Fatal("expected unknown active api key rejection")
	}
}

func TestServiceAccountTokenResigning(t *testing.T) {
	sign := func(secret string, claims map[string]any) string {
		h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS512","typ":"JWT"}`))
		b, _ := json.Marshal(claims)
		body := base64.RawURLEncoding.EncodeToString(b)
		m := hmac.New(sha512.New, []byte(secret))
		m.Write([]byte(h + "." + body))
		return h + "." + body + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
	}
	policy := base64.StdEncoding.EncodeToString([]byte(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:GetObject"],"Resource":["arn:aws:s3:::e2e-policy/public/*"]}]}`))
	src := sign("svcsecret", map[string]any{
		"accessKey": "svc", "parent": "alice", "sa-policy": "embedded-policy", "sessionPolicy": policy,
	})
	token, err := resignServiceAccountToken("svc", "alice", "svcsecret", src, "target-root-secret")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("bad token %q", token)
	}
	m := hmac.New(sha512.New, []byte("target-root-secret"))
	m.Write([]byte(parts[0] + "." + parts[1]))
	if base64.RawURLEncoding.EncodeToString(m.Sum(nil)) != parts[2] {
		t.Fatal("token not signed with target root secret")
	}
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if !bytes.Contains(payload, []byte(`"parent":"alice"`)) || !bytes.Contains(payload, []byte(`"accessKey":"svc"`)) {
		t.Fatalf("claims lost: %s", payload)
	}
	if _, err := resignServiceAccountToken("svc", "alice", "wrong", src, "target-root-secret"); err == nil {
		t.Fatal("expected source signature mismatch")
	}
	userData := []byte(`{"version":1,"credentials":{"accessKey":"svc","secretKey":"svcsecret","status":"on","parentUser":"alice","sessionToken":"` + src + `"},"updatedAt":"2026-01-01T00:00:00Z"}`)
	if _, err := convertSourceUserIdentity(userData, true, ""); err == nil {
		t.Fatal("expected missing target root credentials rejection")
	}
	converted, err := convertSourceUserIdentity(userData, true, "target-root-secret")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(converted, []byte(`"parentUser":"alice"`)) || bytes.Contains(converted, []byte("updatedAt")) {
		t.Fatalf("converted identity = %s", converted)
	}
}

func TestPreflightReadOnlyEmptyDeployment(t *testing.T) {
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
		if err := os.MkdirAll(filepath.Join(root, ".minio.sys"), 0o755); err != nil {
			t.Fatal(err)
		}
		fmtJSON := map[string]any{
			"version": "1", "format": "xl",
			"id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
			"xl": map[string]any{
				"version": "3", "this": ids[i], "sets": [][]string{ids},
				"distributionAlgo": "SIPMOD+PARITY",
			},
		}
		data, _ := json.Marshal(fmtJSON)
		if err := os.WriteFile(filepath.Join(root, ".minio.sys", "format.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := Preflight(Options{Roots: roots})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Drives) != 4 || plan.Manifest.SystemDocuments == 0 {
		t.Fatalf("unexpected plan %+v", plan.Manifest)
	}
	for _, root := range roots {
		if _, err := os.Stat(root + "/.openstor.sys"); !os.IsNotExist(err) {
			t.Fatalf("preflight wrote target files in %s", root)
		}
	}
}
