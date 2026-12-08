package samplearchive

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoadOrCreateSaltDanglingSymlinkReturnsError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 创建 symlink 需要额外权限")
	}

	root := t.TempDir()
	archiveRoot := filepath.Join(root, "training-samples-v2")
	saltPath := SaltPath(archiveRoot)
	if err := os.Symlink(filepath.Join(root, "missing-target"), saltPath); err != nil {
		t.Fatal(err)
	}

	_, err := LoadOrCreateSalt(archiveRoot)
	if err == nil {
		t.Fatal("expected dangling symlink salt path to fail")
	}
	if !strings.Contains(err.Error(), saltPath) {
		t.Fatalf("error %q does not include salt path %q", err, saltPath)
	}
}

func TestLoadOrCreateSaltErrorIncludesSaltPathWhenParentCannotBeCreated(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	archiveRoot := filepath.Join(blocker, "training-samples-v2")
	saltPath := SaltPath(archiveRoot)

	_, err := LoadOrCreateSalt(archiveRoot)
	if err == nil {
		t.Fatal("expected salt creation to fail")
	}
	if got := err.Error(); !strings.Contains(got, saltPath) {
		t.Fatalf("error %q does not include salt path %q", got, saltPath)
	}
}
