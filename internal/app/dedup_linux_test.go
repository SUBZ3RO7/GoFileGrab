package app

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestDuplicateDetectionSkipsFIFO(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.js")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	saved, _, duplicate, err := saveBody(strings.NewReader("same"), path)
	if err != nil || duplicate || filepath.Base(saved) != "main-1.js" {
		t.Fatalf("got %q, %v, %v", saved, duplicate, err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("FIFO replaced")
	}
}

func TestUnreadableExistingFileFailsWithoutCreatingDuplicate(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read permission-restricted files")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "main.js")
	if err := os.WriteFile(path, []byte("same"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0600)
	saved, _, duplicate, err := saveBody(strings.NewReader("same"), path)
	if err == nil || duplicate || saved != "" {
		t.Fatal("unreadable file silently bypassed")
	}
	if len(directoryNames(t, dir)) != 1 {
		t.Fatal("failed comparison left extra files")
	}
}
