// SPDX-License-Identifier: AGPL-3.0-only

package transaction

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/openstor/migrator/internal/convert"
	"github.com/openstor/openstor/pkg/migration"
)

var (
	ErrIntegrity       = errors.New("integrity violation")
	ErrRollbackRefused = errors.New("rollback refused after commit intent")
)

func newTxnID() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:]), nil
}

func Convert(opts convert.Options, stateDir, backupDir string) (*Manifest, error) {
	plan, err := convert.Preflight(opts)
	if err != nil {
		return nil, err
	}
	roots := make([]string, 4)
	for i, d := range plan.Drives {
		roots[i] = d.Drive.Root
	}
	if err := ensureOutside([]string{stateDir, backupDir}, roots, "state/backup directory"); err != nil {
		return nil, err
	}
	if err := requireEmptyDir(stateDir); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if err := requireEmptyDir(backupDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	stateAbs, err := filepath.Abs(stateDir)
	if err != nil {
		return nil, err
	}
	backupAbs, err := filepath.Abs(backupDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(stateAbs, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(backupAbs, 0o700); err != nil {
		return nil, err
	}
	lock, err := acquireStateLock(filepath.Join(stateAbs, "lock"))
	if err != nil {
		return nil, err
	}
	defer lock.close()
	txnID, err := newTxnID()
	if err != nil {
		return nil, err
	}
	manifest, err := buildManifest(plan, txnID, backupAbs)
	if err != nil {
		return nil, err
	}
	journal := Journal{SchemaVersion: SchemaVersion, TxnID: txnID, State: StateInitialized, UpdatedAt: time.Now().UTC()}
	if err := writeJournal(stateAbs, &journal); err != nil {
		return nil, err
	}
	if err := writeJSONAtomic(filepath.Join(stateAbs, "manifest.json"), manifest); err != nil {
		return nil, err
	}
	if err := backupSources(manifest); err != nil {
		_ = writeJournalState(stateAbs, &journal, StateFailedPreCommit, err.Error())
		return nil, err
	}
	if err := writeJournalState(stateAbs, &journal, StateBackupVerified, ""); err != nil {
		return nil, err
	}
	if err := writeJSONAtomic(filepath.Join(stateAbs, "backup-manifest.json"), manifest); err != nil {
		return nil, err
	}
	if err := writeJournalState(stateAbs, &journal, StateStaging, ""); err != nil {
		return nil, err
	}
	if err := stagePlan(plan, manifest); err != nil {
		_ = writeJournalState(stateAbs, &journal, StateFailedPreCommit, err.Error())
		return nil, err
	}
	if err := writeJournalState(stateAbs, &journal, StateStaged, ""); err != nil {
		return nil, err
	}
	if err := validateStaged(manifest); err != nil {
		_ = writeJournalState(stateAbs, &journal, StateFailedPreCommit, err.Error())
		return nil, err
	}
	if err := writeJournalState(stateAbs, &journal, StateValidated, ""); err != nil {
		return nil, err
	}
	if err := writeJournalState(stateAbs, &journal, StateCommitIntent, ""); err != nil {
		return nil, err
	}
	if err := writeJournalState(stateAbs, &journal, StateCommitting, ""); err != nil {
		return nil, err
	}
	if err := applyCommit(manifest); err != nil {
		return nil, err
	}
	if err := writeJournalState(stateAbs, &journal, StateCommitted, ""); err != nil {
		return nil, err
	}
	return manifest, nil
}

func buildManifest(plan *convert.Plan, txnID, backupAbs string) (*Manifest, error) {
	manifest := &Manifest{
		SchemaVersion: SchemaVersion,
		TxnID:         txnID,
		TargetFormat:  migrationTargetVersion(),
		DeploymentID:  plan.Manifest.DeploymentID,
		CreatedAt:     time.Now().UTC(),
		Notes:         append([]string(nil), plan.Manifest.Notes...),
	}
	for _, omitted := range plan.Manifest.OmittedDerived {
		manifest.OmittedDerived = append(manifest.OmittedDerived, omitted.Key)
	}
	for i := 0; i < 4; i++ {
		d := plan.Drives[i].Drive
		manifest.Drives = append(manifest.Drives, DriveMeta{
			Index: d.Index, UUID: d.UUID, Root: d.Root,
			BackupRoot: filepath.Join(backupAbs, fmt.Sprintf("drive-%d", i)),
		})
		src := plan.Manifest.SourceHashes[i]
		manifest.SourceHashes[i] = make(map[string]string, len(src))
		manifest.SourceModes[i] = make(map[string]uint32)
		manifest.TargetHashes[i] = make(map[string]string)
		for rel, hash := range src {
			manifest.SourceHashes[i][rel] = hash
			if entry, ok := plan.Inventory[i].Files[rel]; ok {
				manifest.SourceModes[i][rel] = entry.Mode
			}
			if strings.HasPrefix(rel, ".minio.sys/") {
				continue
			}
			manifest.TargetHashes[i][rel] = hash
		}
		for rel, data := range plan.Drives[i].ObjectMeta {
			manifest.TargetHashes[i][rel] = hashBytes(data)
		}
		for rel, data := range plan.Drives[i].SystemFiles {
			if !strings.HasPrefix(rel, ".openstor.sys/") {
				return nil, fmt.Errorf("target system file path %s is outside .openstor.sys", rel)
			}
			manifest.TargetHashes[i][rel] = hashBytes(data)
		}
	}
	objectSet := make(map[string]struct{})
	for rel := range plan.Drives[0].ObjectMeta {
		objectSet[rel] = struct{}{}
	}
	for rel := range objectSet {
		manifest.ObjectMeta = append(manifest.ObjectMeta, rel)
	}
	sort.Strings(manifest.ObjectMeta)
	return manifest, nil
}

func migrationTargetVersion() int { return migration.TargetFormatVersion }

func writeJournal(stateDir string, j *Journal) error {
	j.UpdatedAt = time.Now().UTC()
	return writeJSONAtomic(filepath.Join(stateDir, "journal.json"), j)
}

func writeJournalState(stateDir string, j *Journal, state, errMsg string) error {
	j.State = state
	j.Error = errMsg
	return writeJournal(stateDir, j)
}

func loadState(stateDir string) (*Manifest, *Journal, error) {
	var manifest Manifest
	var journal Journal
	if err := readJSON(filepath.Join(stateDir, "manifest.json"), &manifest); err != nil {
		return nil, nil, err
	}
	if err := readJSON(filepath.Join(stateDir, "journal.json"), &journal); err != nil {
		return nil, nil, err
	}
	if manifest.TxnID == "" || journal.TxnID != manifest.TxnID {
		return nil, nil, fmt.Errorf("%w: journal/manifest transaction mismatch", ErrIntegrity)
	}
	return &manifest, &journal, nil
}

func backupSources(manifest *Manifest) error {
	for i := range manifest.Drives {
		drive := manifest.Drives[i]
		if err := os.MkdirAll(drive.BackupRoot, 0o700); err != nil {
			return err
		}
		for rel, hash := range manifest.SourceHashes[i] {
			src := filepath.Join(drive.Root, filepath.FromSlash(rel))
			dst := filepath.Join(drive.BackupRoot, filepath.FromSlash(rel))
			if err := copyFileSecure(src, dst, 0o600); err != nil {
				return fmt.Errorf("backup %s: %w", rel, err)
			}
			if err := verifyFileHash(dst, hash); err != nil {
				return fmt.Errorf("backup verification %s: %w", rel, err)
			}
		}
		if err := syncDir(drive.BackupRoot); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func objectStagePath(root, rel, txnID string) string {
	dir := filepath.Dir(filepath.FromSlash(rel))
	return filepath.Join(root, dir, ".xl.meta.migrator-"+txnID+".stage")
}

func systemStageRoot(root, txnID string) string {
	return filepath.Join(root, ".openstor.sys.migrator-"+txnID+".stage")
}

func stagePlan(plan *convert.Plan, manifest *Manifest) error {
	for i := 0; i < 4; i++ {
		root := manifest.Drives[i].Root
		for rel, data := range plan.Drives[i].ObjectMeta {
			temp := objectStagePath(root, rel, manifest.TxnID)
			if _, err := os.Lstat(temp); err == nil {
				return fmt.Errorf("staging path already exists: %s", temp)
			}
			if err := writeFileSync(temp, data, 0o644); err != nil {
				return err
			}
			if err := verifyFileHash(temp, manifest.TargetHashes[i][rel]); err != nil {
				return err
			}
			if err := syncDir(filepath.Dir(temp)); err != nil {
				return err
			}
		}
		stageRoot := systemStageRoot(root, manifest.TxnID)
		if _, err := os.Lstat(stageRoot); err == nil {
			return fmt.Errorf("system staging root already exists: %s", stageRoot)
		}
		if err := os.MkdirAll(stageRoot, 0o755); err != nil {
			return err
		}
		for rel, data := range plan.Drives[i].SystemFiles {
			sub := strings.TrimPrefix(rel, ".openstor.sys/")
			dst := filepath.Join(stageRoot, filepath.FromSlash(sub))
			if err := writeFileSync(dst, data, 0o644); err != nil {
				return err
			}
			if err := verifyFileHash(dst, manifest.TargetHashes[i][rel]); err != nil {
				return err
			}
			if err := syncDir(filepath.Dir(dst)); err != nil {
				return err
			}
		}
		if err := syncTree(stageRoot); err != nil {
			return err
		}
	}
	return nil
}

func writeFileSync(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func syncTree(root string) error {
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return syncDir(path)
		}
		return nil
	})
	return err
}

func scanRootHashes(root string, ignore func(rel string) bool) (map[string]string, error) {
	out := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink in source root: %s", ErrIntegrity, path)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%w: special file in source root: %s", ErrIntegrity, path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if ignore != nil && ignore(rel) {
			return nil
		}
		hash, err := hashFile(path)
		if err != nil {
			return err
		}
		out[rel] = hash
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func compareHashMaps(label string, got, want map[string]string) error {
	if len(got) != len(want) {
		return fmt.Errorf("%w: %s file count %d != %d", ErrIntegrity, label, len(got), len(want))
	}
	for rel, wh := range want {
		gh, ok := got[rel]
		if !ok {
			return fmt.Errorf("%w: %s missing %s", ErrIntegrity, label, rel)
		}
		if gh != wh {
			return fmt.Errorf("%w: %s hash mismatch for %s", ErrIntegrity, label, rel)
		}
	}
	return nil
}

func ignoreStaging(manifest *Manifest) func(string) bool {
	objTemps := make(map[string]struct{}, len(manifest.ObjectMeta))
	for _, rel := range manifest.ObjectMeta {
		for _, d := range manifest.Drives {
			t := objectStagePath(d.Root, rel, manifest.TxnID)
			r, _ := filepath.Rel(d.Root, t)
			objTemps[filepath.ToSlash(r)] = struct{}{}
		}
	}
	return func(rel string) bool {
		if strings.HasPrefix(rel, ".openstor.sys.migrator-"+manifest.TxnID+".stage/") {
			return true
		}
		_, ok := objTemps[rel]
		return ok
	}
}

func verifySourceUnchanged(manifest *Manifest) error {
	ignore := ignoreStaging(manifest)
	for i := range manifest.Drives {
		got, err := scanRootHashes(manifest.Drives[i].Root, ignore)
		if err != nil {
			return err
		}
		if err := compareHashMaps(fmt.Sprintf("source drive %d", i), got, manifest.SourceHashes[i]); err != nil {
			return err
		}
	}
	return nil
}

func verifyBackup(manifest *Manifest) error {
	for i := range manifest.Drives {
		drive := manifest.Drives[i]
		got, err := scanRootHashes(drive.BackupRoot, nil)
		if err != nil {
			return err
		}
		if err := compareHashMaps(fmt.Sprintf("backup drive %d", i), got, manifest.SourceHashes[i]); err != nil {
			return err
		}
	}
	return nil
}

func validateStaged(manifest *Manifest) error {
	if err := verifySourceUnchanged(manifest); err != nil {
		return err
	}
	if err := verifyBackup(manifest); err != nil {
		return err
	}
	for i := range manifest.Drives {
		drive := manifest.Drives[i]
		for _, rel := range manifest.ObjectMeta {
			temp := objectStagePath(drive.Root, rel, manifest.TxnID)
			if err := verifyFileHash(temp, manifest.TargetHashes[i][rel]); err != nil {
				return fmt.Errorf("%w: staged %s: %v", ErrIntegrity, rel, err)
			}
		}
		stageRoot := systemStageRoot(drive.Root, manifest.TxnID)
		got := make(map[string]string)
		err := filepath.WalkDir(stageRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(stageRoot, path)
			if err != nil {
				return err
			}
			hash, err := hashFile(path)
			if err != nil {
				return err
			}
			got[".openstor.sys/"+filepath.ToSlash(rel)] = hash
			return nil
		})
		if err != nil {
			return fmt.Errorf("%w: stage system root: %v", ErrIntegrity, err)
		}
		want := make(map[string]string)
		for rel, hash := range manifest.TargetHashes[i] {
			if strings.HasPrefix(rel, ".openstor.sys/") {
				want[rel] = hash
			}
		}
		if err := compareHashMaps(fmt.Sprintf("staged system drive %d", i), got, want); err != nil {
			return err
		}
	}
	return nil
}

func applyCommit(manifest *Manifest) error {
	for i := range manifest.Drives {
		drive := manifest.Drives[i]
		root := drive.Root
		oldMinio := filepath.Join(root, ".minio.sys")
		oldTrash := filepath.Join(root, ".minio.sys.migrator-"+manifest.TxnID+".old")
		stageRoot := systemStageRoot(root, manifest.TxnID)
		targetRoot := filepath.Join(root, ".openstor.sys")
		if _, err := os.Lstat(oldMinio); err == nil {
			if _, err2 := os.Lstat(oldTrash); err2 == nil {
				return fmt.Errorf("%w: both .minio.sys and trash root exist on drive %d", ErrIntegrity, i)
			}
			if err := os.Rename(oldMinio, oldTrash); err != nil {
				return err
			}
			if err := syncDir(root); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, err := os.Lstat(stageRoot); err == nil {
			if _, err2 := os.Lstat(targetRoot); err2 == nil {
				return fmt.Errorf("%w: both staged and target system root exist on drive %d", ErrIntegrity, i)
			}
			if err := os.Rename(stageRoot, targetRoot); err != nil {
				return err
			}
			if err := syncDir(root); err != nil {
				return err
			}
		} else if errors.Is(err, os.ErrNotExist) {
			if _, err2 := os.Lstat(targetRoot); err2 != nil {
				return fmt.Errorf("%w: target system root missing on drive %d", ErrIntegrity, i)
			}
		} else {
			return err
		}
		for _, rel := range manifest.ObjectMeta {
			temp := objectStagePath(root, rel, manifest.TxnID)
			dest := filepath.Join(root, filepath.FromSlash(rel))
			want := manifest.TargetHashes[i][rel]
			tempExists := false
			if _, err := os.Lstat(temp); err == nil {
				tempExists = true
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			destHash := ""
			destExists := false
			if _, err := os.Lstat(dest); err == nil {
				destExists = true
				h, err := hashFile(dest)
				if err != nil {
					return err
				}
				destHash = h
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if !tempExists {
				if !destExists || destHash != want {
					return fmt.Errorf("%w: staged metadata missing and destination mismatch for %s on drive %d", ErrIntegrity, rel, i)
				}
				continue
			}
			if err := verifyFileHash(temp, want); err != nil {
				return fmt.Errorf("%w: staged %s: %v", ErrIntegrity, rel, err)
			}
			if destExists && destHash == want {
				return fmt.Errorf("%w: both staged temp and committed destination exist for %s on drive %d", ErrIntegrity, rel, i)
			}
			if runtime.GOOS == "windows" && destExists {
				if err := os.Remove(dest); err != nil {
					return err
				}
			}
			if err := os.Rename(temp, dest); err != nil {
				return err
			}
			if err := syncDir(filepath.Dir(dest)); err != nil {
				return err
			}
		}
		if err := os.RemoveAll(oldTrash); err != nil {
			return err
		}
		if err := syncDir(root); err != nil {
			return err
		}
	}
	return nil
}

func Verify(stateDir string, expectedRoots ...string) error {
	stateAbs, err := filepath.Abs(stateDir)
	if err != nil {
		return err
	}
	lock, err := acquireStateLock(filepath.Join(stateAbs, "lock"))
	if err != nil {
		return err
	}
	defer lock.close()
	manifest, journal, err := loadState(stateAbs)
	if err != nil {
		return err
	}
	if len(expectedRoots) > 0 {
		if len(expectedRoots) != 4 || len(manifest.Drives) != 4 {
			return fmt.Errorf("%w: verify requires exactly four source roots", ErrIntegrity)
		}
		for i, raw := range expectedRoots {
			abs, err := filepath.Abs(raw)
			if err != nil {
				return err
			}
			if filepath.Clean(abs) != filepath.Clean(manifest.Drives[i].Root) {
				return fmt.Errorf("%w: source root %d is %s, manifest expects %s", ErrIntegrity, i, abs, manifest.Drives[i].Root)
			}
		}
	}
	if journal.State != StateCommitted {
		return fmt.Errorf("%w: transaction state is %s, not COMMITTED", ErrIntegrity, journal.State)
	}
	if err := verifyBackup(manifest); err != nil {
		return err
	}
	for i := range manifest.Drives {
		got, err := scanRootHashes(manifest.Drives[i].Root, nil)
		if err != nil {
			return err
		}
		if err := compareHashMaps(fmt.Sprintf("target drive %d", i), got, manifest.TargetHashes[i]); err != nil {
			return err
		}
	}
	return nil
}

func Recover(stateDir string, commit bool) (*Journal, error) {
	stateAbs, err := filepath.Abs(stateDir)
	if err != nil {
		return nil, err
	}
	lock, err := acquireStateLock(filepath.Join(stateAbs, "lock"))
	if err != nil {
		return nil, err
	}
	defer lock.close()
	manifest, journal, err := loadState(stateAbs)
	if err != nil {
		return nil, err
	}
	switch journal.State {
	case StateStaged, StateValidated:
		if commit {
			if err := validateStaged(manifest); err != nil {
				return nil, err
			}
			if err := writeJournalState(stateAbs, journal, StateCommitIntent, ""); err != nil {
				return nil, err
			}
			if err := writeJournalState(stateAbs, journal, StateCommitting, ""); err != nil {
				return nil, err
			}
			if err := applyCommit(manifest); err != nil {
				return nil, err
			}
			if err := verifyTarget(manifest); err != nil {
				return nil, err
			}
			if err := writeJournalState(stateAbs, journal, StateCommitted, ""); err != nil {
				return nil, err
			}
			return journal, nil
		}
		if err := verifySourceUnchanged(manifest); err != nil {
			return nil, err
		}
		if err := cleanupStaging(manifest); err != nil {
			return nil, err
		}
		if err := writeJournalState(stateAbs, journal, StateRolledBack, ""); err != nil {
			return nil, err
		}
		return journal, nil
	case StateInitialized, StateBackupVerified, StateStaging, StateFailedPreCommit:
		if err := verifySourceUnchanged(manifest); err != nil {
			return nil, err
		}
		if err := cleanupStaging(manifest); err != nil {
			return nil, err
		}
		if err := writeJournalState(stateAbs, journal, StateRolledBack, ""); err != nil {
			return nil, err
		}
		return journal, nil
	case StateCommitIntent, StateCommitting:
		if err := writeJournalState(stateAbs, journal, StateCommitting, ""); err != nil {
			return nil, err
		}
		if err := applyCommit(manifest); err != nil {
			return nil, err
		}
		if err := verifyTarget(manifest); err != nil {
			return nil, err
		}
		if err := writeJournalState(stateAbs, journal, StateCommitted, ""); err != nil {
			return nil, err
		}
		return journal, nil
	case StateCommitted:
		if err := verifyTarget(manifest); err != nil {
			return nil, err
		}
		return journal, nil
	case StateRolledBack:
		if err := verifySourceUnchanged(manifest); err != nil {
			return nil, err
		}
		return journal, nil
	default:
		return nil, fmt.Errorf("unknown journal state %q", journal.State)
	}
}

func Rollback(stateDir string) error {
	stateAbs, err := filepath.Abs(stateDir)
	if err != nil {
		return err
	}
	lock, err := acquireStateLock(filepath.Join(stateAbs, "lock"))
	if err != nil {
		return err
	}
	defer lock.close()
	manifest, journal, err := loadState(stateAbs)
	if err != nil {
		return err
	}
	switch journal.State {
	case StateCommitIntent, StateCommitting, StateCommitted:
		return fmt.Errorf("%w: transaction is in %s", ErrRollbackRefused, journal.State)
	case StateRolledBack:
		return verifySourceUnchanged(manifest)
	case StateInitialized, StateBackupVerified, StateStaging, StateStaged, StateValidated, StateFailedPreCommit:
		if err := verifySourceUnchanged(manifest); err != nil {
			return err
		}
		if err := cleanupStaging(manifest); err != nil {
			return err
		}
		return writeJournalState(stateAbs, journal, StateRolledBack, "")
	default:
		return fmt.Errorf("unknown journal state %q", journal.State)
	}
}

func cleanupStaging(manifest *Manifest) error {
	for _, drive := range manifest.Drives {
		for _, rel := range manifest.ObjectMeta {
			temp := objectStagePath(drive.Root, rel, manifest.TxnID)
			if err := os.Remove(temp); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if err := os.RemoveAll(systemStageRoot(drive.Root, manifest.TxnID)); err != nil {
			return err
		}
	}
	return nil
}

func verifyTarget(manifest *Manifest) error {
	for i := range manifest.Drives {
		got, err := scanRootHashes(manifest.Drives[i].Root, nil)
		if err != nil {
			return err
		}
		if err := compareHashMaps(fmt.Sprintf("target drive %d", i), got, manifest.TargetHashes[i]); err != nil {
			return err
		}
	}
	return nil
}
