package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDifferentFilenameProcessHelper(t *testing.T) {
	out := os.Getenv("GOFILEGRAB_TEST_OUTPUT")
	if out == "" {
		t.Skip("subprocess helper")
	}
	name := os.Getenv("GOFILEGRAB_TEST_NAME")
	saved, _, _, err := saveBody(strings.NewReader("identical across processes"), filepath.Join(out, name))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(saved); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxProcessesDeduplicateDifferentFilenames(t *testing.T) {
	const count = 3
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	unlock, err := lockPublication(root)
	if err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			unlock()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	type result struct {
		output []byte
		err    error
	}
	results := make(chan result, count)
	for i := 0; i < count; i++ {
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDifferentFilenameProcessHelper$", "-test.timeout=12s")
		command.Env = append(os.Environ(), "GOFILEGRAB_TEST_OUTPUT="+dir, fmt.Sprintf("GOFILEGRAB_TEST_NAME=file-%d.js", i))
		go func() { output, err := command.CombinedOutput(); results <- result{output, err} }()
	}
	// All children must finish writing their response and wait on the parent
	// directory lock before any of them can publish, despite different names.
	deadline := time.Now().Add(8 * time.Second)
	for {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		parts := 0
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".gofilegrab-") && strings.HasSuffix(entry.Name(), ".part") {
				parts++
			} else {
				t.Fatal("child published without holding the directory lock")
			}
		}
		if parts == count {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child processes did not reach the directory lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	unlock()
	locked = false
	for i := 0; i < count; i++ {
		result := <-results
		if result.err != nil {
			t.Fatalf("child failed: %v: %s", result.err, result.output)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("different-name processes created duplicates: %v %v", entries, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil || string(got) != "identical across processes" {
		t.Fatalf("wrong saved content: %q %v", got, err)
	}
}
