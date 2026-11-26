package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func sortedLinks(links []string) []string {
	sort.Strings(links)
	return links
}

func TestExtractLinksFindsMoreAttributes(t *testing.T) {
	page := mustURL(t, "https://example.com/dir/")
	markup := `<img src="a.png" srcset="small.png 480w, big.png 2x">
<video poster="poster.jpg"></video>
<img data-src="lazy.png" data-srcset="l1.png 1x, l2.png 2x">
<meta http-equiv="Refresh" content="5; url=/next.html">
<meta name="description" content="url=/ignored.html">`
	links, err := extractLinks([]byte(markup), page, crawlScope{seed: page}, nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range links {
		got = append(got, l.String())
	}
	want := []string{
		"https://example.com/dir/a.png", "https://example.com/dir/small.png", "https://example.com/dir/big.png",
		"https://example.com/dir/poster.jpg", "https://example.com/dir/lazy.png",
		"https://example.com/dir/l1.png", "https://example.com/dir/l2.png", "https://example.com/next.html",
	}
	if !reflect.DeepEqual(sortedLinks(got), sortedLinks(want)) {
		t.Fatalf("got %v\nwant %v", sortedLinks(got), sortedLinks(want))
	}
}

func TestExtractCSSLinks(t *testing.T) {
	page := mustURL(t, "https://example.com/css/site.css")
	css := `@import "theme.css"; @import url('other.css');
body{background:url(../img/bg.png)} @font-face{src:url("fonts/a.woff2") format("woff2"), URL( 'fonts/b.woff' )}
.x{background:url(data:image/png;base64,AAAA)} .y{background:url(https://evil.example.org/x.png)}`
	links, err := extractCSSLinks([]byte(css), page, crawlScope{seed: page}, nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range links {
		got = append(got, l.String())
	}
	want := []string{
		"https://example.com/css/theme.css", "https://example.com/css/other.css", "https://example.com/img/bg.png",
		"https://example.com/css/fonts/a.woff2", "https://example.com/css/fonts/b.woff",
	}
	if !reflect.DeepEqual(sortedLinks(got), sortedLinks(want)) {
		t.Fatalf("got %v\nwant %v", sortedLinks(got), sortedLinks(want))
	}
}

func TestCrawlFindsFontsThroughStylesheet(t *testing.T) {
	client, _ := fixtureClient(t, map[string]fixture{
		"https://example.com/":        {contentType: "text/html", body: `<link rel="stylesheet" href="/s.css">`},
		"https://example.com/s.css":   {contentType: "text/css", body: `@font-face{src:url(/f.woff2)}`},
		"https://example.com/f.woff2": {body: "font"},
	})
	dir := t.TempDir()
	// The stylesheet is read for discovery but not saved, because -e excludes it.
	args := []string{"--crawl", "--basename", "-u", "example.com", "-e", ".woff2", "-o", dir}
	if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if got := directoryNames(t, dir); !reflect.DeepEqual(got, []string{"f.woff2"}) {
		t.Fatalf("files = %v", got)
	}
}

func TestExcludedStylesheetIsNotRequested(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://example.com/":     {contentType: "text/html", body: `<link href="/s.css"><script src="/a.js"></script>`},
		"https://example.com/a.js": {body: "x"},
	})
	args := []string{"--crawl", "-u", "example.com", "-ex", ".css", "-o", t.TempDir()}
	if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	for _, r := range *requests {
		if strings.HasSuffix(r, ".css") {
			t.Fatalf("requested excluded stylesheet: %v", *requests)
		}
	}
}

func TestSitemapAddsPages(t *testing.T) {
	pages := map[string]fixture{
		"https://example.com/":               {contentType: "text/html", body: "<p>home</p>"},
		"https://example.com/sitemap.xml":    {contentType: "application/xml", body: `<sitemapindex><sitemap><loc>https://example.com/more.xml</loc></sitemap><sitemap><loc>https://other.example/x.xml</loc></sitemap></sitemapindex>`},
		"https://example.com/more.xml":       {contentType: "application/xml", body: `<urlset><url><loc>https://example.com/deep/page.html</loc></url><url><loc>https://other.example/no.html</loc></url><url><loc>https://example.com/doc.pdf</loc></url></urlset>`},
		"https://example.com/deep/page.html": {contentType: "text/html", body: "<p>deep</p>"},
		"https://example.com/doc.pdf":        {body: "pdf"},
	}
	client, _ := fixtureClient(t, pages)
	dir := t.TempDir()
	args := []string{"--crawl", "--basename", "--sitemap", "-u", "example.com", "-o", dir}
	if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	want := []string{"doc.pdf", "index.html", "page.html"}
	if got := directoryNames(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
}

func TestMissingSitemapIsNotAFailure(t *testing.T) {
	client, _ := fixtureClient(t, map[string]fixture{
		"https://example.com/":            {contentType: "text/html", body: "<p>home</p>"},
		"https://example.com/sitemap.xml": {status: 404},
	})
	var stderr bytes.Buffer
	args := []string{"--crawl", "--sitemap", "-u", "example.com", "-o", t.TempDir(), "--no-progress"}
	if err := execute(args, strings.NewReader(""), io.Discard, &stderr, client); err != nil {
		t.Fatalf("missing sitemap failed the run: %v", err)
	}
	if !strings.Contains(stderr.String(), "No readable sitemap") {
		t.Fatalf("no note printed: %q", stderr.String())
	}
}

func TestSitemapRequiresCrawl(t *testing.T) {
	if _, err := parseOptions([]string{"--sitemap", "-u", "example.com"}, io.Discard); err == nil {
		t.Fatal("--sitemap accepted without --crawl")
	}
}

func readCSV(t *testing.T, path string) [][]string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	rows, err := csv.NewReader(file).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestManifestCSVRecordsSavedDuplicateAndFailed(t *testing.T) {
	client, _ := fixtureClient(t, map[string]fixture{
		"https://example.com/a.js":    {body: "same"},
		"https://example.com/b.js":    {body: "same"},
		"https://example.com/old":     {status: 301, location: "https://example.com/new.js"},
		"https://example.com/new.js":  {body: "other"},
		"https://example.com/gone.js": {status: 404},
	})
	dir, manifestPath := t.TempDir(), filepath.Join(t.TempDir(), "m.csv")
	args := []string{"--basename", "-o", dir, "--manifest", manifestPath, "-u", "example.com/a.js", "-u", "example.com/b.js", "-u", "example.com/old", "-u", "example.com/gone.js"}
	if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err == nil {
		t.Fatal("expected the 404 to fail the run")
	}
	rows := readCSV(t, manifestPath)
	if len(rows) != 5 || rows[0][0] != "url" {
		t.Fatalf("rows = %v", rows)
	}
	sum := sha256.Sum256([]byte("same"))
	if rows[1][2] != "a.js" || rows[1][5] != "saved" || rows[1][3] != "4" || rows[1][4] != hex.EncodeToString(sum[:]) {
		t.Errorf("saved row = %v", rows[1])
	}
	if rows[2][2] != "a.js" || rows[2][5] != "duplicate" || rows[2][4] != rows[1][4] {
		t.Errorf("duplicate row = %v", rows[2])
	}
	if rows[3][1] != "https://example.com/new.js" || rows[3][5] != "saved" {
		t.Errorf("redirect row = %v", rows[3])
	}
	if rows[4][5] != "failed" || !strings.Contains(rows[4][6], "404") || rows[4][2] != "" {
		t.Errorf("failed row = %v", rows[4])
	}
}

func TestManifestJSONLAppendsAndCrawlRecords(t *testing.T) {
	pages := map[string]fixture{
		"https://example.com/":     {contentType: "text/html", body: `<a href="/a.js">a</a>`},
		"https://example.com/a.js": {body: "x"},
	}
	manifestPath := filepath.Join(t.TempDir(), "m.jsonl")
	for run := 0; run < 2; run++ {
		client, _ := fixtureClient(t, pages)
		args := []string{"--crawl", "-u", "example.com", "-o", t.TempDir(), "--manifest", manifestPath}
		if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(manifestPath)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 2 runs x 2 rows, got %d lines: %s", len(lines), data)
	}
	var entry manifestEntry
	if err := json.Unmarshal([]byte(lines[1]), &entry); err != nil || entry.URL != "https://example.com/a.js" || entry.Status != "saved" || entry.Size != 1 {
		t.Fatalf("entry = %+v (%v)", entry, err)
	}
}

func TestManifestCSVAppendKeepsOneHeaderAndEscapesFormulas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.csv")
	for i := 0; i < 2; i++ {
		m, err := openManifest(path)
		if err != nil {
			t.Fatal(err)
		}
		m.add(manifestEntry{URL: "https://example.com/a", File: "=cmd", Status: "saved"})
		if err := m.close(); err != nil {
			t.Fatal(err)
		}
	}
	rows := readCSV(t, path)
	if len(rows) != 3 || rows[0][0] != "url" || rows[1][2] != "'=cmd" {
		t.Fatalf("rows = %v", rows)
	}
}

func TestManifestRejectedWithPreview(t *testing.T) {
	if _, err := parseOptions([]string{"-name", "--manifest", "m.csv", "-u", "example.com/a.js"}, io.Discard); err == nil {
		t.Fatal("--manifest accepted with -name")
	}
	if _, err := openManifest(t.TempDir()); err == nil {
		t.Fatal("opened a directory as a manifest")
	}
}

func TestManifestCloseFailureFailsRun(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "manifest-*.csv")
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	result := finishManifest(&manifest{file: file}, &stderr, nil)
	if !errors.Is(result, errManifestWrite) || !strings.Contains(stderr.String(), errManifestWrite.Error()) {
		t.Fatalf("result = %v, stderr = %q", result, stderr.String())
	}
}
