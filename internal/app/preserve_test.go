package app

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultQueryURLsKeepSeparateFilesAndManifestRows(t *testing.T) {
	client, _ := fixtureClient(t, map[string]fixture{
		"https://example.com/app.js?token=one": {body: "same"},
		"https://example.com/app.js?token=two": {body: "same"},
	})
	dir := t.TempDir()
	manifestPath := filepath.Join(t.TempDir(), "sources.csv")
	args := []string{"-o", dir, "--manifest", manifestPath,
		"-u", "example.com/app.js?token=one", "-u", "example.com/app.js?token=two"}
	if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	files := directoryNames(t, dir)
	if len(files) != 2 || files[0] == files[1] {
		t.Fatalf("query URLs lost their separate names: %v", files)
	}
	for _, name := range files {
		if strings.Contains(name, "token") || strings.Contains(name, "one") || strings.Contains(name, "two") {
			t.Fatalf("query value leaked into filename: %q", name)
		}
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(body) != "same" {
			t.Fatalf("%q: %q, %v", name, body, err)
		}
	}
	rows := readCSV(t, manifestPath)
	if len(rows) != 3 || rows[1][5] != "saved" || rows[2][5] != "saved" || rows[1][2] == rows[2][2] {
		t.Fatalf("manifest did not retain both URL mappings: %v", rows)
	}
}

func TestPreservedURLsCanOptIntoGlobalDedup(t *testing.T) {
	client, _ := fixtureClient(t, map[string]fixture{
		"https://one.example/app.js": {body: "same"},
		"https://two.example/app.js": {body: "same"},
	})
	dir := t.TempDir()
	args := []string{"-p", "--dedup=all", "-o", dir, "-u", "one.example/app.js", "-u", "two.example/app.js"}
	if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if names := directoryNames(t, dir); len(names) != 1 || names[0] != "one.example-app.js" {
		t.Fatalf("global duplicate mode saved: %v", names)
	}
}

func TestPreserveHostnameInDownloadAndCrawl(t *testing.T) {
	pages := map[string]fixture{
		"https://cdn.example.com/":      {contentType: "text/html", body: `<a href="/a.js">a</a><link href="/s.css">`},
		"https://cdn.example.com/a.js":  {body: "x"},
		"https://cdn.example.com/s.css": {contentType: "text/css", body: "body{}"},
	}
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"direct default", []string{"-u", "cdn.example.com/a.js"}, []string{"cdn.example.com-a.js"}},
		{"crawl default", []string{"--crawl", "-u", "cdn.example.com"}, []string{"cdn.example.com-a.js", "cdn.example.com-index.html", "cdn.example.com-s.css"}},
		{"explicit -p", []string{"-p", "-u", "cdn.example.com/a.js"}, []string{"cdn.example.com-a.js"}},
		{"crawl after other flags", []string{"--crawl", "-e", ".js", "-p", "--manifest", t.TempDir() + "/m.csv", "-u", "cdn.example.com"}, []string{"cdn.example.com-a.js"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := fixtureClient(t, pages)
			dir := t.TempDir()
			args := append([]string{"-o", dir}, tc.args...)
			if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
				t.Fatal(err)
			}
			if got := directoryNames(t, dir); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("files = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNumberingIgnoresDotsInHostnamePrefix(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"example.com-api-data", "example.com-api-data-1"},
		{"example.com-app.js", "example.com-app-1.js"},
		{".config", ".config-1"},
		{"main.js", "main-1.js"},
	} {
		got, err := numberedPath(tc.name, 1)
		if err != nil || got != tc.want {
			t.Errorf("numberedPath(%q) = %q, %v; want %q", tc.name, got, err, tc.want)
		}
		if number, ok := familyNumber(tc.name, tc.want); !ok || number != 1 {
			t.Errorf("familyNumber(%q, %q) = %d, %v", tc.name, tc.want, number, ok)
		}
	}
}

func TestOptionsAfterPositionalURLs(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		urls     []string
		preserve bool
	}{
		{[]string{"https://example.com/a.js", "-p"}, []string{"https://example.com/a.js"}, true},
		{[]string{"a.example/x.js", "-p", "b.example/y.js", "-o", "out"}, []string{"a.example/x.js", "b.example/y.js"}, true},
		{[]string{"-p", "a.example/x.js"}, []string{"a.example/x.js"}, true},
		{[]string{"-", "-p"}, []string{"-"}, true},
		{[]string{"a.example/x.js", "--", "-p"}, []string{"a.example/x.js", "-p"}, false},
	} {
		o, err := parseOptions(tc.args, io.Discard)
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if !reflect.DeepEqual([]string(o.urls), tc.urls) || o.preserve != tc.preserve {
			t.Errorf("%v: urls=%v preserve=%v", tc.args, o.urls, o.preserve)
		}
	}
	if _, err := parseOptions([]string{"a.example/x.js", "--bogus"}, io.Discard); err == nil {
		t.Error("unknown option after a URL was accepted")
	}
}
