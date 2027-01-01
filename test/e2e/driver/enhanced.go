package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	minioadmin "github.com/minio/madmin-go/v3"
	openstor "github.com/openstor/openstor-sdk/v8"
	omadmin "github.com/openstor/openstor-sdk/v8/pkg/admin"
	"github.com/openstor/openstor-sdk/v8/pkg/credentials"
	"github.com/openstor/openstor-sdk/v8/pkg/notification"
)

const (
	bucketLocked = "e2e-locked"
	iamUser      = "alice"
	iamUserPass  = "alice-secret-key-123"
	iamDisabled  = "bob-disabled"
	iamDisabledP = "bob-secret-key-123"
	iamSvcKey    = "e2eserviceaccount"
	iamSvcSecret = "e2eserviceaccountsecret"
	quotaBytes   = uint64(100 << 20)
)

const userPolicyJSON = `{
  "Version":"2012-10-17",
  "Statement":[
    {"Effect":"Allow","Action":["s3:GetObject"],"Resource":["arn:aws:s3:::e2e-policy/public/*"]},
    {"Effect":"Deny","Action":["s3:DeleteObject"],"Resource":["arn:aws:s3:::e2e-policy/*"]}
  ]
}`

const groupPolicyJSON = `{
  "Version":"2012-10-17",
  "Statement":[
    {"Effect":"Allow","Action":["s3:ListBucket"],"Resource":["arn:aws:s3:::e2e-policy"]}
  ]
}`

const servicePolicyJSON = `{
  "Version":"2012-10-17",
  "Statement":[
    {"Effect":"Allow","Action":["s3:GetObject"],"Resource":["arn:aws:s3:::e2e-policy/public/*"]}
  ]
}`

func tlsTransport() (http.RoundTripper, error) {
	caPath := os.Getenv("E2E_CACERT")
	if caPath == "" {
		return nil, nil
	}
	ca, err := os.ReadFile(caPath)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("failed to parse E2E_CACERT")
	}
	return &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}, nil
}

func clientOptions(secure bool, user, password string) (*openstor.Options, error) {
	opts := &openstor.Options{Creds: credentials.NewStaticV4(user, password, ""), Secure: secure}
	tr, err := tlsTransport()
	if err != nil {
		return nil, err
	}
	opts.Transport = tr
	return opts, nil
}

func adminHost(fallback string) string {
	host := os.Getenv("E2E_ADMIN_ENDPOINT")
	if host == "" {
		host = fallback
	}
	return strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(host, "http://"), "https://"), "/")
}

func newS3Client(host string, secure bool, user, password string) (*openstor.Client, error) {
	opts, err := clientOptions(secure, user, password)
	if err != nil {
		return nil, err
	}
	return openstor.New(host, opts)
}

func newMinioAdmin(host string, secure bool, user, password string) (*minioadmin.AdminClient, error) {
	adm, err := minioadmin.New(host, user, password, secure)
	if err != nil {
		return nil, err
	}
	tr, err := tlsTransport()
	if err != nil {
		return nil, err
	}
	if tr != nil {
		adm.SetCustomTransport(tr)
	}
	return adm, nil
}

func newOpenStorAdmin(host string, secure bool, user, password string) (*omadmin.AdminClient, error) {
	adm, err := omadmin.New(host, user, password, secure)
	if err != nil {
		return nil, err
	}
	tr, err := tlsTransport()
	if err != nil {
		return nil, err
	}
	if tr != nil {
		adm.SetCustomTransport(tr)
	}
	return adm, nil
}

func webhookEndpoint() string {
	if v := os.Getenv("E2E_WEBHOOK_URL"); v != "" {
		return v
	}
	return "http://127.0.0.1:18080/hook"
}

func webhookCountURL() string {
	u := webhookEndpoint()
	if strings.HasSuffix(u, "/hook") {
		return strings.TrimSuffix(u, "/hook") + "/count"
	}
	return "http://127.0.0.1:18080/count"
}

func runWebhookServer(addr string) error {
	var count atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/hook", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		count.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/count", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%d", count.Load())
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	err := srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func getWebhookCount() (int64, error) {
	tr := &http.Transport{}
	resp, err := (&http.Client{Timeout: 5 * time.Second, Transport: tr}).Get(webhookCountURL())
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("webhook count status %d", resp.StatusCode)
	}
	var n int64
	if _, err := fmt.Sscanf(strings.TrimSpace(string(body)), "%d", &n); err != nil {
		return 0, err
	}
	return n, nil
}

func configureCluster(ctx context.Context, host string, secure bool, user, password string) error {
	adm, err := newMinioAdmin(host, secure, user, password)
	if err != nil {
		return err
	}
	kv := fmt.Sprintf("region name=us-east-1\napi requests_max=1024\ncompression enable=on\nnotify_webhook:1 enable=on endpoint=%s auth_token=e2e-token\n", webhookEndpoint())
	restart, err := adm.SetConfigKV(ctx, kv)
	if err != nil {
		return fmt.Errorf("set config: %w", err)
	}
	if err := adm.ClearConfigHistoryKV(ctx, "all"); err != nil {
		return fmt.Errorf("clear config history: %w", err)
	}
	fmt.Printf("configured restart=%v\n", restart)
	return nil
}

func seedEnhanced(ctx context.Context, c *openstor.Client, host string, secure bool, rootUser, rootPassword string) error {
	adm, err := newMinioAdmin(host, secure, rootUser, rootPassword)
	if err != nil {
		return err
	}
	// Object-lock bucket with default retention and a protected object.
	if err := c.MakeBucket(ctx, bucketLocked, openstor.MakeBucketOptions{ObjectLocking: true}); err != nil {
		if openstor.ToErrorResponse(err).Code != "BucketAlreadyOwnedByYou" {
			return fmt.Errorf("make locked bucket: %w", err)
		}
	}
	lockMode := openstor.Governance
	validity := uint(1)
	unit := openstor.Days
	if err := c.SetBucketObjectLockConfig(ctx, bucketLocked, &lockMode, &validity, &unit); err != nil {
		return fmt.Errorf("set object lock config: %w", err)
	}
	retain := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := putBytes(ctx, c, bucketLocked, "locked-object", []byte("locked payload"), openstor.PutObjectOptions{
		ContentType: "text/plain", Mode: openstor.Governance, RetainUntilDate: retain, LegalHold: openstor.LegalHoldEnabled,
		UserMetadata: map[string]string{"e2e-key": "locked-meter"},
	}); err != nil {
		return fmt.Errorf("put locked object: %w", err)
	}
	// Public object for IAM allow/deny tests and notification trigger.
	if err := putBytes(ctx, c, bucketPolicy, "public/hello.txt", []byte("public hello"), openstor.PutObjectOptions{ContentType: "text/plain"}); err != nil {
		return fmt.Errorf("put public object: %w", err)
	}
	// Special/unicode key and range-read large multi-block object.
	if err := putBytes(ctx, c, bucketPlain, "special/unicode-世界-🚀.bin", []byte("unicode key payload"), openstor.PutObjectOptions{
		ContentType: "application/octet-stream", UserMetadata: map[string]string{"e2e-key": "unicode-value"},
		UserTags: map[string]string{"e2e-tag": "unicode-tag"},
	}); err != nil {
		return fmt.Errorf("put unicode object: %w", err)
	}
	if err := putBytes(ctx, c, bucketPlain, "large-multiblock", largeData(), openstor.PutObjectOptions{
		ContentType: "application/octet-stream", UserMetadata: map[string]string{"e2e-key": "large-value"},
	}); err != nil {
		return fmt.Errorf("put large object: %w", err)
	}
	// Versioned history with two delete markers (one latest, one historical).
	if err := putBytes(ctx, c, bucketVersioned, "hist-marker", []byte("hist-v1"), openstor.PutObjectOptions{}); err != nil {
		return err
	}
	if err := putBytes(ctx, c, bucketVersioned, "hist-marker", []byte("hist-v2"), openstor.PutObjectOptions{}); err != nil {
		return err
	}
	if err := c.RemoveObject(ctx, bucketVersioned, "hist-marker", openstor.RemoveObjectOptions{}); err != nil {
		return err
	}
	if err := putBytes(ctx, c, bucketVersioned, "hist-marker", []byte("hist-v3"), openstor.PutObjectOptions{}); err != nil {
		return err
	}
	if err := c.RemoveObject(ctx, bucketVersioned, "hist-marker", openstor.RemoveObjectOptions{}); err != nil {
		return err
	}

	// Webhook bucket notification using the configured target ID 1.
	ncfg := notification.Configuration{}
	q := notification.NewConfig(notification.NewArn("minio", "sqs", "us-east-1", "1", "webhook"))
	q.ID = "e2e-events"
	q.AddEvents(notification.ObjectCreatedAll)
	q.AddFilterPrefix("events/")
	ncfg.AddQueue(q)
	if err := c.SetBucketNotification(ctx, bucketPolicy, ncfg); err != nil {
		return fmt.Errorf("set bucket notification: %w", err)
	}
	// Hard quota exercised by migration normalization and target Admin readback.
	if err := adm.SetBucketQuota(ctx, bucketPolicy, &minioadmin.BucketQuota{Quota: quotaBytes, Size: quotaBytes, Type: minioadmin.HardQuota}); err != nil {
		return fmt.Errorf("set bucket quota: %w", err)
	}
	// Native IAM user, group, policy mappings, disabled user, service account.
	if err := adm.AddUser(ctx, iamUser, iamUserPass); err != nil {
		return fmt.Errorf("add iam user: %w", err)
	}
	if err := adm.AddUser(ctx, iamDisabled, iamDisabledP); err != nil {
		return fmt.Errorf("add disabled user: %w", err)
	}
	if err := adm.SetUserStatus(ctx, iamDisabled, minioadmin.AccountDisabled); err != nil {
		return fmt.Errorf("disable user: %w", err)
	}
	if err := adm.AddCannedPolicy(ctx, "e2e-user-policy", []byte(userPolicyJSON)); err != nil {
		return fmt.Errorf("add user policy: %w", err)
	}
	if err := adm.AddCannedPolicy(ctx, "e2e-group-policy", []byte(groupPolicyJSON)); err != nil {
		return fmt.Errorf("add group policy: %w", err)
	}
	if err := adm.SetPolicy(ctx, "e2e-user-policy", iamUser, false); err != nil {
		return fmt.Errorf("set user policy: %w", err)
	}
	if err := adm.UpdateGroupMembers(ctx, minioadmin.GroupAddRemove{Group: "e2e-group", Members: []string{iamUser}}); err != nil {
		return fmt.Errorf("update group: %w", err)
	}
	if err := adm.SetPolicy(ctx, "e2e-group-policy", "e2e-group", true); err != nil {
		return fmt.Errorf("set group policy: %w", err)
	}
	if _, err := adm.AddServiceAccount(ctx, minioadmin.AddServiceAccountReq{
		Policy:     json.RawMessage(servicePolicyJSON),
		TargetUser: iamUser,
		AccessKey:  iamSvcKey,
		SecretKey:  iamSvcSecret,
	}); err != nil {
		return fmt.Errorf("add service account: %w", err)
	}
	return nil
}

func largeData() []byte {
	return patternData(11<<20+123, 37)
}

func seedWithExtras(ctx context.Context, c *openstor.Client, core *openstor.Core, host string, secure bool, rootUser, rootPassword string) error {
	if err := seed(ctx, c, core); err != nil {
		return err
	}
	return seedEnhanced(ctx, c, host, secure, rootUser, rootPassword)
}

func verifyEnhanced(ctx context.Context, c *openstor.Client, host string, secure bool, rootUser, rootPassword string) error {
	// Special key and large multi-block object with range reads.
	if err := expectBytes(ctx, c, bucketPlain, "special/unicode-世界-🚀.bin", []byte("unicode key payload"), openstor.GetObjectOptions{}); err != nil {
		return err
	}
	oi, err := c.StatObject(ctx, bucketPlain, "special/unicode-世界-🚀.bin", openstor.StatObjectOptions{})
	if err != nil {
		return fmt.Errorf("stat unicode object: %w", err)
	}
	if oi.ContentType != "application/octet-stream" {
		return fmt.Errorf("unicode content-type = %q", oi.ContentType)
	}
	metaOK := false
	for k, v := range oi.UserMetadata {
		if strings.EqualFold(k, "e2e-key") && v == "unicode-value" {
			metaOK = true
		}
	}
	if !metaOK {
		return fmt.Errorf("unicode metadata missing: %v", oi.UserMetadata)
	}
	large := largeData()
	if err := expectBytes(ctx, c, bucketPlain, "large-multiblock", large, openstor.GetObjectOptions{}); err != nil {
		return err
	}
	rangeOpts := openstor.GetObjectOptions{}
	if err := rangeOpts.SetRange(10<<20+17, 10<<20+999); err != nil {
		return err
	}
	if err := expectBytes(ctx, c, bucketPlain, "large-multiblock", large[10<<20+17:10<<20+1000], rangeOpts); err != nil {
		return fmt.Errorf("large range read: %w", err)
	}
	mpOpts := openstor.GetObjectOptions{}
	if err := mpOpts.SetRange(1<<20, 3<<20); err != nil {
		return err
	}
	part1 := patternData(5<<20, 11)
	part2 := patternData(1<<20+99, 23)
	mpData := append(append([]byte(nil), part1...), part2...)
	if err := expectBytes(ctx, c, bucketPlain, multipartKey, mpData[1<<20:3<<20+1], mpOpts); err != nil {
		return fmt.Errorf("multipart range read: %w", err)
	}
	// Historical and latest delete markers.
	histVersions := []openstor.ObjectInfo{}
	for v := range c.ListObjects(ctx, bucketVersioned, openstor.ListObjectsOptions{WithVersions: true, Recursive: true}) {
		if v.Err != nil {
			return v.Err
		}
		if v.Key == "hist-marker" {
			histVersions = append(histVersions, v)
		}
	}
	if len(histVersions) != 5 {
		return fmt.Errorf("hist-marker versions = %d, want 5", len(histVersions))
	}
	markers := 0
	for _, v := range histVersions {
		if v.IsDeleteMarker {
			markers++
		}
	}
	if markers != 2 || !histVersions[0].IsDeleteMarker || !histVersions[0].IsLatest {
		return fmt.Errorf("hist-marker delete markers invalid: %+v", histVersions)
	}
	histContents := []string{}
	for _, v := range histVersions {
		if v.IsDeleteMarker {
			continue
		}
		data, err := readObject(ctx, c, bucketVersioned, "hist-marker", openstor.GetObjectOptions{VersionID: v.VersionID})
		if err != nil {
			return fmt.Errorf("get hist-marker version %s: %w", v.VersionID, err)
		}
		histContents = append(histContents, string(data))
	}
	sortStrings(histContents)
	if strings.Join(histContents, "|") != "hist-v1|hist-v2|hist-v3" {
		return fmt.Errorf("hist-marker contents = %v", histContents)
	}
	// Object lock config, retention, legal hold.
	lockMode, validity, unit, err := c.GetBucketObjectLockConfig(ctx, bucketLocked)
	if err != nil {
		return fmt.Errorf("get object lock config: %w", err)
	}
	if lockMode == nil || *lockMode != openstor.Governance || validity == nil || *validity != 1 || unit == nil || *unit != openstor.Days {
		return fmt.Errorf("object lock config changed: mode=%v validity=%v unit=%v", lockMode, validity, unit)
	}
	retMode, retain, err := c.GetObjectRetention(ctx, bucketLocked, "locked-object", "")
	if err != nil {
		return fmt.Errorf("get object retention: %w", err)
	}
	wantRetain := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if retMode == nil || *retMode != openstor.Governance || retain == nil || !retain.UTC().Equal(wantRetain) {
		return fmt.Errorf("object retention changed: mode=%v retain=%v", retMode, retain)
	}
	hold, err := c.GetObjectLegalHold(ctx, bucketLocked, "locked-object", openstor.GetObjectLegalHoldOptions{})
	if err != nil || hold == nil || *hold != openstor.LegalHoldEnabled {
		return fmt.Errorf("object legal hold changed: hold=%v err=%v", hold, err)
	}
	// Bucket notification config and target partition.
	notif, err := c.GetBucketNotification(ctx, bucketPolicy)
	if err != nil {
		return fmt.Errorf("get bucket notification: %w", err)
	}
	partition := os.Getenv("E2E_PARTITION")
	if partition == "" {
		partition = "openstor"
	}
	wantPrefix := "arn:" + partition + ":sqs:"
	foundNotify := false
	for _, q := range notif.QueueConfigs {
		if strings.HasPrefix(q.Queue, wantPrefix) && strings.HasSuffix(q.Queue, ":1:webhook") {
			foundNotify = true
		}
	}
	if !foundNotify {
		return fmt.Errorf("notification queue missing target ARN %s...: %+v", wantPrefix, notif.QueueConfigs)
	}
	// Trigger webhook and verify delivery count advanced.
	before, err := getWebhookCount()
	if err != nil {
		return fmt.Errorf("get webhook count before: %w", err)
	}
	triggerKey := fmt.Sprintf("events/trigger-%d.txt", time.Now().UnixNano())
	if err := putBytes(ctx, c, bucketPolicy, triggerKey, []byte("notification trigger"), openstor.PutObjectOptions{ContentType: "text/plain"}); err != nil {
		return fmt.Errorf("put notification trigger: %w", err)
	}
	delivered := false
	for i := 0; i < 50; i++ {
		after, err := getWebhookCount()
		if err == nil && after > before {
			delivered = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !delivered {
		return errors.New("webhook notification was not delivered")
	}
	if err := c.RemoveObject(ctx, bucketPolicy, triggerKey, openstor.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("remove notification trigger: %w", err)
	}
	// IAM authorization matrix and service account.
	alice, err := newS3Client(host, secure, iamUser, iamUserPass)
	if err != nil {
		return err
	}
	if err := expectBytes(ctx, alice, bucketPolicy, "public/hello.txt", []byte("public hello"), openstor.GetObjectOptions{}); err != nil {
		return fmt.Errorf("iam user allow get: %w", err)
	}
	if err := putBytes(ctx, alice, bucketPolicy, "public/denied.txt", []byte("x"), openstor.PutObjectOptions{}); err == nil {
		return errors.New("iam user put unexpectedly allowed")
	}
	if err := alice.RemoveObject(ctx, bucketPolicy, "public/hello.txt", openstor.RemoveObjectOptions{}); err == nil {
		return errors.New("iam user delete unexpectedly allowed")
	}
	listed := false
	for v := range alice.ListObjects(ctx, bucketPolicy, openstor.ListObjectsOptions{Recursive: true}) {
		if v.Err != nil {
			return fmt.Errorf("iam user list: %w", v.Err)
		}
		if v.Key == "public/hello.txt" {
			listed = true
		}
	}
	if !listed {
		return errors.New("iam group list policy did not list public/hello.txt")
	}
	svc, err := newS3Client(host, secure, iamSvcKey, iamSvcSecret)
	if err != nil {
		return err
	}
	if err := expectBytes(ctx, svc, bucketPolicy, "public/hello.txt", []byte("public hello"), openstor.GetObjectOptions{}); err != nil {
		return fmt.Errorf("service account get: %w", err)
	}
	if err := putBytes(ctx, svc, bucketPolicy, "public/denied-svc.txt", []byte("x"), openstor.PutObjectOptions{}); err == nil {
		return errors.New("service account put unexpectedly allowed")
	}
	disabled, err := newS3Client(host, secure, iamDisabled, iamDisabledP)
	if err != nil {
		return err
	}
	if _, err := disabled.ListBuckets(ctx); err == nil {
		return errors.New("disabled IAM user unexpectedly authenticated")
	}
	// Server config and quota readback via Admin API.
	kind := os.Getenv("E2E_ADMIN_KIND")
	if kind == "" {
		kind = "openstor"
	}
	switch kind {
	case "minio":
		adm, err := newMinioAdmin(host, secure, rootUser, rootPassword)
		if err != nil {
			return err
		}
		regionKV, err := adm.GetConfigKV(ctx, "region")
		if err != nil || !strings.Contains(string(regionKV), "us-east-1") {
			return fmt.Errorf("minio region config: %q err=%v", regionKV, err)
		}
		notifyKV, err := adm.GetConfigKV(ctx, "notify_webhook")
		if err != nil || !strings.Contains(string(notifyKV), "notification") && !strings.Contains(string(notifyKV), "endpoint") {
			return fmt.Errorf("minio notify config: %q err=%v", notifyKV, err)
		}
		quota, err := adm.GetBucketQuota(ctx, bucketPolicy)
		if err != nil || quota.Quota == 0 && quota.Size == 0 {
			return fmt.Errorf("minio quota: %+v err=%v", quota, err)
		}
	case "openstor":
		adm, err := newOpenStorAdmin(adminHost(host), secure, rootUser, rootPassword)
		if err != nil {
			return err
		}
		regionKV, err := adm.GetConfigKV(ctx, "region")
		if err != nil || !strings.Contains(string(regionKV), "us-east-1") {
			return fmt.Errorf("openstor region config: %q err=%v", regionKV, err)
		}
		notifyKV, err := adm.GetConfigKV(ctx, "notify_webhook")
		if err != nil || !strings.Contains(string(notifyKV), webhookEndpoint()) {
			return fmt.Errorf("openstor notify config missing endpoint: %q err=%v", notifyKV, err)
		}
		quota, err := adm.GetBucketQuota(ctx, bucketPolicy)
		if err != nil || quota.Quota != quotaBytes || quota.Type != omadmin.HardQuota {
			return fmt.Errorf("openstor quota: %+v err=%v", quota, err)
		}
		info, err := adm.ServerInfo(ctx)
		if err != nil {
			return fmt.Errorf("server info: %w", err)
		}
		online := uniqueOpenStorOnlineDisks(info.Servers)
		if online != 4 {
			return fmt.Errorf("unique online disks = %d, want 4", online)
		}
		if os.Getenv("E2E_HEALTH_CHECK") == "1" {
			base := "http://" + adminHost(host)
			if secure {
				base = "https://" + adminHost(host)
			}
			tr, err := tlsTransport()
			if err != nil {
				return err
			}
			hc := &http.Client{Timeout: 5 * time.Second}
			if tr != nil {
				hc.Transport = tr
			}
			resp, err := hc.Get(base + "/openstor/health/ready")
			if err != nil || resp.StatusCode != http.StatusOK {
				return fmt.Errorf("health ready: status=%v err=%v", resp, err)
			}
			resp.Body.Close()
			resp, err = hc.Get(base + "/openstor/health/cluster")
			if err != nil || resp.StatusCode != http.StatusOK {
				return fmt.Errorf("health cluster: status=%v err=%v", resp, err)
			}
			resp.Body.Close()
		}
	default:
		return fmt.Errorf("unknown E2E_ADMIN_KIND %q", kind)
	}
	return nil
}

func sortStrings(v []string) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}

func mutateEnhanced(ctx context.Context, c *openstor.Client) error {
	// Put and delete a version in the versioned bucket, then verify history.
	if err := putBytes(ctx, c, bucketVersioned, "mutated", []byte("mutated-v1"), openstor.PutObjectOptions{}); err != nil {
		return err
	}
	if err := expectBytes(ctx, c, bucketVersioned, "mutated", []byte("mutated-v1"), openstor.GetObjectOptions{}); err != nil {
		return err
	}
	if err := c.RemoveObject(ctx, bucketVersioned, "mutated", openstor.RemoveObjectOptions{}); err != nil {
		return err
	}
	versions := 0
	markers := 0
	for v := range c.ListObjects(ctx, bucketVersioned, openstor.ListObjectsOptions{WithVersions: true, Recursive: true}) {
		if v.Err != nil {
			return v.Err
		}
		if v.Key == "mutated" {
			versions++
			if v.IsDeleteMarker {
				markers++
			}
		}
	}
	if versions != 2 || markers != 1 {
		return fmt.Errorf("mutated version history = %d versions/%d markers", versions, markers)
	}
	return nil
}

// unused imports guard
var _ = bytes.Equal
var _ = context.Background

func waitClusterDisks(ctx context.Context, host string, secure bool, rootUser, rootPassword string) error {
	kind := os.Getenv("E2E_ADMIN_KIND")
	if kind == "" {
		return nil
	}
	switch kind {
	case "minio":
		adm, err := newMinioAdmin(host, secure, rootUser, rootPassword)
		if err != nil {
			return err
		}
		info, err := adm.ServerInfo(ctx)
		if err != nil {
			return err
		}
		online := uniqueMinioOnlineDisks(info.Servers)
		if online < 4 {
			return fmt.Errorf("minio online disks = %d, want 4", online)
		}
		return nil
	case "openstor":
		adm, err := newOpenStorAdmin(adminHost(host), secure, rootUser, rootPassword)
		if err != nil {
			return err
		}
		info, err := adm.ServerInfo(ctx)
		if err != nil {
			return err
		}
		online := uniqueOpenStorOnlineDisks(info.Servers)
		if online < 4 {
			return fmt.Errorf("openstor online disks = %d, want 4", online)
		}
		return nil
	default:
		return nil
	}
}

func printClusterInfo(ctx context.Context, host string, secure bool, rootUser, rootPassword string) error {
	kind := os.Getenv("E2E_ADMIN_KIND")
	if kind == "" {
		kind = "minio"
	}
	switch kind {
	case "minio":
		adm, err := newMinioAdmin(host, secure, rootUser, rootPassword)
		if err != nil {
			return err
		}
		info, err := adm.ServerInfo(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("servers=%d\n", len(info.Servers))
		for i, srv := range info.Servers {
			fmt.Printf("server %d endpoint=%s state=%s disks=%d\n", i, srv.Endpoint, srv.State, len(srv.Disks))
			for j, d := range srv.Disks {
				fmt.Printf("  disk %d path=%s state=%s uuid=%s\n", j, d.DrivePath, d.State, d.UUID)
			}
		}
	case "openstor":
		adm, err := newOpenStorAdmin(adminHost(host), secure, rootUser, rootPassword)
		if err != nil {
			return err
		}
		info, err := adm.ServerInfo(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("servers=%d\n", len(info.Servers))
		for i, srv := range info.Servers {
			fmt.Printf("server %d endpoint=%s state=%s disks=%d\n", i, srv.Endpoint, srv.State, len(srv.Disks))
			for j, d := range srv.Disks {
				fmt.Printf("  disk %d path=%s state=%s uuid=%s\n", j, d.DrivePath, d.State, d.UUID)
			}
		}
	}
	return nil
}

func uniqueMinioOnlineDisks(servers []minioadmin.ServerProperties) int {
	seen := map[string]struct{}{}
	for _, srv := range servers {
		for _, disk := range srv.Disks {
			if !strings.EqualFold(disk.State, "ok") && !strings.EqualFold(disk.State, "online") {
				continue
			}
			key := disk.UUID
			if key == "" {
				key = disk.Endpoint + "|" + disk.DrivePath
			}
			seen[key] = struct{}{}
		}
	}
	return len(seen)
}

func uniqueOpenStorOnlineDisks(servers []omadmin.ServerProperties) int {
	seen := map[string]struct{}{}
	for _, srv := range servers {
		for _, disk := range srv.Disks {
			if !strings.EqualFold(disk.State, "ok") && !strings.EqualFold(disk.State, "online") {
				continue
			}
			key := disk.UUID
			if key == "" {
				key = disk.Endpoint + "|" + disk.DrivePath
			}
			seen[key] = struct{}{}
		}
	}
	return len(seen)
}
