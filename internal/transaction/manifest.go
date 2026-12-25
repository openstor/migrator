// SPDX-License-Identifier: AGPL-3.0-only

package transaction

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	SchemaVersion = 1

	StateInitialized     = "INITIALIZED"
	StateBackupVerified  = "BACKUP_VERIFIED"
	StateStaging         = "STAGING"
	StateStaged          = "STAGED"
	StateValidated       = "VALIDATED"
	StateCommitIntent    = "COMMIT_INTENT"
	StateCommitting      = "COMMITTING"
	StateCommitted       = "COMMITTED"
	StateRolledBack      = "ROLLED_BACK"
	StateFailedPreCommit = "FAILED_PRE_COMMIT"
)

type DriveMeta struct {
	Index      int    `json:"index"`
	UUID       string `json:"uuid"`
	Root       string `json:"root"`
	BackupRoot string `json:"backup_root"`
}

type Manifest struct {
	SchemaVersion  int                  `json:"schema_version"`
	TxnID          string               `json:"txn_id"`
	TargetFormat   int                  `json:"target_format_version"`
	DeploymentID   string               `json:"deployment_id"`
	Drives         []DriveMeta          `json:"drives"`
	SourceHashes   [4]map[string]string `json:"source_hashes"`
	SourceModes    [4]map[string]uint32 `json:"source_modes"`
	TargetHashes   [4]map[string]string `json:"target_hashes"`
	ObjectMeta     []string             `json:"object_meta"`
	OmittedDerived []string             `json:"omitted_derived,omitempty"`
	Notes          []string             `json:"notes,omitempty"`
	CreatedAt      time.Time            `json:"created_at"`
}

type Journal struct {
	SchemaVersion int       `json:"schema_version"`
	TxnID         string    `json:"txn_id"`
	State         string    `json:"state"`
	Error         string    `json:"error,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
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

func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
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
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func readJSON(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return err
	}
	return nil
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	// Directory Sync is supported on Unix; on Windows it returns an error
	// which is safe to ignore.
	_ = f.Sync()
	return nil
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func copyFileSecure(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func verifyFileHash(path, want string) error {
	got, err := hashFile(path)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("hash mismatch for %s: got %s want %s", path, got, want)
	}
	return nil
}

func pathWithin(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func ensureOutside(paths []string, roots []string, label string) error {
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		abs = filepath.Clean(abs)
		for _, root := range roots {
			rabs, err := filepath.Abs(root)
			if err != nil {
				return err
			}
			rabs = filepath.Clean(rabs)
			if abs == rabs || pathWithin(abs, rabs) || pathWithin(rabs, abs) {
				return fmt.Errorf("%s %s overlaps source root %s", label, abs, rabs)
			}
		}
	}
	return nil
}

func requireEmptyDir(path string) error {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is not a directory", path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("%s is not empty", path)
	}
	return nil
}
