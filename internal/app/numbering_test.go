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

func TestCrawlNumbersCollisionsInBothNamingModes(t *testing.T) {
	for _, preserve := range []bool{false, true} {
		t.Run(fmt.Sprint(preserve), func(t *testing.T) {
			client, requests := fixtureClient(t, map[string]fixture{
				"https://example.com/":            {contentType: "text/html", body: `<script src="/main.js?v=1"></script><script src="/main.js?v=2"></script><script src="/main.js?v=3"></script>`},
				"https://example.com/main.js?v=1": {body: "first"},
				"https://example.com/main.js?v=2": {body: "second"},
				"https://example.com/main.js?v=3": {body: "third"},
			})
			output := t.TempDir()
			prefix := ""
			args := []string{"--crawl", "-u", "example.com", "-e", ".js", "-o", output}
			if preserve {
				prefix = "example.com-"
				args = append(args, "-p")
			} else {
				args = append(args, "--basename")
			}
			// Include a previous download and an already numbered filename.
			for _, name := range []string{prefix + "main.js", prefix + "main-1.js"} {
				if err := os.WriteFile(filepath.Join(output, name), []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var stdout, stderr bytes.Buffer
			if err := execute(args, strings.NewReader(""), &stdout, &stderr, client); err != nil {
				t.Fatal(err)
			}
			wantFiles := map[string]string{
				prefix + "main.js": "existing", prefix + "main-1.js": "existing",
				prefix + "main-2.js": "first", prefix + "main-3.js": "second", prefix + "main-4.js": "third",
			}
			lastName := prefix + "main-4.js"
			if preserve {
				delete(wantFiles, prefix+"main-2.js")
				delete(wantFiles, prefix+"main-3.js")
				delete(wantFiles, prefix+"main-4.js")
				for version, body := range map[string]string{"1": "first", "2": "second", "3": "third"} {
					name, err := filenameFor(mustURL(t, "https://example.com/main.js?v="+version), true)
					if err != nil {
						t.Fatal(err)
					}
					wantFiles[name] = body
					if version == "3" {
						lastName = name
					}
				}
			}
			for name, want := range wantFiles {
				got, err := os.ReadFile(filepath.Join(output, name))
				if err != nil || string(got) != want {
					t.Errorf("%s: %q %v", name, got, err)
				}
			}
			if len(*requests) != 4 {
				t.Fatalf("redownloaded or skipped a URL: %v", *requests)
			}
			if !strings.Contains(stdout.String(), "[SAVE]  "+lastName) {
				t.Fatalf("wrong saved filename in output: %s", stdout.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("successful numbering reported errors: %s", stderr.String())
			}
			if len(directoryNames(t, output)) != 5 {
				t.Fatal("temporary download file left behind")
			}
		})
	}
}

func TestNumberingPreservesExtensionsAndUsesFirstFreeName(t *testing.T) {
	for _, tc := range []struct{ original, first, second string }{
		{"main.min.js", "main.min-1.js", "main.min-2.js"},
		{"archive.tar.gz", "archive.tar-1.gz", "archive.tar-2.gz"},
		{"download", "download-1", "download-2"},
		{".config", ".config-1", ".config-2"},
		{strings.Repeat("a", 237) + ".js", strings.Repeat("a", 237) + "-1.js", strings.Repeat("a", 237) + "-2.js"},
	} {
		t.Run(tc.original[:min(len(tc.original), 20)], func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{tc.original, tc.second} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			saved, n, _, err := saveBody(strings.NewReader("new"), filepath.Join(dir, tc.original))
			if err != nil || saved != filepath.Join(dir, tc.first) || n != 3 {
				t.Fatalf("got %q, %d, %v", saved, n, err)
			}
			got, err := os.ReadFile(saved)
			if err != nil || string(got) != "new" {
				t.Fatalf("bad saved content: %q %v", got, err)
			}
		})
	}
}

func TestNumberingSkipsExistingDirectories(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"main.js", "main-1.js"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	saved, _, _, err := saveBody(strings.NewReader("new"), filepath.Join(dir, "main.js"))
	if err != nil || saved != filepath.Join(dir, "main-2.js") {
		t.Fatalf("got %q %v", saved, err)
	}
	for _, name := range []string{"main.js", "main-1.js"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !info.IsDir() {
			t.Fatal("existing directory was replaced")
		}
	}
}

func TestNumberingSkipsBrokenSymlinks(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "main.js")
	if err := os.WriteFile(destination, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "main-1.js")
	missing := filepath.Join(dir, "missing.js")
	if err := os.Symlink(missing, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	saved, _, _, err := saveBody(strings.NewReader("new"), destination)
	if err != nil || saved != filepath.Join(dir, "main-2.js") {
		t.Fatalf("got %q %v", saved, err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("symlink target was created")
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("broken symlink replaced")
	}
}

func TestFailedCollidingDownloadLeavesNoNumberedOrPartialFile(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "main.js")
	if err := os.WriteFile(destination, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	client := responseClient(200, io.NopCloser(&truncatedReader{}))
	saved, _, _, err := download(client, mustURL(t, "https://example.com/main.js"), destination)
	if err == nil || saved != "" {
		t.Fatal("truncated download reported success")
	}
	if names := directoryNames(t, dir); len(names) != 1 || names[0] != "main.js" {
		t.Fatalf("failed download left files: %v", names)
	}
	got, _ := os.ReadFile(destination)
	if string(got) != "existing" {
		t.Fatal("original file changed")
	}
}

func TestConcurrentSavesHaveDistinctNamesAndContents(t *testing.T) {
	const count = 12
	dir := t.TempDir()
	destination := filepath.Join(dir, "main.js")
	type result struct {
		path, body string
		err        error
	}
	results := make(chan result, count)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := 0; i < count; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			<-start
			body := fmt.Sprintf("payload-%d", i)
			path, _, _, err := saveBody(strings.NewReader(body), destination)
			results <- result{path, body, err}
		}(i)
	}
	close(start)
	workers.Wait()
	close(results)
	seen := make(map[string]bool)
	for result := range results {
		if result.err != nil {
			t.Fatal(result.err)
		}
		if seen[result.path] {
			t.Fatalf("same name used twice: %s", result.path)
		}
		seen[result.path] = true
		got, err := os.ReadFile(result.path)
		if err != nil || string(got) != result.body {
			t.Errorf("content overwritten: %q %v", got, err)
		}
	}
	if len(directoryNames(t, dir)) != count {
		t.Fatal("files were lost or temporary files left behind")
	}
}
