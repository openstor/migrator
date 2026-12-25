package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	openstor "github.com/openstor/openstor-sdk/v8"
	"github.com/openstor/openstor-sdk/v8/pkg/credentials"
	"github.com/openstor/openstor-sdk/v8/pkg/encrypt"
	"github.com/openstor/openstor-sdk/v8/pkg/lifecycle"
	"github.com/openstor/openstor-sdk/v8/pkg/sse"
	"github.com/openstor/openstor-sdk/v8/pkg/tags"
)

const (
	bucketPlain     = "e2e-plain"
	bucketVersioned = "e2e-versioned"
	bucketSuspended = "e2e-suspended"
	bucketPolicy    = "e2e-policy"
	multipartKey    = "multipart-object"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: driver <wait|seed|verify|mutate|configure|info|webserver> <arg>")
		os.Exit(2)
	}
	cmd, endpoint := os.Args[1], os.Args[2]
	if cmd == "webserver" {
		fatal(runWebhookServer(endpoint))
	}
	rootUser := os.Getenv("E2E_ROOT_USER")
	rootPassword := os.Getenv("E2E_ROOT_PASSWORD")
	if rootUser == "" || rootPassword == "" {
		fmt.Fprintln(os.Stderr, "E2E_ROOT_USER and E2E_ROOT_PASSWORD are required")
		os.Exit(2)
	}
	secure := strings.HasPrefix(endpoint, "https://")
	hostEndpoint := strings.TrimPrefix(strings.TrimPrefix(endpoint, "http://"), "https://")
	opts := &openstor.Options{
		Creds:  credentials.NewStaticV4(rootUser, rootPassword, ""),
		Secure: secure,
	}
	if caPath := os.Getenv("E2E_CACERT"); caPath != "" {
		ca, err := os.ReadFile(caPath)
		if err != nil {
			fatal(err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(ca) {
			fatal(errors.New("failed to parse E2E_CACERT"))
		}
		opts.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	}
	client, err := openstor.New(hostEndpoint, opts)
	if err != nil {
		fatal(err)
	}
	core, err := openstor.NewCore(hostEndpoint, opts)
	if err != nil {
		fatal(err)
	}
	ctx := context.Background()
	switch cmd {
	case "webserver":
		if len(os.Args) != 2 {
			fatal(errors.New("usage: driver webserver"))
		}
		fatal(runWebhookServer(os.Args[1]))
	case "configure":
		if err := configureCluster(ctx, hostEndpoint, secure, rootUser, rootPassword); err != nil {
			fatal(err)
		}
		fmt.Println("configured")
	case "info":
		if err := printClusterInfo(ctx, hostEndpoint, secure, rootUser, rootPassword); err != nil {
			fatal(err)
		}
	case "wait":
		for i := 0; i < 120; i++ {
			if _, err := client.ListBuckets(ctx); err == nil {
				if err := waitClusterDisks(ctx, hostEndpoint, secure, rootUser, rootPassword); err == nil {
					fmt.Println("ready")
					return
				}
			}
			time.Sleep(time.Second)
		}
		fatal(errors.New("endpoint did not become ready with four online disks"))
	case "seed":
		if err := seedWithExtras(ctx, client, core, hostEndpoint, secure, rootUser, rootPassword); err != nil {
			fatal(err)
		}
		fmt.Println("seeded")
	case "verify":
		if err := verify(ctx, client); err != nil {
			fatal(err)
		}
		if err := verifyEnhanced(ctx, client, hostEndpoint, secure, rootUser, rootPassword); err != nil {
			fatal(err)
		}
		fmt.Println("verified")
	case "mutate":
		if err := mutate(ctx, client); err != nil {
			fatal(err)
		}
		if err := mutateEnhanced(ctx, client); err != nil {
			fatal(err)
		}
		fmt.Println("mutated")
	default:
		fatal(fmt.Errorf("unknown command %q", cmd))
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "driver:", err)
	os.Exit(1)
}

func newClient(endpoint, user, password string) (*openstor.Client, error) {
	return openstor.New(strings.TrimPrefix(strings.TrimPrefix(endpoint, "http://"), "https://"), &openstor.Options{
		Creds: credentials.NewStaticV4(user, password, ""), Secure: false,
	})
}

func ensureBucket(ctx context.Context, c *openstor.Client, name string) error {
	err := c.MakeBucket(ctx, name, openstor.MakeBucketOptions{})
	if err == nil {
		return nil
	}
	if openstor.ToErrorResponse(err).Code == "BucketAlreadyOwnedByYou" {
		return nil
	}
	return err
}

func putBytes(ctx context.Context, c *openstor.Client, bucket, key string, data []byte, opts openstor.PutObjectOptions) error {
	_, err := c.PutObject(ctx, bucket, key, bytes.NewReader(data), int64(len(data)), opts)
	return err
}

func ssecKey() []byte {
	sum := sha256.Sum256([]byte("openstor-migrator-e2e-ssec-key"))
	return sum[:]
}

func patternData(size int, seed byte) []byte {
	out := make([]byte, size)
	for i := range out {
		out[i] = byte((int(seed) + i*31) % 251)
	}
	return out
}

func textData() []byte {
	var b strings.Builder
	for i := 0; i < 16000; i++ {
		fmt.Fprintf(&b, "compressible e2e line %06d\n", i)
	}
	return []byte(b.String())
}

func seed(ctx context.Context, c *openstor.Client, core *openstor.Core) error {
	if err := ensureBucket(ctx, c, bucketPlain); err != nil {
		return err
	}
	if err := ensureBucket(ctx, c, bucketVersioned); err != nil {
		return err
	}
	if err := ensureBucket(ctx, c, bucketSuspended); err != nil {
		return err
	}
	if err := ensureBucket(ctx, c, bucketPolicy); err != nil {
		return err
	}

	plainFixtures := []struct {
		key         string
		data        []byte
		contentType string
	}{
		{"zero", []byte{}, "text/plain"},
		{"inline-small", []byte("hello inline e2e"), "text/plain"},
		{"inline-boundary", patternData(60000, 7), "application/octet-stream"},
		{"external-large", patternData(1<<20+137, 3), "application/octet-stream"},
		{"compressed-text", textData(), "text/plain"},
	}
	for _, f := range plainFixtures {
		if err := putBytes(ctx, c, bucketPlain, f.key, f.data, openstor.PutObjectOptions{
			ContentType:  f.contentType,
			UserMetadata: map[string]string{"e2e-key": "e2e-value"},
			UserTags:     map[string]string{"e2e-tag": "tag-value"},
		}); err != nil {
			return fmt.Errorf("put %s: %w", f.key, err)
		}
	}
	// SSE-C object.
	encSSEC, err := encrypt.NewSSEC(ssecKey())
	if err != nil {
		return err
	}
	ssecPayload := []byte("ssec encrypted payload for migration")
	if err := putBytes(ctx, c, bucketPlain, "ssec-object", ssecPayload, openstor.PutObjectOptions{
		ContentType: "text/plain", ServerSideEncryption: encSSEC,
	}); err != nil {
		return fmt.Errorf("put ssec-object: %w", err)
	}
	// Local SSE-S3 object.
	ssePayload := []byte("sse-s3 encrypted payload for migration")
	if err := putBytes(ctx, c, bucketPlain, "sse-s3-object", ssePayload, openstor.PutObjectOptions{
		ContentType: "text/plain", ServerSideEncryption: encrypt.NewSSE(),
	}); err != nil {
		return fmt.Errorf("put sse-s3-object: %w", err)
	}
	// Completed multipart object: part 1 >= 5MiB, part 2 smaller.
	part1 := patternData(5<<20, 11)
	part2 := patternData(1<<20+99, 23)
	mpOpts := openstor.PutObjectOptions{ContentType: "application/octet-stream"}
	uploadID, err := core.NewMultipartUpload(ctx, bucketPlain, multipartKey, mpOpts)
	if err != nil {
		return fmt.Errorf("new multipart upload: %w", err)
	}
	p1, err := core.PutObjectPart(ctx, bucketPlain, multipartKey, uploadID, 1, bytes.NewReader(part1), int64(len(part1)), openstor.PutObjectPartOptions{})
	if err != nil {
		return fmt.Errorf("upload part 1: %w", err)
	}
	p2, err := core.PutObjectPart(ctx, bucketPlain, multipartKey, uploadID, 2, bytes.NewReader(part2), int64(len(part2)), openstor.PutObjectPartOptions{})
	if err != nil {
		return fmt.Errorf("upload part 2: %w", err)
	}
	if _, err := core.CompleteMultipartUpload(ctx, bucketPlain, multipartKey, uploadID, []openstor.CompletePart{
		{PartNumber: 1, ETag: p1.ETag}, {PartNumber: 2, ETag: p2.ETag},
	}, mpOpts); err != nil {
		return fmt.Errorf("complete multipart upload: %w", err)
	}

	// Versioned bucket with null version, multiple versions, and delete marker.
	if err := putBytes(ctx, c, bucketVersioned, "null-object", []byte("base-null"), openstor.PutObjectOptions{}); err != nil {
		return err
	}
	if err := c.EnableVersioning(ctx, bucketVersioned); err != nil {
		return err
	}
	if err := putBytes(ctx, c, bucketVersioned, "null-object", []byte("versioned-1"), openstor.PutObjectOptions{}); err != nil {
		return err
	}
	if err := putBytes(ctx, c, bucketVersioned, "null-object", []byte("versioned-2"), openstor.PutObjectOptions{}); err != nil {
		return err
	}
	if err := c.RemoveObject(ctx, bucketVersioned, "null-object", openstor.RemoveObjectOptions{}); err != nil {
		return err
	}
	// Suspended versioning bucket.
	if err := c.EnableVersioning(ctx, bucketSuspended); err != nil {
		return err
	}
	if err := putBytes(ctx, c, bucketSuspended, "susp-key", []byte("susp-v1"), openstor.PutObjectOptions{}); err != nil {
		return err
	}
	if err := c.SuspendVersioning(ctx, bucketSuspended); err != nil {
		return err
	}
	if err := putBytes(ctx, c, bucketSuspended, "susp-key", []byte("susp-null-latest"), openstor.PutObjectOptions{}); err != nil {
		return err
	}

	// Bucket configuration bucket.
	policy := fmt.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:GetObject"],"Resource":["arn:aws:s3:::%s/public/*"]}]}`, bucketPolicy)
	if err := c.SetBucketPolicy(ctx, bucketPolicy, policy); err != nil {
		return fmt.Errorf("set bucket policy: %w", err)
	}
	btags, err := tags.MapToBucketTags(map[string]string{"team": "storage", "e2e": "bucket-tag"})
	if err != nil {
		return err
	}
	if err := c.SetBucketTagging(ctx, bucketPolicy, btags); err != nil {
		return fmt.Errorf("set bucket tagging: %w", err)
	}
	lc := lifecycle.NewConfiguration()
	lc.Rules = []lifecycle.Rule{{
		ID:         "expire-logs",
		Status:     "Enabled",
		Prefix:     "logs/",
		Expiration: lifecycle.Expiration{Days: 30},
	}}
	if err := c.SetBucketLifecycle(ctx, bucketPolicy, lc); err != nil {
		return fmt.Errorf("set bucket lifecycle: %w", err)
	}
	if err := c.SetBucketEncryption(ctx, bucketPolicy, sse.NewConfigurationSSES3()); err != nil {
		return fmt.Errorf("set bucket encryption: %w", err)
	}
	return nil
}

func readObject(ctx context.Context, c *openstor.Client, bucket, key string, opts openstor.GetObjectOptions) ([]byte, error) {
	obj, err := c.GetObject(ctx, bucket, key, opts)
	if err != nil {
		return nil, err
	}
	data, rerr := io.ReadAll(obj)
	obj.Close()
	if rerr != nil {
		return nil, rerr
	}
	return data, nil
}

func expectBytes(ctx context.Context, c *openstor.Client, bucket, key string, want []byte, opts openstor.GetObjectOptions) error {
	got, err := readObject(ctx, c, bucket, key, opts)
	if err != nil {
		return fmt.Errorf("get %s/%s: %w", bucket, key, err)
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("content mismatch for %s/%s: got %d bytes want %d", bucket, key, len(got), len(want))
	}
	return nil
}

func verify(ctx context.Context, c *openstor.Client) error {
	buckets, err := c.ListBuckets(ctx)
	if err != nil {
		return fmt.Errorf("list buckets: %w", err)
	}
	found := map[string]bool{}
	for _, b := range buckets {
		found[b.Name] = true
	}
	for _, b := range []string{bucketPlain, bucketVersioned, bucketSuspended, bucketPolicy} {
		if !found[b] {
			return fmt.Errorf("missing bucket %s", b)
		}
	}

	if err := expectBytes(ctx, c, bucketPlain, "zero", []byte{}, openstor.GetObjectOptions{}); err != nil {
		return err
	}
	if err := expectBytes(ctx, c, bucketPlain, "inline-small", []byte("hello inline e2e"), openstor.GetObjectOptions{}); err != nil {
		return err
	}
	if err := expectBytes(ctx, c, bucketPlain, "inline-boundary", patternData(60000, 7), openstor.GetObjectOptions{}); err != nil {
		return err
	}
	if err := expectBytes(ctx, c, bucketPlain, "external-large", patternData(1<<20+137, 3), openstor.GetObjectOptions{}); err != nil {
		return err
	}
	if err := expectBytes(ctx, c, bucketPlain, "compressed-text", textData(), openstor.GetObjectOptions{}); err != nil {
		return err
	}
	part1 := patternData(5<<20, 11)
	part2 := patternData(1<<20+99, 23)
	if err := expectBytes(ctx, c, bucketPlain, multipartKey, append(append([]byte(nil), part1...), part2...), openstor.GetObjectOptions{}); err != nil {
		return err
	}
	encSSEC, err := encrypt.NewSSEC(ssecKey())
	if err != nil {
		return err
	}
	if err := expectBytes(ctx, c, bucketPlain, "ssec-object", []byte("ssec encrypted payload for migration"), openstor.GetObjectOptions{ServerSideEncryption: encSSEC}); err != nil {
		return err
	}
	if err := expectBytes(ctx, c, bucketPlain, "sse-s3-object", []byte("sse-s3 encrypted payload for migration"), openstor.GetObjectOptions{}); err != nil {
		return err
	}
	// Metadata/tags.
	oi, err := c.StatObject(ctx, bucketPlain, "inline-small", openstor.StatObjectOptions{})
	if err != nil {
		return fmt.Errorf("stat inline-small: %w", err)
	}
	if oi.ContentType != "text/plain" {
		return fmt.Errorf("content-type = %q, want text/plain", oi.ContentType)
	}
	metaFound := false
	for k, v := range oi.UserMetadata {
		if strings.EqualFold(k, "e2e-key") && v == "e2e-value" {
			metaFound = true
		}
	}
	if !metaFound {
		return fmt.Errorf("user metadata e2e-key missing or changed: %v", oi.UserMetadata)
	}
	otags, err := c.GetObjectTagging(ctx, bucketPlain, "inline-small", openstor.GetObjectTaggingOptions{})
	if err != nil {
		return fmt.Errorf("get object tagging: %w", err)
	}
	if otags.ToMap()["e2e-tag"] != "tag-value" {
		return fmt.Errorf("object tags = %v", otags.ToMap())
	}

	// Version history and delete marker.
	versions := []openstor.ObjectInfo{}
	for v := range c.ListObjects(ctx, bucketVersioned, openstor.ListObjectsOptions{WithVersions: true, Recursive: true}) {
		if v.Err != nil {
			return v.Err
		}
		if v.Key == "null-object" {
			versions = append(versions, v)
		}
	}
	if len(versions) != 4 {
		return fmt.Errorf("versioned null-object count = %d, want 4", len(versions))
	}
	if !versions[0].IsDeleteMarker || !versions[0].IsLatest {
		return fmt.Errorf("latest version is not delete marker: %+v", versions[0])
	}
	gotContents := []string{}
	for _, v := range versions {
		if v.IsDeleteMarker {
			continue
		}
		data, err := readObject(ctx, c, bucketVersioned, "null-object", openstor.GetObjectOptions{VersionID: v.VersionID})
		if err != nil {
			return fmt.Errorf("get version %s: %w", v.VersionID, err)
		}
		gotContents = append(gotContents, string(data))
	}
	sort.Strings(gotContents)
	wantContents := []string{"base-null", "versioned-1", "versioned-2"}
	sort.Strings(wantContents)
	if strings.Join(gotContents, "|") != strings.Join(wantContents, "|") {
		return fmt.Errorf("versioned contents = %v, want %v", gotContents, wantContents)
	}
	if err := expectBytes(ctx, c, bucketSuspended, "susp-key", []byte("susp-null-latest"), openstor.GetObjectOptions{}); err != nil {
		return err
	}
	vc, err := c.GetBucketVersioning(ctx, bucketSuspended)
	if err != nil || !vc.Suspended() {
		return fmt.Errorf("suspended versioning = %+v err=%v", vc, err)
	}

	// Bucket configs.
	policyStr, err := c.GetBucketPolicy(ctx, bucketPolicy)
	if err != nil {
		return fmt.Errorf("get bucket policy: %w", err)
	}
	if !strings.Contains(policyStr, "s3:GetObject") || !strings.Contains(policyStr, bucketPolicy+"/public/*") {
		return fmt.Errorf("bucket policy changed: %s", policyStr)
	}
	gotTags, err := c.GetBucketTagging(ctx, bucketPolicy)
	if err != nil {
		return fmt.Errorf("get bucket tagging: %w", err)
	}
	if gotTags.ToMap()["team"] != "storage" || gotTags.ToMap()["e2e"] != "bucket-tag" {
		return fmt.Errorf("bucket tags changed: %v", gotTags.ToMap())
	}
	gotLC, err := c.GetBucketLifecycle(ctx, bucketPolicy)
	if err != nil {
		return fmt.Errorf("get bucket lifecycle: %w", err)
	}
	if len(gotLC.Rules) != 1 || gotLC.Rules[0].ID != "expire-logs" || int(gotLC.Rules[0].Expiration.Days) != 30 {
		return fmt.Errorf("bucket lifecycle changed: %+v", gotLC)
	}
	gotEnc, err := c.GetBucketEncryption(ctx, bucketPolicy)
	if err != nil {
		return fmt.Errorf("get bucket encryption: %w", err)
	}
	if len(gotEnc.Rules) != 1 || gotEnc.Rules[0].Apply.SSEAlgorithm != "AES256" {
		return fmt.Errorf("bucket encryption changed: %+v", gotEnc)
	}
	return nil
}

func mutate(ctx context.Context, c *openstor.Client) error {
	payload := []byte("post-migration write check")
	if err := putBytes(ctx, c, bucketPlain, "post-migration", payload, openstor.PutObjectOptions{ContentType: "text/plain"}); err != nil {
		return err
	}
	if err := expectBytes(ctx, c, bucketPlain, "post-migration", payload, openstor.GetObjectOptions{}); err != nil {
		return err
	}
	if err := c.RemoveObject(ctx, bucketPlain, "post-migration", openstor.RemoveObjectOptions{}); err != nil {
		return err
	}
	return nil
}
