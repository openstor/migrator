// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/openstor/migrator/internal/source/xl2"
	"github.com/openstor/openstor/pkg/migration"
)

type Options struct {
	Roots                 []string
	MasterKey             string
	SourceCredentials     string
	TargetRootCredentials string
}

type sourceFormat struct {
	Version string `json:"version"`
	Format  string `json:"format"`
	ID      string `json:"id"`
	XL      struct {
		Version          string     `json:"version"`
		This             string     `json:"this"`
		Sets             [][]string `json:"sets"`
		DistributionAlgo string     `json:"distributionAlgo"`
	} `json:"xl"`
}

func Preflight(opts Options) (*Plan, error) {
	mk, err := parseMasterKey(opts.MasterKey)
	if err != nil {
		return nil, err
	}
	targetRootSecret := ""
	if opts.TargetRootCredentials != "" {
		parts := strings.SplitN(opts.TargetRootCredentials, ":", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil, errors.New("target root credentials must be ACCESS_KEY:SECRET_KEY")
		}
		targetRootSecret = parts[1]
	}
	if len(opts.Roots) != 4 {
		return nil, fmt.Errorf("exactly four source roots are required, got %d", len(opts.Roots))
	}
	roots := make([]string, 4)
	seenRoots := make(map[string]struct{})
	for i, raw := range opts.Roots {
		if raw == "" {
			return nil, errors.New("empty source root")
		}
		abs, err := filepath.Abs(raw)
		if err != nil {
			return nil, err
		}
		abs = filepath.Clean(abs)
		if _, dup := seenRoots[abs]; dup {
			return nil, fmt.Errorf("duplicate source root %s", abs)
		}
		seenRoots[abs] = struct{}{}
		st, err := os.Lstat(abs)
		if err != nil {
			return nil, fmt.Errorf("source root %s: %w", abs, err)
		}
		if !st.IsDir() {
			return nil, fmt.Errorf("source root %s is not a directory", abs)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("source root %s is a symlink", abs)
		}
		roots[i] = abs
	}
	// Read and validate format.json on every drive.
	formats := make([]sourceFormat, 4)
	for i, root := range roots {
		if _, err := os.Lstat(filepath.Join(root, ".openstor.sys")); err == nil {
			return nil, fmt.Errorf("source root %s already contains .openstor.sys", root)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		data, err := os.ReadFile(filepath.Join(root, ".minio.sys", "format.json"))
		if err != nil {
			return nil, fmt.Errorf("read format.json from %s: %w", root, err)
		}
		if err := decodeStrictJSON(data, &formats[i]); err != nil {
			return nil, fmt.Errorf("decode format.json from %s: %w", root, err)
		}
		f := formats[i]
		if f.Version != "1" || f.Format != "xl" || f.XL.Version != "3" ||
			f.XL.DistributionAlgo != "SIPMOD+PARITY" || len(f.XL.Sets) != 1 || len(f.XL.Sets[0]) != 4 {
			return nil, fmt.Errorf("source %s format/topology is unsupported", root)
		}
		forms := f.XL.Sets[0]
		found := false
		for _, id := range forms {
			if id == f.XL.This {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("format.json this %q is not in its set", f.XL.This)
		}
		if i > 0 && f.ID != formats[0].ID {
			return nil, fmt.Errorf("deployment id differs on %s", root)
		}
		if i > 0 && strings.Join(f.XL.Sets[0], ",") != strings.Join(formats[0].XL.Sets[0], ",") {
			return nil, fmt.Errorf("drive set differs on %s", root)
		}
	}
	setUUIDs := formats[0].XL.Sets[0]
	seenUUIDs := make(map[string]struct{})
	drives := make([]Drive, 4)
	for i := range formats {
		seenUUIDs[formats[i].XL.This] = struct{}{}
	}
	if len(seenUUIDs) != 4 {
		return nil, errors.New("source drives do not have four distinct UUIDs")
	}
	for idx, id := range setUUIDs {
		found := false
		for i := range formats {
			if formats[i].XL.This == id {
				drives[idx] = Drive{Index: idx, UUID: id, Root: roots[i]}
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("missing drive %s", id)
		}
	}
	// Walk inventories and compute hashes.
	inventories := make([]DriveInventory, 4)
	for i, drive := range drives {
		inv, err := walkDrive(drive.Root)
		if err != nil {
			return nil, fmt.Errorf("walk drive %d: %w", i, err)
		}
		inventories[i] = inv
	}
	for i := 1; i < 4; i++ {
		if err := compareInventories(inventories[0], inventories[i]); err != nil {
			return nil, fmt.Errorf("drive %d differs from drive 0: %w", i, err)
		}
	}
	consumed := make(map[string]struct{})
	var omitted []OmittedDerived
	consumed[".minio.sys/format.json"] = struct{}{}
	systemPrefixes := make([]string, 0)
	// Mark MinIO ephemeral runtime leftovers that are safe to discard after a
	// clean offline stop.
	for rel := range inventories[0].Files {
		if rel == ".minio.sys/format.json" {
			continue
		}
		if isDriveLocalDerived(rel) {
			consumed[rel] = struct{}{}
			omitted = append(omitted, OmittedDerived{Key: rel, Reason: "derived MinIO cache"})
			continue
		}
		switch {
		case rel == ".minio.sys/buckets/.heal/mrf/list.bin":
			data, err := os.ReadFile(filepath.Join(drives[0].Root, filepath.FromSlash(rel)))
			if err != nil {
				return nil, err
			}
			if len(data) != 4 || binary.LittleEndian.Uint16(data[0:2]) != 1 || binary.LittleEndian.Uint16(data[2:4]) != 1 {
				return nil, errors.New("pending MinIO MRF heal list is unsupported")
			}
			consumed[rel] = struct{}{}
		case strings.HasPrefix(rel, ".minio.sys/multipart/"), strings.HasPrefix(rel, ".minio.sys/tmp/"):
			return nil, fmt.Errorf("unsupported non-empty MinIO runtime path %s", rel)
		case strings.HasPrefix(rel, ".minio.sys/") && !strings.HasSuffix(rel, "/xl.meta"):
			parts := strings.Split(rel, "/")
			if len(parts) < 3 {
				return nil, fmt.Errorf("unsupported raw system file %s", rel)
			}
		}
	}
	// Validate source format syntax and build per-drive target format.json
	// values (each drive keeps its own "this" UUID).
	if _, err := convertSourceFormatJSON(mustJSON(formats[0])); err != nil {
		return nil, err
	}
	driveFormats := make([][]byte, 4)
	for i, f := range formats {
		targetFmt := migration.FormatErasureV3{
			Version: f.Version,
			Format:  f.Format,
			ID:      f.ID,
			XL: migration.FormatErasureXL{
				Version:          f.XL.Version,
				This:             drives[i].UUID,
				Sets:             f.XL.Sets,
				DistributionAlgo: f.XL.DistributionAlgo,
			},
		}
		driveFormats[i], err = migration.EncodeFormatJSON(targetFmt)
		if err != nil {
			return nil, fmt.Errorf("target format drive %d: %w", i, err)
		}
	}
	// Discover object metadata files.
	objectRels := make([]string, 0)
	for rel := range inventories[0].Files {
		if strings.HasSuffix(rel, "/xl.meta") {
			objectRels = append(objectRels, strings.TrimSuffix(rel, "/xl.meta"))
		}
	}
	sort.Strings(objectRels)
	plan := &Plan{
		Drives:    make([]DrivePlan, 4),
		Format:    driveFormats[0],
		Inventory: inventories,
	}
	for i := range plan.Drives {
		plan.Drives[i].Drive = drives[i]
		plan.Drives[i].ObjectMeta = make(map[string][]byte)
		plan.Drives[i].SystemFiles = make(map[string][]byte)
		plan.Drives[i].FormatJSON = driveFormats[i]
	}
	var systemDocs []SystemDoc
	var objectCount int
	needsMaster := false
	bucketStates := make(map[string]bucketState)
	var userObjectRels []string
	// Convert system state first so every user object sees its converted
	// bucket Object Lock and versioning context before validation.
	for _, objectRel := range objectRels {
		if strings.HasPrefix(objectRel, ".minio.sys/tmp/") || strings.HasPrefix(objectRel, ".minio.sys/buckets/.heal/mrf/") {
			systemPrefixes = append(systemPrefixes, objectRel+"/")
			continue
		}
		if strings.HasPrefix(objectRel, ".minio.sys/multipart/") {
			return nil, fmt.Errorf("unsupported non-empty multipart upload state %s", objectRel)
		}
		if !strings.HasPrefix(objectRel, ".minio.sys/") {
			userObjectRels = append(userObjectRels, objectRel)
			continue
		}
		systemKey := strings.TrimPrefix(objectRel, ".minio.sys/")
		kind, bucketName, derived, err := classifySystemObject(systemKey)
		if err != nil {
			return nil, err
		}
		if derived {
			omitted = append(omitted, OmittedDerived{Key: systemKey, Reason: "derived MinIO cache"})
			systemPrefixes = append(systemPrefixes, objectRel+"/")
			continue
		}
		// Parse metadata on all drives and validate cross-drive identity.
		sources, modTime, err := parseObjectSources(objectRel, drives, inventories)
		if err != nil {
			return nil, err
		}
		content, err := xl2.DecodeSystemObjectContent(sources)
		if err != nil {
			return nil, fmt.Errorf("decode system object %s: %w", systemKey, err)
		}
		if kind != sysBucketMetadata {
			content, err = decryptSourceMinioSystemDocument(content, systemKey, mk, opts.SourceCredentials)
			if err != nil {
				return nil, err
			}
		}
		targetContent, note, neededTargets, err := convertSystemDocument(kind, bucketName, content, plan, targetRootSecret)
		if err != nil {
			return nil, fmt.Errorf("convert system object %s: %w", systemKey, err)
		}
		if note != "" {
			plan.Manifest.Notes = append(plan.Manifest.Notes, note)
		}
		_ = neededTargets
		if len(targetContent) != 0 {
			systemDocs = append(systemDocs, SystemDoc{Key: systemKey, Data: targetContent, ModTime: modTime, Kind: kind.String()})
			if kind == sysBucketMetadata {
				state, err := bucketStateFromConvertedMetadata(targetContent)
				if err != nil {
					return nil, fmt.Errorf("convert system object %s: %w", systemKey, err)
				}
				bucketStates[bucketName] = state
			}
		}
		systemPrefixes = append(systemPrefixes, objectRel+"/")
	}
	for _, objectRel := range userObjectRels {
		sources, _, err := parseObjectSources(objectRel, drives, inventories)
		if err != nil {
			return nil, err
		}
		bucketName, objectName := splitObjectRel(objectRel)
		targetMetas, referenced, needs, err := convertUserObject(objectRel, bucketName, objectName, sources, drives, mk, bucketStates[bucketName])
		if err != nil {
			return nil, err
		}
		if needs {
			needsMaster = true
		}
		for i := 0; i < 4; i++ {
			plan.Drives[i].ObjectMeta[objectRel+"/xl.meta"] = targetMetas[i]
		}
		consumed[objectRel+"/xl.meta"] = struct{}{}
		for rel := range referenced {
			consumed[rel] = struct{}{}
		}
		objectCount++
	}
	if needsMaster && mk == nil {
		return nil, errors.New("source contains local SSE-S3 objects; --master-key-file or OPENSTOR_MIGRATOR_MASTER_KEY is required")
	}
	for rel := range inventories[0].Files {
		for _, prefix := range systemPrefixes {
			if strings.HasPrefix(rel, prefix) {
				consumed[rel] = struct{}{}
				break
			}
		}
	}
	// Ensure every file in the inventory is accounted for.
	for rel := range inventories[0].Files {
		if _, ok := consumed[rel]; !ok {
			return nil, fmt.Errorf("unrecognized source file %s", rel)
		}
	}
	// Ensure the target backend marker and server config object always exist so
	// target startup reads migrated state rather than treating it as fresh.
	hasMarker := false
	hasConfig := false
	markerTime := int64(0)
	configTime := int64(0)
	for _, doc := range systemDocs {
		if doc.Key == "backend-encrypted" {
			hasMarker = true
		}
		if doc.Key == "config/config.json" {
			hasConfig = true
		}
		if doc.ModTime > markerTime {
			markerTime = doc.ModTime
		}
		if doc.ModTime > configTime {
			configTime = doc.ModTime
		}
	}
	if _, err := os.Stat(filepath.Join(drives[0].Root, ".minio.sys", "format.json")); err == nil {
		if st, statErr := os.Stat(filepath.Join(drives[0].Root, ".minio.sys", "format.json")); statErr == nil {
			if markerTime == 0 {
				markerTime = st.ModTime().UTC().UnixNano()
			}
			if configTime == 0 {
				configTime = st.ModTime().UTC().UnixNano()
			}
		}
	}
	if markerTime == 0 {
		return nil, errors.New("cannot determine target marker timestamp")
	}
	if configTime == 0 {
		configTime = markerTime
	}
	if !hasMarker {
		systemDocs = append(systemDocs, SystemDoc{Key: "backend-encrypted", Data: migration.EncodeBackendEncryptedMarker(), ModTime: markerTime, Kind: sysBackendEncrypted.String()})
	}
	if !hasConfig {
		emptyCfg, err := migration.EncodeServerConfig(migration.ServerConfig{})
		if err != nil {
			return nil, err
		}
		systemDocs = append(systemDocs, SystemDoc{Key: "config/config.json", Data: emptyCfg, ModTime: configTime, Kind: sysServerConfig.String()})
	}
	// Generate target system files on all drives.
	sort.Slice(systemDocs, func(i, j int) bool { return systemDocs[i].Key < systemDocs[j].Key })
	if err := verifyServerConfigNotifications(plan, systemDocs); err != nil {
		return nil, err
	}
	for _, doc := range systemDocs {
		res, err := migration.EncodeSystemObject(migration.SystemObjectRequest{
			Bucket:     ".openstor.sys",
			Object:     doc.Key,
			Data:       doc.Data,
			ModTime:    time.Unix(0, doc.ModTime).UTC(),
			DriveCount: 4,
		})
		if err != nil {
			return nil, fmt.Errorf("encode target system object %s: %w", doc.Key, err)
		}
		for _, f := range res.Files {
			if f.DriveIndex < 0 || f.DriveIndex >= 4 {
				return nil, fmt.Errorf("target system object %s invalid drive index %d", doc.Key, f.DriveIndex)
			}
			plan.Drives[f.DriveIndex].SystemFiles[f.RelativePath] = f.Data
		}
	}
	for i := 0; i < 4; i++ {
		plan.Drives[i].SystemFiles[".openstor.sys/format.json"] = driveFormats[i]
	}
	// Manifest source hashes and stats.
	manifest := Manifest{
		DeploymentID:     formats[0].ID,
		DistributionAlgo: formats[0].XL.DistributionAlgo,
		Objects:          objectCount,
		SystemDocuments:  len(systemDocs),
		OmittedDerived:   omitted,
		SourceStats: map[string]int{
			"files_per_drive": len(inventories[0].Files),
			"system_docs":     len(systemDocs),
		},
	}
	for i, inv := range inventories {
		manifest.Drives = append(manifest.Drives, ManifestDrive{Index: i, UUID: drives[i].UUID, Root: drives[i].Root})
		m := make(map[string]string, len(inv.Files))
		for rel, entry := range inv.Files {
			m[rel] = entry.SHA256
		}
		manifest.SourceHashes[i] = m
	}
	plan.Manifest = manifest
	return plan, nil
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func walkDrive(root string) (DriveInventory, error) {
	inv := DriveInventory{Files: make(map[string]FileEntry)}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink not allowed: %s", path)
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("special file not allowed: %s", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		sum, err := hashFile(path)
		if err != nil {
			return err
		}
		inv.Files[rel] = FileEntry{RelPath: rel, Size: info.Size(), Mode: uint32(info.Mode().Perm()), SHA256: sum}
		return nil
	})
	if err != nil {
		return inv, err
	}
	return inv, nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isDriveLocalDerived(rel string) bool {
	if strings.HasPrefix(rel, ".minio.sys/pool.bin/") {
		return true
	}
	if strings.HasPrefix(rel, ".minio.sys/") && strings.HasSuffix(rel, "/xl.meta.bkp") {
		return true
	}
	if strings.HasPrefix(rel, ".minio.sys/buckets/") && strings.Contains(rel, "/.metacache/") {
		return true
	}
	if rel == ".minio.sys/buckets/.usage.json" || strings.HasPrefix(rel, ".minio.sys/buckets/.usage.json.") ||
		strings.Contains(rel, "/.usage-cache.bin/") {
		return true
	}
	return false
}

func compareInventories(a, b DriveInventory) error {
	filter := func(inv DriveInventory) map[string]FileEntry {
		out := make(map[string]FileEntry)
		for rel, e := range inv.Files {
			if isDriveLocalDerived(rel) {
				continue
			}
			out[rel] = e
		}
		return out
	}
	af, bf := filter(a), filter(b)
	if len(af) != len(bf) {
		return fmt.Errorf("file count %d != %d", len(af), len(bf))
	}
	for rel, ea := range af {
		eb, ok := bf[rel]
		if !ok {
			return fmt.Errorf("missing file %s", rel)
		}
		// Per-drive xl.meta payloads encode per-drive erasure indices and may
		// differ in byte length even when their logical metadata is identical;
		// semantic cross-drive comparison is performed by the XL2 parser.
		if !strings.HasSuffix(rel, "/xl.meta") && ea.Size != eb.Size {
			return fmt.Errorf("file %s size differs (%d != %d)", rel, ea.Size, eb.Size)
		}
		if ea.Mode != eb.Mode {
			return fmt.Errorf("file %s mode differs (%o != %o)", rel, ea.Mode, eb.Mode)
		}
	}
	return nil
}

func parseObjectSources(objectRel string, drives []Drive, inventories []DriveInventory) ([]xl2.ObjectSource, int64, error) {
	sources := make([]xl2.ObjectSource, 4)
	var modTime int64
	for i, drive := range drives {
		rel := objectRel + "/xl.meta"
		if _, ok := inventories[i].Files[rel]; !ok {
			return nil, 0, fmt.Errorf("missing %s on drive %d", rel, i)
		}
		data, err := os.ReadFile(filepath.Join(drive.Root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, 0, err
		}
		meta, err := xl2.Parse(data)
		if err != nil {
			return nil, 0, fmt.Errorf("%s drive %d: %w", rel, i, err)
		}
		if len(meta.Entries) > 0 {
			mt := meta.Entries[0].Header.ModTime
			if i == 0 {
				modTime = mt
			} else if mt != modTime {
				return nil, 0, fmt.Errorf("%s latest modtime differs on drive %d", rel, i)
			}
		}
		sources[i] = xl2.ObjectSource{DriveIndex: i, Root: drive.Root, ObjectRel: objectRel, Meta: meta}
	}
	return sources, modTime, nil
}

type systemKind int

const (
	sysUnknown systemKind = iota
	sysServerConfig
	sysIAMFormat
	sysIAMUser
	sysIAMServiceAccount
	sysIAMGroup
	sysIAMPolicy
	sysIAMMappedPolicy
	sysBucketMetadata
	sysBackendEncrypted
)

func (k systemKind) String() string {
	switch k {
	case sysServerConfig:
		return "server-config"
	case sysIAMFormat:
		return "iam-format"
	case sysIAMUser:
		return "iam-user-identity"
	case sysIAMServiceAccount:
		return "iam-service-account-identity"
	case sysIAMGroup:
		return "iam-group"
	case sysIAMPolicy:
		return "iam-policy"
	case sysIAMMappedPolicy:
		return "iam-mapped-policy"
	case sysBucketMetadata:
		return "bucket-metadata"
	case sysBackendEncrypted:
		return "backend-encrypted"
	default:
		return "unknown"
	}
}

func classifySystemObject(key string) (systemKind, string, bool, error) {
	if key == "" || strings.Contains(key, "\x00") || strings.HasPrefix(key, "/") || strings.Contains(key, "..") {
		return sysUnknown, "", false, fmt.Errorf("invalid system object key %q", key)
	}
	parts := strings.Split(key, "/")
	if key == "pool.bin" {
		return sysUnknown, "", true, nil
	}
	if key == "backend-encrypted" {
		return sysBackendEncrypted, "", false, nil
	}
	if strings.HasPrefix(key, "buckets/") {
		if len(parts) >= 4 && parts[2] == ".metacache" {
			return sysUnknown, parts[1], true, nil
		}
		if key == "buckets/.usage.json" || key == "buckets/.usage.json.bkp" ||
			key == "buckets/.bloomcycle.bin" || key == "buckets/.background-heal.json" {
			return sysUnknown, "", true, nil
		}
		if len(parts) == 3 && parts[2] == ".usage-cache.bin" && parts[1] != "" {
			return sysUnknown, parts[1], true, nil
		}
		if len(parts) == 3 && parts[2] == ".metadata.bin" && parts[1] != "" {
			return sysBucketMetadata, parts[1], false, nil
		}
		if len(parts) >= 2 && parts[1] == ".deleted" {
			return sysUnknown, "", false, fmt.Errorf("deleted-bucket state %s is unsupported", key)
		}
		return sysUnknown, "", false, fmt.Errorf("unsupported durable bucket system object %s", key)
	}
	if key == "config/config.json" {
		return sysServerConfig, "", false, nil
	}
	if strings.HasPrefix(key, "config/iam/") {
		if key == "config/iam/format.json" {
			return sysIAMFormat, "", false, nil
		}
		if strings.HasPrefix(key, "config/iam/sts/") || strings.Contains(key, "/sts/") {
			return sysUnknown, "", false, fmt.Errorf("IAM STS state %s is unsupported", key)
		}
		if len(parts) == 5 && parts[2] == "users" && parts[4] == "identity.json" {
			return sysIAMUser, "", false, nil
		}
		if len(parts) == 5 && parts[2] == "service-accounts" && parts[4] == "identity.json" {
			return sysIAMServiceAccount, "", false, nil
		}
		if len(parts) == 5 && parts[2] == "groups" && parts[4] == "members.json" {
			return sysIAMGroup, "", false, nil
		}
		if len(parts) == 5 && parts[2] == "policies" && parts[4] == "policy.json" {
			return sysIAMPolicy, "", false, nil
		}
		if len(parts) == 5 && parts[2] == "policydb" &&
			(parts[3] == "users" || parts[3] == "groups" || parts[3] == "service-accounts") &&
			strings.HasSuffix(parts[4], ".json") {
			return sysIAMMappedPolicy, "", false, nil
		}
		return sysUnknown, "", false, fmt.Errorf("unsupported IAM system object %s", key)
	}
	if strings.HasPrefix(key, "config/history/") {
		return sysUnknown, "", false, fmt.Errorf("config history %s is unsupported", key)
	}
	if strings.HasPrefix(key, "config/") {
		return sysUnknown, "", false, fmt.Errorf("unsupported server config object %s", key)
	}
	return sysUnknown, "", false, fmt.Errorf("unsupported system object %s", key)
}

func convertSystemDocument(kind systemKind, bucket string, data []byte, plan *Plan, targetRootSecret string) (target []byte, note string, neededTargets []string, err error) {
	switch kind {
	case sysServerConfig:
		target, err = convertSourceServerConfig(data)
		if err == nil && len(target) == 0 {
			return nil, "", nil, nil
		}
		return target, "", nil, err
	case sysIAMFormat:
		var fmtDoc migration.IAMFormatV1
		if err := decodeStrictJSON(data, &fmtDoc); err != nil {
			return nil, "", nil, err
		}
		target, err = migration.EncodeIAMFormat(fmtDoc)
		return target, "", nil, err
	case sysIAMUser:
		target, err := convertSourceUserIdentity(data, false, targetRootSecret)
		return target, "", nil, err
	case sysIAMServiceAccount:
		target, err := convertSourceUserIdentity(data, true, targetRootSecret)
		if err != nil {
			return nil, "", nil, err
		}
		return target, "service account session token re-signed for target root credentials", nil, nil
	case sysIAMGroup:
		target, err := convertSourceGroup(data)
		return target, "", nil, err
	case sysIAMPolicy:
		target, err := convertSourcePolicy(data)
		return target, "", nil, err
	case sysIAMMappedPolicy:
		target, err := convertSourceMappedPolicy(data)
		return target, "", nil, err
	case sysBackendEncrypted:
		if err := migration.ValidateBackendEncryptedMarker(data); err != nil {
			return nil, "", nil, fmt.Errorf("source backend-encrypted marker: %w", err)
		}
		return migration.EncodeBackendEncryptedMarker(), "", nil, nil
	case sysBucketMetadata:
		src, err := decodeSourceBucketMetadata(data)
		if err != nil {
			return nil, "", nil, err
		}
		if src.Name != bucket {
			return nil, "", nil, fmt.Errorf("bucket metadata name %q does not match bucket %q", src.Name, bucket)
		}
		input, needed, note, err := convertBucketMetadata(src, bucket)
		if err != nil {
			return nil, "", nil, err
		}
		target, err := migration.EncodeBucketMetadata(input)
		return target, note, needed, err
	default:
		return nil, "", nil, errors.New("unknown system document kind")
	}
}

func convertBucketMetadata(src SourceBucketMetadata, bucket string) (migration.BucketMetadataInput, []string, string, error) {
	var needed []string
	var notes []string
	if len(src.ReplicationConfigXML) != 0 {
		return migration.BucketMetadataInput{}, nil, "", errors.New("bucket replication configuration is unsupported")
	}
	if len(src.BucketTargetsConfigJSON) != 0 || len(src.BucketTargetsConfigMetaJSON) != 0 {
		return migration.BucketMetadataInput{}, nil, "", errors.New("bucket remote targets are unsupported")
	}
	policyJSON := src.PolicyConfigJSON
	quotaJSON, err := convertSourceQuotaJSON(src.QuotaConfigJSON)
	if err != nil {
		return migration.BucketMetadataInput{}, nil, "", err
	}
	if len(policyJSON) != 0 {
		lower := strings.ToLower(string(policyJSON))
		if strings.Contains(lower, "arn:minio:") || strings.Contains(lower, "arn:openstor:") {
			return migration.BucketMetadataInput{}, nil, "", errors.New("bucket policy extension ARN is unsupported")
		}
	}
	notification := src.NotificationConfigXML
	if len(notification) != 0 {
		converted, ids, err := convertNotificationXML(notification)
		if err != nil {
			return migration.BucketMetadataInput{}, nil, "", err
		}
		notification = converted
		needed = append(needed, ids...)
	}
	lifecycleXML := src.LifecycleConfigXML
	if len(lifecycleXML) != 0 {
		sanitized, err := sanitizeSourceLifecycleXML(lifecycleXML)
		if err != nil {
			return migration.BucketMetadataInput{}, nil, "", err
		}
		hasTransition, err := lifecycleXMLHasTransitions(sanitized)
		if err != nil {
			return migration.BucketMetadataInput{}, nil, "", err
		}
		if hasTransition {
			return migration.BucketMetadataInput{}, nil, "", errors.New("lifecycle transition rules are unsupported")
		}
		lifecycleXML = sanitized
	}
	if !src.PolicyConfigUpdatedAt.IsZero() || !src.ObjectLockConfigUpdatedAt.IsZero() ||
		!src.EncryptionConfigUpdatedAt.IsZero() || !src.TaggingConfigUpdatedAt.IsZero() ||
		!src.QuotaConfigUpdatedAt.IsZero() || !src.ReplicationConfigUpdatedAt.IsZero() ||
		!src.VersioningConfigUpdatedAt.IsZero() || !src.LifecycleConfigUpdatedAt.IsZero() ||
		!src.NotificationConfigUpdatedAt.IsZero() || !src.BucketTargetsConfigUpdatedAt.IsZero() ||
		!src.BucketTargetsConfigMetaUpdatedAt.IsZero() {
		notes = append(notes, fmt.Sprintf("bucket %s: dropped MinIO UpdatedAt tracking fields", bucket))
	}
	out := migration.BucketMetadataInput{
		Name:                        src.Name,
		Created:                     src.Created,
		LockEnabled:                 src.LockEnabled,
		PolicyConfigJSON:            policyJSON,
		NotificationConfigXML:       notification,
		LifecycleConfigXML:          lifecycleXML,
		ObjectLockConfigXML:         src.ObjectLockConfigXML,
		VersioningConfigXML:         src.VersioningConfigXML,
		EncryptionConfigXML:         src.EncryptionConfigXML,
		TaggingConfigXML:            src.TaggingConfigXML,
		QuotaConfigJSON:             quotaJSON,
		ReplicationConfigXML:        nil,
		BucketTargetsConfigJSON:     nil,
		BucketTargetsConfigMetaJSON: nil,
	}
	return out, needed, strings.Join(notes, "; "), nil
}

func verifyServerConfigNotifications(plan *Plan, docs []SystemDoc) error {
	// Build target webhook target IDs from converted server config.
	configured := make(map[string]bool)
	for _, doc := range docs {
		if doc.Kind != "server-config" {
			continue
		}
		cfg, err := migration.DecodeServerConfig(doc.Data)
		if err != nil {
			return err
		}
		for targetName, kvs := range cfg["notify_webhook"] {
			values := make(map[string]string)
			for _, kv := range kvs {
				values[kv.Key] = kv.Value
			}
			if values["enable"] == "on" && values["endpoint"] != "" {
				name := targetName
				if name == "1" {
					name = "1"
				}
				configured[name] = true
			}
		}
	}
	for _, doc := range docs {
		if doc.Kind != "bucket-metadata" {
			continue
		}
		input, err := migration.DecodeBucketMetadata(doc.Data)
		if err != nil {
			return err
		}
		if len(input.NotificationConfigXML) == 0 {
			continue
		}
		ids, err := notificationTargetIDs(input.NotificationConfigXML)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if id == "default" {
				id = "1"
			}
			if !configured[id] {
				return fmt.Errorf("notification target %q is not configured in migrated server config", id)
			}
		}
	}
	return nil
}

func splitObjectRel(objectRel string) (bucket, object string) {
	parts := strings.SplitN(objectRel, "/", 2)
	if len(parts) == 1 {
		return parts[0], ""
	}
	bucket, object = parts[0], parts[1]
	if strings.HasSuffix(object, "__XLDIR__") {
		object = strings.TrimSuffix(object, "__XLDIR__") + "/"
	}
	return bucket, object
}

type sourceQuotaJSON struct {
	Quota     uint64 `json:"quota"`
	Size      uint64 `json:"size"`
	Rate      uint64 `json:"rate"`
	Requests  uint64 `json:"requests"`
	QuotaType string `json:"quotatype"`
}

type targetQuotaJSON struct {
	Quota uint64 `json:"quota"`
	Type  string `json:"quotatype"`
}

func convertSourceQuotaJSON(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var src sourceQuotaJSON
	if err := decodeStrictJSON(data, &src); err != nil {
		return nil, fmt.Errorf("source bucket quota: %w", err)
	}
	if src.Rate != 0 || src.Requests != 0 {
		return nil, errors.New("bucket quota rate/request limits are unsupported")
	}
	effective := src.Quota
	if src.Size > 0 {
		if effective > 0 && effective != src.Size {
			return nil, errors.New("bucket quota has conflicting quota and size values")
		}
		effective = src.Size
	}
	if effective == 0 {
		if src.QuotaType != "" && src.QuotaType != "hard" {
			return nil, fmt.Errorf("unsupported bucket quota type %q", src.QuotaType)
		}
		return nil, nil
	}
	if src.QuotaType != "hard" {
		return nil, fmt.Errorf("unsupported bucket quota type %q", src.QuotaType)
	}
	return json.Marshal(targetQuotaJSON{Quota: effective, Type: "hard"})
}
