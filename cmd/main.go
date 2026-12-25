// SPDX-License-Identifier: AGPL-3.0-only

package cmd

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/openstor/migrator/internal/convert"
	"github.com/openstor/migrator/internal/transaction"
)

// Version is overridden at build time through -ldflags.
var Version = "devel"

// Main runs the migrator CLI and returns the process exit code.
func Main(args []string) int {
	return Run(args, os.Stdout, os.Stderr)
}

// Run executes the CLI with explicit output streams.
func Run(args []string, out, errOut io.Writer) int {
	if len(args) <= 1 {
		printUsage(out)
		return 0
	}
	switch args[1] {
	case "--version", "-v", "version":
		fmt.Fprintf(out, "migrator %s\n", Version)
		return 0
	case "--help", "-h", "help":
		printUsage(out)
		return 0
	case "check":
		return runCheck(args[2:], out, errOut)
	case "convert":
		return runConvert(args[2:], out, errOut)
	case "verify":
		return runVerify(args[2:], out, errOut)
	case "recover":
		return runRecover(args[2:], out, errOut)
	case "rollback":
		return runRollback(args[2:], out, errOut)
	default:
		fmt.Fprintf(errOut, "migrator: unknown command %q\n", args[1])
		printUsage(errOut)
		return 1
	}
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func readSecretFile(path, envName string) (string, error) {
	if path == "" {
		return os.Getenv(envName), nil
	}
	st, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return "", fmt.Errorf("secret file %s must be a regular non-symlink file", path)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("secret file %s must not be accessible by group or others (chmod 600)", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func readMasterKey(path string) (string, error) {
	return readSecretFile(path, "OPENSTOR_MIGRATOR_MASTER_KEY")
}

func readSourceCredentials(path string) (string, error) {
	return readCredentialPair(path, "OPENSTOR_MIGRATOR_SOURCE_CREDENTIALS")
}

func readTargetRootCredentials(path string) (string, error) {
	return readCredentialPair(path, "OPENSTOR_MIGRATOR_TARGET_ROOT_CREDENTIALS")
}

func readCredentialPair(path, envName string) (string, error) {
	value, err := readSecretFile(path, envName)
	if err != nil {
		return "", err
	}
	if value == "" {
		return "", nil
	}
	parts := strings.SplitN(value, ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", errors.New("source credentials must be ACCESS_KEY:SECRET_KEY")
	}
	return value, nil
}

func runCheck(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(errOut)
	var roots stringList
	fs.Var(&roots, "source-root", "source drive root (repeat exactly four times)")
	masterKeyFile := fs.String("master-key-file", "", "file containing the local SSE-S3 master key")
	sourceCredFile := fs.String("source-credentials-file", "", "file containing source root ACCESS_KEY:SECRET_KEY")
	targetCredFile := fs.String("target-root-credentials-file", "", "file containing target root ACCESS_KEY:SECRET_KEY")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(errOut, "migrator check: unexpected arguments")
		return 1
	}
	masterKey, err := readMasterKey(*masterKeyFile)
	if err != nil {
		fmt.Fprintf(errOut, "migrator check: master key: %v\n", err)
		return 1
	}
	sourceCred, err := readSourceCredentials(*sourceCredFile)
	if err != nil {
		fmt.Fprintf(errOut, "migrator check: source credentials: %v\n", err)
		return 1
	}
	targetCred, err := readTargetRootCredentials(*targetCredFile)
	if err != nil {
		fmt.Fprintf(errOut, "migrator check: target root credentials: %v\n", err)
		return 1
	}
	plan, err := convert.Preflight(convert.Options{Roots: roots, MasterKey: masterKey, SourceCredentials: sourceCred, TargetRootCredentials: targetCred})
	if err != nil {
		fmt.Fprintf(errOut, "migrator check: BLOCKED: %v\n", err)
		return 2
	}
	fmt.Fprintf(out, "migrator check: OK deployment=%s drives=%d objects=%d system_documents=%d\n",
		plan.Manifest.DeploymentID, len(plan.Drives), plan.Manifest.Objects, plan.Manifest.SystemDocuments)
	return 0
}

func runConvert(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("convert", flag.ContinueOnError)
	fs.SetOutput(errOut)
	var roots stringList
	fs.Var(&roots, "source-root", "source drive root (repeat exactly four times)")
	stateDir := fs.String("state-dir", "", "migration state/journal directory")
	backupDir := fs.String("backup-dir", "", "mandatory source-preserving backup directory")
	masterKeyFile := fs.String("master-key-file", "", "file containing the local SSE-S3 master key")
	sourceCredFile := fs.String("source-credentials-file", "", "file containing source root ACCESS_KEY:SECRET_KEY")
	targetCredFile := fs.String("target-root-credentials-file", "", "file containing target root ACCESS_KEY:SECRET_KEY")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() != 0 || *stateDir == "" || *backupDir == "" {
		fmt.Fprintln(errOut, "migrator convert: --state-dir and --backup-dir are required")
		return 1
	}
	masterKey, err := readMasterKey(*masterKeyFile)
	if err != nil {
		fmt.Fprintf(errOut, "migrator convert: master key: %v\n", err)
		return 1
	}
	sourceCred, err := readSourceCredentials(*sourceCredFile)
	if err != nil {
		fmt.Fprintf(errOut, "migrator convert: source credentials: %v\n", err)
		return 1
	}
	targetCred, err := readTargetRootCredentials(*targetCredFile)
	if err != nil {
		fmt.Fprintf(errOut, "migrator convert: target root credentials: %v\n", err)
		return 1
	}
	manifest, err := transaction.Convert(convert.Options{Roots: roots, MasterKey: masterKey, SourceCredentials: sourceCred, TargetRootCredentials: targetCred}, *stateDir, *backupDir)
	if err != nil {
		code := 2
		if errors.Is(err, transaction.ErrIntegrity) || errors.Is(err, transaction.ErrRollbackRefused) {
			code = 3
		}
		fmt.Fprintf(errOut, "migrator convert: FAILED: %v\n", err)
		return code
	}
	fmt.Fprintf(out, "migrator convert: COMMITTED txn=%s deployment=%s objects=%d system_documents=%d\n",
		manifest.TxnID, manifest.DeploymentID, len(manifest.ObjectMeta), countSystemFiles(manifest))
	return 0
}

func countSystemFiles(manifest *transaction.Manifest) int {
	seen := make(map[string]struct{})
	if len(manifest.TargetHashes) > 0 {
		for rel := range manifest.TargetHashes[0] {
			if strings.HasPrefix(rel, ".openstor.sys/") {
				seen[rel] = struct{}{}
			}
		}
	}
	return len(seen)
}

func runVerify(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(errOut)
	var roots stringList
	fs.Var(&roots, "source-root", "source drive root (optional, repeat for all four drives)")
	stateDir := fs.String("state-dir", "", "migration state/journal directory")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *stateDir == "" {
		fmt.Fprintln(errOut, "migrator verify: --state-dir is required")
		return 1
	}
	if err := transaction.Verify(*stateDir, roots...); err != nil {
		code := 4
		if errors.Is(err, transaction.ErrIntegrity) {
			code = 3
		}
		fmt.Fprintf(errOut, "migrator verify: FAILED: %v\n", err)
		return code
	}
	fmt.Fprintln(out, "migrator verify: OK")
	return 0
}

func runRecover(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("recover", flag.ContinueOnError)
	fs.SetOutput(errOut)
	stateDir := fs.String("state-dir", "", "migration state/journal directory")
	commit := fs.Bool("commit", false, "roll forward a fully staged transaction")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *stateDir == "" {
		fmt.Fprintln(errOut, "migrator recover: --state-dir is required")
		return 1
	}
	journal, err := transaction.Recover(*stateDir, *commit)
	if err != nil {
		code := 4
		if errors.Is(err, transaction.ErrIntegrity) || errors.Is(err, transaction.ErrRollbackRefused) {
			code = 3
		}
		fmt.Fprintf(errOut, "migrator recover: FAILED: %v\n", err)
		return code
	}
	fmt.Fprintf(out, "migrator recover: state=%s\n", journal.State)
	return 0
}

func runRollback(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("rollback", flag.ContinueOnError)
	fs.SetOutput(errOut)
	stateDir := fs.String("state-dir", "", "migration state/journal directory")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *stateDir == "" {
		fmt.Fprintln(errOut, "migrator rollback: --state-dir is required")
		return 1
	}
	if err := transaction.Rollback(*stateDir); err != nil {
		code := 4
		if errors.Is(err, transaction.ErrIntegrity) || errors.Is(err, transaction.ErrRollbackRefused) {
			code = 3
		}
		fmt.Fprintf(errOut, "migrator rollback: FAILED: %v\n", err)
		return code
	}
	fmt.Fprintln(out, "migrator rollback: ROLLED_BACK")
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "OpenStor Migrator converts supported offline MinIO deployments to OpenStor OSXL 1.0.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  migrator check   --source-root PATH --source-root PATH --source-root PATH --source-root PATH [--master-key-file FILE]")
	fmt.Fprintln(w, "  migrator convert --source-root PATH ... --state-dir DIR --backup-dir DIR [--master-key-file FILE]")
	fmt.Fprintln(w, "  migrator verify  --state-dir DIR [--source-root PATH ...]")
	fmt.Fprintln(w, "  migrator recover --state-dir DIR")
	fmt.Fprintln(w, "  migrator rollback --state-dir DIR")
	fmt.Fprintln(w, "  migrator --version | --help")
}
