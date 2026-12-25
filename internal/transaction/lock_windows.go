// SPDX-License-Identifier: AGPL-3.0-only

//go:build windows

package transaction

import (
	"fmt"
	"os"
)

type stateLock struct{ path string }

func acquireStateLock(path string) (*stateLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("state directory is locked: %w", err)
	}
	_ = f.Close()
	return &stateLock{path: path}, nil
}

func (l *stateLock) close() error {
	if l == nil || l.path == "" {
		return nil
	}
	err := os.Remove(l.path)
	l.path = ""
	return err
}
