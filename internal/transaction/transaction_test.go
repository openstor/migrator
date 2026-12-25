// SPDX-License-Identifier: AGPL-3.0-only

package transaction

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/openstor/migrator/internal/convert"
)

func makeRoots(t *testing.T) []string {
	t.Helper()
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
		doc := map[string]any{
			"version": "1", "format": "xl",
			"id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
			"xl": map[string]any{
				"version": "3", "this": ids[i], "sets": [][]string{ids},
				"distributionAlgo": "SIPMOD+PARITY",
			},
		}
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".minio.sys", "format.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return roots
}

func TestConvertVerifyAndCommitRollbackBoundary(t *testing.T) {
	roots := makeRoots(t)
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	backupDir := filepath.Join(base, "backup")
	manifest, err := Convert(convert.Options{Roots: roots}, stateDir, backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.TargetFormat != migrationTargetVersion() {
		t.Fatalf("target format = %d", manifest.TargetFormat)
	}
	journal := Journal{}
	if err := readJSON(filepath.Join(stateDir, "journal.json"), &journal); err != nil {
		t.Fatal(err)
	}
	if journal.State != StateCommitted {
		t.Fatalf("journal state = %s", journal.State)
	}
	for _, p := range []string{
		filepath.Join(stateDir, "journal.json"),
		filepath.Join(stateDir, "manifest.json"),
		filepath.Join(stateDir, "backup-manifest.json"),
	} {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s permissions = %o, want 0600", p, st.Mode().Perm())
		}
	}
	for i, root := range roots {
		if _, err := os.Stat(filepath.Join(root, ".minio.sys")); !os.IsNotExist(err) {
			t.Fatalf("source system root still exists on drive %d", i)
		}
		if _, err := os.Stat(filepath.Join(root, ".openstor.sys", "format.json")); err != nil {
			t.Fatalf("target format missing on drive %d: %v", i, err)
		}
		if _, err := os.Stat(filepath.Join(manifest.Drives[i].BackupRoot, ".minio.sys", "format.json")); err != nil {
			t.Fatalf("backup missing source file on drive %d: %v", i, err)
		}
	}
	if err := Verify(stateDir); err != nil {
		t.Fatalf("verify after commit: %v", err)
	}
	if err := Rollback(stateDir); !errors.Is(err, ErrRollbackRefused) {
		t.Fatalf("rollback after commit error = %v, want ErrRollbackRefused", err)
	}
}

func TestPreCommitRollbackAndRecoverForward(t *testing.T) {
	// Pre-commit rollback discards staging and leaves source untouched.
	roots := makeRoots(t)
	plan, err := convert.Preflight(convert.Options{Roots: roots})
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	backupDir := filepath.Join(base, "backup")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, err := buildManifest(plan, "txn-rollback", backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomic(filepath.Join(stateDir, "manifest.json"), manifest); err != nil {
		t.Fatal(err)
	}
	journal := Journal{SchemaVersion: SchemaVersion, TxnID: manifest.TxnID, State: StateInitialized}
	if err := writeJournal(stateDir, &journal); err != nil {
		t.Fatal(err)
	}
	if err := backupSources(manifest); err != nil {
		t.Fatal(err)
	}
	if err := writeJournalState(stateDir, &journal, StateStaging, ""); err != nil {
		t.Fatal(err)
	}
	if err := stagePlan(plan, manifest); err != nil {
		t.Fatal(err)
	}
	if err := writeJournalState(stateDir, &journal, StateStaged, ""); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(stateDir); err != nil {
		t.Fatalf("pre-commit rollback: %v", err)
	}
	if err := readJSON(filepath.Join(stateDir, "journal.json"), &journal); err != nil {
		t.Fatal(err)
	}
	if journal.State != StateRolledBack {
		t.Fatalf("rollback journal state = %s", journal.State)
	}
	for _, root := range roots {
		if _, err := os.Stat(filepath.Join(root, ".openstor.sys")); !os.IsNotExist(err) {
			t.Fatalf("rollback created target root %s", root)
		}
		if _, err := os.Stat(filepath.Join(root, ".minio.sys", "format.json")); err != nil {
			t.Fatalf("rollback damaged source %s: %v", root, err)
		}
	}

	// A crash after COMMIT_INTENT before applyCommit recovers forward to COMMITTED.
	roots2 := makeRoots(t)
	plan2, err := convert.Preflight(convert.Options{Roots: roots2})
	if err != nil {
		t.Fatal(err)
	}
	state2 := filepath.Join(base, "state2")
	backup2 := filepath.Join(base, "backup2")
	if err := os.MkdirAll(state2, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backup2, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest2, err := buildManifest(plan2, "txn-forward", backup2)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomic(filepath.Join(state2, "manifest.json"), manifest2); err != nil {
		t.Fatal(err)
	}
	journal2 := Journal{SchemaVersion: SchemaVersion, TxnID: manifest2.TxnID, State: StateInitialized}
	if err := writeJournal(state2, &journal2); err != nil {
		t.Fatal(err)
	}
	if err := backupSources(manifest2); err != nil {
		t.Fatal(err)
	}
	if err := stagePlan(plan2, manifest2); err != nil {
		t.Fatal(err)
	}
	if err := writeJournalState(state2, &journal2, StateCommitIntent, ""); err != nil {
		t.Fatal(err)
	}
	recovered, err := Recover(state2, false)
	if err != nil {
		t.Fatalf("forward recover: %v", err)
	}
	if recovered.State != StateCommitted {
		t.Fatalf("recovered state = %s, want COMMITTED", recovered.State)
	}
	for i, root := range roots2 {
		if _, err := os.Stat(filepath.Join(root, ".minio.sys")); !os.IsNotExist(err) {
			t.Fatalf("source system root resurrected on drive %d", i)
		}
		if _, err := os.Stat(filepath.Join(root, ".openstor.sys", "format.json")); err != nil {
			t.Fatalf("forward recovery target missing on drive %d: %v", i, err)
		}
	}
	if err := Rollback(state2); !errors.Is(err, ErrRollbackRefused) {
		t.Fatalf("rollback after forward recovery = %v", err)
	}
}

func TestFingerprintDriftAbortsBeforeCommit(t *testing.T) {
	roots := makeRoots(t)
	plan, err := convert.Preflight(convert.Options{Roots: roots})
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	backupDir := filepath.Join(base, "backup")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, err := buildManifest(plan, "txn-drift", backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomic(filepath.Join(stateDir, "manifest.json"), manifest); err != nil {
		t.Fatal(err)
	}
	journal := Journal{SchemaVersion: SchemaVersion, TxnID: manifest.TxnID, State: StateInitialized}
	if err := writeJournal(stateDir, &journal); err != nil {
		t.Fatal(err)
	}
	if err := backupSources(manifest); err != nil {
		t.Fatal(err)
	}
	if err := stagePlan(plan, manifest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roots[0], ".minio.sys", "format.json"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateStaged(manifest); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("validateStaged drift error = %v, want ErrIntegrity", err)
	}
	if err := Rollback(stateDir); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("rollback drift error = %v, want ErrIntegrity", err)
	}
	if _, err := os.Stat(filepath.Join(roots[0], ".openstor.sys")); !os.IsNotExist(err) {
		t.Fatal("drift rollback created target state")
	}
}
