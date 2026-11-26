package app

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDuplicateContentSkipsOriginalAndNumberedNames(t *testing.T) {
	for _, tc := range []struct {
		name          string
		existing      map[string]string
		content, want string
	}{
		{"original", map[string]string{"main.js": "same"}, "same", "main.js"},
		{"numbered beyond gap", map[string]string{"main.js": "first", "main-3.js": "same"}, "same", "main-3.js"},
		{"empty content", map[string]string{"main.js": ""}, "", "main.js"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range tc.existing {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			saved, n, duplicate, err := saveBody(strings.NewReader(tc.content), filepath.Join(dir, "main.js"))
			if err != nil || !duplicate || filepath.Base(saved) != tc.want || n != int64(len(tc.content)) {
				t.Fatalf("got %q, %d, %v, %v", saved, n, duplicate, err)
			}
			if len(directoryNames(t, dir)) != len(tc.existing) {
				t.Fatal("duplicate created an extra file")
			}
			for name, want := range tc.existing {
				got, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(got) != want {
					t.Fatal("existing content changed")
				}
			}
		})
	}
}

func TestSameSizeDifferentContentGetsNumbered(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.js")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	saved, n, duplicate, err := saveBody(strings.NewReader("other"), path)
	if err != nil || duplicate || filepath.Base(saved) != "main-1.js" || n != 5 {
		t.Fatalf("got %q, %d, %v, %v", saved, n, duplicate, err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "first" {
		t.Fatal("original changed")
	}
	got, _ = os.ReadFile(saved)
	if string(got) != "other" {
		t.Fatal("new content missing")
	}
}

func TestDuplicateComparisonIncludesDifferentFilenameFamilies(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"other.js", "main.css", "example-com-main.js", "main-01.js"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("same"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	saved, _, duplicate, err := saveBody(strings.NewReader("same"), filepath.Join(dir, "main.js"))
	if err != nil || !duplicate || filepath.Base(saved) == "main.js" || len(directoryNames(t, dir)) != 4 {
		t.Fatalf("got %q, %v, %v", saved, duplicate, err)
	}
}

func TestBatchSkipsDuplicateAndNumbersDifferentContent(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://one.example/main.js":   {body: "same"},
		"https://two.example/main.js":   {body: "same"},
		"https://three.example/main.js": {body: "diff"},
	})
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	err := execute([]string{"--basename", "-u", "one.example/main.js", "-u", "two.example/main.js", "-u", "three.example/main.js", "-o", dir}, strings.NewReader(""), &stdout, &stderr, client)
	if err != nil || stderr.Len() != 0 {
		t.Fatalf("batch failed: %v %s", err, stderr.String())
	}
	if len(*requests) != 3 || len(directoryNames(t, dir)) != 2 {
		t.Fatal("wrong request count or duplicate saved")
	}
	if !strings.Contains(stdout.String(), "[SKIP]  Same content as main.js") || !strings.Contains(stdout.String(), "[SAVE]  main-1.js") {
		t.Fatalf("wrong status: %s", stdout.String())
	}
	for name, want := range map[string]string{"main.js": "same", "main-1.js": "diff"} {
		got, _ := os.ReadFile(filepath.Join(dir, name))
		if string(got) != want {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestDuplicateHTMLStillDiscoversRelativeLinks(t *testing.T) {
	const page = `<script src="script.js"></script>`
	for _, preserve := range []bool{false, true} {
		t.Run(fmt.Sprint(preserve), func(t *testing.T) {
			client, requests := fixtureClient(t, map[string]fixture{
				"https://example.com/":             {contentType: "text/html", body: `<a href="/a/index.html">a</a><a href="/b/other.html">b</a>`},
				"https://example.com/a/index.html": {contentType: "text/html", body: page},
				"https://example.com/b/other.html": {contentType: "text/html", body: page},
				"https://example.com/a/script.js":  {body: "first"},
				"https://example.com/b/script.js":  {body: "other"},
			})
			dir := t.TempDir()
			// With --basename, a/index.html collides with the root index.html and both
			// script.js files collide. Source-aware names keep the paths apart.
			skipped, numbered := "index-1.html", "script-1.js"
			args := []string{"--crawl", "-u", "example.com", "-e", ".html,.js", "-o", dir}
			if preserve {
				skipped, numbered = "example.com-a-index.html", "example.com-b-script.js"
				args = append(args, "-p")
			} else {
				args = append(args, "--basename")
			}
			var stdout bytes.Buffer
			if err := execute(args, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
				t.Fatal(err)
			}
			wantCount := 4
			if preserve {
				wantCount = 5
			}
			if len(*requests) != 5 || len(directoryNames(t, dir)) != wantCount {
				t.Fatalf("lost discovery or saved duplicate: requests=%v files=%v", *requests, directoryNames(t, dir))
			}
			if (!preserve && !strings.Contains(stdout.String(), "[SKIP]  Same content as "+skipped)) || !strings.Contains(stdout.String(), "[SAVE]  "+numbered) {
				t.Fatalf("wrong status: %s", stdout.String())
			}
		})
	}
}

func TestDuplicateDetectionDoesNotFollowSymlinks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "outside.js")
	if err := os.WriteFile(target, []byte("same"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "main.js")
	if err := os.Symlink(target, path); err != nil {
		t.Skip("symlinks unavailable")
	}
	saved, _, duplicate, err := saveBody(strings.NewReader("same"), path)
	if err != nil || duplicate || filepath.Base(saved) != "main-1.js" {
		t.Fatalf("got %q, %v, %v", saved, duplicate, err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "same" {
		t.Fatal("symlink target changed")
	}
}

func TestDuplicateDetectionHandlesFilesystemCaseRules(t *testing.T) {
	for _, content := range []string{"same", "diff"} {
		t.Run(content, func(t *testing.T) {
			dir := t.TempDir()
			upper := filepath.Join(dir, "Main.JS")
			if err := os.WriteFile(upper, []byte("same"), 0600); err != nil {
				t.Fatal(err)
			}
			lower := filepath.Join(dir, "main.js")
			_, err := os.Lstat(lower)
			insensitive := err == nil
			saved, _, duplicate, err := saveBody(strings.NewReader(content), lower)
			if err != nil {
				t.Fatal(err)
			}
			if content == "same" {
				if !duplicate || filepath.Base(saved) != "Main.JS" {
					t.Fatalf("duplicate missed: %q %v", saved, duplicate)
				}
			} else if insensitive {
				if duplicate || filepath.Base(saved) != "main-1.js" {
					t.Fatalf("case-insensitive collision missed: %q %v", saved, duplicate)
				}
			} else if duplicate || saved != lower {
				t.Fatalf("case-sensitive names conflated: %q %v", saved, duplicate)
			}
		})
	}
}

func TestConcurrentIdenticalSavesKeepSingleCopy(t *testing.T) {
	const count = 12
	dir := t.TempDir()
	type result struct {
		path      string
		duplicate bool
		err       error
	}
	results := make(chan result, count)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := 0; i < count; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			path, _, duplicate, err := saveBody(strings.NewReader("identical payload"), filepath.Join(dir, "main.js"))
			results <- result{path, duplicate, err}
		}()
	}
	close(start)
	workers.Wait()
	close(results)
	created := 0
	for result := range results {
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.path != filepath.Join(dir, "main.js") {
			t.Fatalf("duplicate was numbered: %s", result.path)
		}
		if !result.duplicate {
			created++
		}
	}
	if created != 1 || len(directoryNames(t, dir)) != 1 {
		t.Fatalf("created %d copies: %v", created, directoryNames(t, dir))
	}
	got, _ := os.ReadFile(filepath.Join(dir, "main.js"))
	if string(got) != "identical payload" {
		t.Fatal("saved content changed")
	}
}
