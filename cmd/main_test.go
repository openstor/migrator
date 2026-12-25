// SPDX-License-Identifier: AGPL-3.0-only
//
// OpenStor Migrator
// Copyright (C) 2026 OpenStor contributors

package cmd

import (
	"bytes"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run([]string{"migrator", "--version"}, &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, errOut.String())
	}
	if got, want := out.String(), "migrator "+Version+"\n"; got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
}

func TestHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run([]string{"migrator", "--help"}, &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "migrator check") || !strings.Contains(out.String(), "migrator convert") {
		t.Fatalf("help output = %q", out.String())
	}
}

func TestUnknownCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run([]string{"migrator", "bogus"}, &out, &errOut); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), `unknown command "bogus"`) {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestSecretFilePermissionsAndCredentials(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/secret"
	if err := os.WriteFile(p, []byte("key:value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if _, err := readSecretFile(p, ""); err == nil {
			t.Fatal("expected loose secret file permissions rejection")
		}
	}
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := readSecretFile(p, "")
	if err != nil || v != "key:value" {
		t.Fatalf("read secret = %q err=%v", v, err)
	}
	creds := dir + "/creds"
	if err := os.WriteFile(creds, []byte("user:pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := readSourceCredentials(creds); err != nil || got != "user:pass" {
		t.Fatalf("read credentials = %q err=%v", got, err)
	}
	if err := os.WriteFile(creds, []byte("incomplete\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSourceCredentials(creds); err == nil {
		t.Fatal("expected invalid credentials pair rejection")
	}
}
