package testutil

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"
)

const (
	windowsCleanupTimeout = 5 * time.Second
	windowsCleanupRetry   = 20 * time.Millisecond
)

// TempDir is the retrying Windows-safe counterpart to testing.T.TempDir.
//
// Freshly closed SQLite databases (and their transient -shm files) can still
// be held by a virus scanner or filter driver when the test ends. On Windows
// os.RemoveAll can then delete the file into a delete-pending state and fail
// RemoveDirectory with "The directory is not empty" even though the directory
// is already empty; an immediate retry succeeds once the external handle
// closes. t.TempDir's cleanup runs RemoveAll once and fails the test instead,
// so SQLite-backed tests use this helper.
func TempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(os.Getenv("GOTMPDIR"), tempDirPattern(t.Name()))
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	t.Cleanup(func() {
		if err := removeAllRetry(dir); err != nil {
			t.Errorf("TempDir RemoveAll cleanup: %v", err)
		}
	})
	return dir
}

func tempDirPattern(name string) string {
	var b strings.Builder
	for _, r := range name {
		if b.Len() >= 64 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("!#$%&()+,-.=@^_{}~ ", r) {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "test-*"
	}
	return b.String() + "-*"
}

func removeAllRetry(dir string) error {
	err := os.RemoveAll(dir)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	deadline := time.Now().Add(windowsCleanupTimeout)
	for {
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(windowsCleanupRetry)
		if err = os.RemoveAll(dir); err == nil {
			return nil
		}
	}
}
