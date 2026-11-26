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

func TestDifferentNamesExtensionsAndPrefixesSkipIdenticalContent(t *testing.T) {
	for _, existing := range []string{"other.js", "main.css", "example-com-main.js", ".config", "report.txt"} {
		t.Run(existing, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, existing)
			if err := os.WriteFile(path, []byte("identical"), 0600); err != nil {
				t.Fatal(err)
			}
			saved, _, duplicate, err := saveBody(strings.NewReader("identical"), filepath.Join(dir, "main.js"))
			if err != nil || !duplicate || saved != path || len(directoryNames(t, dir)) != 1 {
				t.Fatalf("got %q, %v, %v; files=%v", saved, duplicate, err, directoryNames(t, dir))
			}
		})
	}
}

func TestDuplicateScanIgnoresPartialFilesAndSubdirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".gofilegrab-leftover.part"), []byte("same"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "copy.js"), []byte("same"), 0600); err != nil {
		t.Fatal(err)
	}
	saved, _, duplicate, err := saveBody(strings.NewReader("same"), filepath.Join(dir, "main.js"))
	if err != nil || duplicate || filepath.Base(saved) != "main.js" {
		t.Fatalf("got %q, %v, %v", saved, duplicate, err)
	}
	if names := directoryNames(t, dir); len(names) != 3 {
		t.Fatalf("unexpected files: %v", names)
	}
}

func TestCrossNameBatchDeduplicationWithAndWithoutPreserve(t *testing.T) {
	for _, preserve := range []bool{false, true} {
		t.Run(fmt.Sprint(preserve), func(t *testing.T) {
			client, requests := fixtureClient(t, map[string]fixture{
				"https://one.example/main.js":    {body: "same"},
				"https://two.example/copy.html":  {body: "same"},
				"https://three.example/main.js":  {body: "diff"},
				"https://four.example/other.css": {body: "diff"},
			})
			dir := t.TempDir()
			args := []string{"-u", "one.example/main.js", "-u", "two.example/copy.html", "-u", "three.example/main.js", "-u", "four.example/other.css", "-o", dir}
			first, second := "main.js", "main-1.js"
			if preserve {
				args = append(args, "-p")
				first, second = "one.example-main.js", "three.example-main.js"
			} else {
				args = append(args, "--basename")
			}
			var stdout, stderr bytes.Buffer
			if err := execute(args, strings.NewReader(""), &stdout, &stderr, client); err != nil || stderr.Len() != 0 {
				t.Fatalf("%v: %s", err, stderr.String())
			}
			wantCount := 2
			if preserve {
				wantCount = 4
			}
			if len(*requests) != 4 || len(directoryNames(t, dir)) != wantCount {
				t.Fatalf("requests=%v files=%v", *requests, directoryNames(t, dir))
			}
			wantFiles := map[string]string{first: "same", second: "diff"}
			if preserve {
				wantFiles["two.example-copy.html"] = "same"
				wantFiles["four.example-other.css"] = "diff"
			}
			for name, want := range wantFiles {
				got, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(got) != want {
					t.Fatalf("%s: %q %v", name, got, err)
				}
				if !preserve && !strings.Contains(stdout.String(), "[SKIP]  Same content as "+name) {
					t.Fatalf("missing duplicate message: %s", stdout.String())
				}
			}
		})
	}
}

func TestConcurrentIdenticalDifferentNamesKeepSingleCopy(t *testing.T) {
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
		go func(i int) {
			defer workers.Done()
			<-start
			path, _, duplicate, err := saveBody(strings.NewReader("identical payload"), filepath.Join(dir, fmt.Sprintf("file-%d.js", i)))
			results <- result{path, duplicate, err}
		}(i)
	}
	close(start)
	workers.Wait()
	close(results)
	created := 0
	winner := ""
	for result := range results {
		if result.err != nil {
			t.Fatal(result.err)
		}
		if winner == "" {
			winner = result.path
		}
		if result.path != winner {
			t.Fatalf("different duplicate paths: %s and %s", winner, result.path)
		}
		if !result.duplicate {
			created++
		}
	}
	if created != 1 || len(directoryNames(t, dir)) != 1 {
		t.Fatalf("created=%d files=%v", created, directoryNames(t, dir))
	}
	got, err := os.ReadFile(winner)
	if err != nil || string(got) != "identical payload" {
		t.Fatalf("bad saved content: %q %v", got, err)
	}
}

func TestDifferentNameDuplicateContinuesCrawl(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://example.com/":          {contentType: "text/html", body: `<script src="/first.js"></script><script src="/copy.js"></script><script src="/unique.js"></script>`},
		"https://example.com/first.js":  {body: "same"},
		"https://example.com/copy.js":   {body: "same"},
		"https://example.com/unique.js": {body: "diff"},
	})
	dir := t.TempDir()
	var stdout bytes.Buffer
	if err := execute([]string{"--crawl", "--basename", "-u", "example.com", "-e", ".js", "-o", dir}, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 4 || len(directoryNames(t, dir)) != 2 {
		t.Fatalf("requests=%v files=%v", *requests, directoryNames(t, dir))
	}
	if _, err := os.Stat(filepath.Join(dir, "copy.js")); !os.IsNotExist(err) {
		t.Fatal("different-name duplicate was saved")
	}
	if !strings.Contains(stdout.String(), "[SKIP]  Same content as first.js") || !strings.Contains(stdout.String(), "[SAVE]  unique.js") {
		t.Fatalf("wrong status: %s", stdout.String())
	}
}
