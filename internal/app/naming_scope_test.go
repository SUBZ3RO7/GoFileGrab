package app

import (
	"bytes"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBuildName(t *testing.T) {
	tests := []struct {
		name        string
		raw         string
		opts        nameOptions
		disposition string
		contentType string
		want        string
	}{
		{"keep path", "https://example.com/assets/js/app.js?v=1", nameOptions{keepPath: true}, "", "", "assets-js-app.js"},
		{"keep path with host", "https://cdn.example.com/assets/js/app.js", nameOptions{preserve: true, keepPath: true}, "", "", "cdn.example.com-assets-js-app.js"},
		{"preserve includes path", "https://app.example.com/static/js/vendor/osinfo.js", nameOptions{preserve: true}, "", "", "app.example.com-static-js-vendor-osinfo.js"},
		{"preserve extensionless", "https://example.com/api/data", nameOptions{preserve: true}, "", "", "example.com-api-data"},
		{"directory tree", "https://cdn.example.com/assets/js/app.js", nameOptions{preserve: true, directories: true}, "", "", filepath.Join("cdn.example.com", "assets", "js", "app.js")},
		{"directory query", "https://cdn.example.com/assets/main.123.js?version=2", nameOptions{preserve: true, directories: true}, "", "", filepath.Join("cdn.example.com", "assets", "main.123-qd99d8af6a581.js")},
		{"directory disposition", "https://example.com/get.php", nameOptions{preserve: true, directories: true}, `attachment; filename="report.pdf"`, "", filepath.Join("example.com", "report.pdf")},
		{"directory root page", "https://example.com/", nameOptions{preserve: true, directories: true}, "", "text/html", filepath.Join("example.com", "index.html")},
		{"directory unsafe segments", "https://example.com/%2e%2e/%2Ffoo/con.txt", nameOptions{preserve: true, directories: true}, "", "", filepath.Join("example.com", "_", "-foo", "_con.txt")},
		{"directory port", "https://example.com:8443/assets/app.js", nameOptions{preserve: true, directories: true}, "", "", filepath.Join("example.com-8443", "assets", "app.js")},
		{"keep path skips dot segments", "https://example.com/a/../b/./app.js", nameOptions{keepPath: true}, "", "", "a-b-app.js"},
		{"keep path root", "https://example.com/", nameOptions{keepPath: true}, "", "", "download"},
		{"keep path directory page", "https://example.com/docs/", nameOptions{keepPath: true}, "", "text/html", "docs-index.html"},
		{"root page is index.html", "https://example.com/", nameOptions{}, "", "text/html; charset=utf-8", "index.html"},
		{"extensionless page gets .html", "https://example.com/about", nameOptions{}, "", "text/html", "about.html"},
		{"existing extension kept", "https://example.com/about.php", nameOptions{}, "", "text/html", "about.php"},
		{"unknown type adds nothing", "https://example.com/data", nameOptions{}, "", "application/octet-stream", "data"},
		{"plain text adds nothing", "https://example.com/README", nameOptions{}, "", "text/plain", "README"},
		{"fallback name gets type extension", "https://example.com/", nameOptions{}, "", "application/pdf", "download.pdf"},
		{"disposition overrides name", "https://example.com/get.php?id=3", nameOptions{}, `attachment; filename="report 2024.pdf"`, "application/pdf", "report-2024.pdf"},
		{"disposition path stripped", "https://example.com/get", nameOptions{}, `attachment; filename="../../etc/passwd"`, "", "passwd"},
		{"disposition windows path stripped", "https://example.com/get", nameOptions{}, `attachment; filename="C:\\temp\\x.zip"`, "", "x.zip"},
		{"disposition junk ignored", "https://example.com/a.js", nameOptions{}, `attachment; filename=".."`, "", "a.js"},
		{"disposition with host", "https://example.com/get", nameOptions{preserve: true}, `attachment; filename="a.zip"`, "", "example.com-a.zip"},
		{"reserved device name", "https://example.com/con.txt", nameOptions{}, "", "", "_con.txt"},
		{"reserved without extension", "https://example.com/NUL", nameOptions{}, "", "", "_NUL"},
		{"reserved harmless with host", "https://example.com/con.txt", nameOptions{preserve: true}, "", "", "example.com-con.txt"},
		{"trailing dot", "https://example.com/file.", nameOptions{}, "", "", "file"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildName(mustURL(t, tc.raw), tc.opts, tc.disposition, tc.contentType)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestDirectoryModeShortensEachLongComponent(t *testing.T) {
	long := strings.Repeat("a", 300)
	name, err := buildName(mustURL(t, "https://example.com/"+long+"/app.js"), nameOptions{preserve: true, directories: true}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(name, string(filepath.Separator))
	if len(parts) != 3 || parts[0] != "example.com" || len(parts[1]) != 240 || parts[2] != "app.js" {
		t.Fatalf("invalid shortened path: %q", name)
	}
	other, err := buildName(mustURL(t, "https://example.com/"+strings.Repeat("b", 300)+"/app.js"), nameOptions{preserve: true, directories: true}, "", "")
	if err != nil || name == other {
		t.Fatalf("long paths collided: %q, %q, %v", name, other, err)
	}
}

func TestKeepPathShortensLongNames(t *testing.T) {
	long := "https://example.com/" + strings.Repeat("dir/", 80) + "app.js"
	first, err := buildName(mustURL(t, long), nameOptions{keepPath: true}, "", "")
	if err != nil || len(first) != 240 || !strings.HasSuffix(first, "app.js") {
		t.Fatalf("got %q (%d), %v", first, len(first), err)
	}
	other, _ := buildName(mustURL(t, strings.Replace(long, "dir/", "dix/", 1)), nameOptions{keepPath: true}, "", "")
	if first == other {
		t.Fatal("different long URLs produced the same shortened name")
	}
	if _, err := buildName(mustURL(t, long), nameOptions{}, "", ""); err != nil {
		t.Fatalf("plain name should only use the basename: %v", err)
	}
}

func TestDirectDownloadUsesResponseHeaders(t *testing.T) {
	client, _ := fixtureClient(t, map[string]fixture{
		"https://example.com/get.php?id=3": {contentType: "application/pdf", disposition: `attachment; filename="report.pdf"`, body: "pdf"},
		"https://example.com/":             {contentType: "text/html", body: "<p>home</p>"},
	})
	dir := t.TempDir()
	var stdout bytes.Buffer
	args := []string{"--basename", "-o", dir, "-u", "example.com/get.php?id=3", "-u", "example.com/"}
	if err := execute(args, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if got, want := directoryNames(t, dir), []string{"index.html", "report.pdf"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
}

func TestPreviewShowsKeepPathName(t *testing.T) {
	var stdout bytes.Buffer
	args := []string{"-name", "--keep-path", "-p", "-u", "example.com/assets/js/app.js"}
	if err := execute(args, strings.NewReader(""), &stdout, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "example.com-assets-js-app.js" {
		t.Fatalf("preview = %q", got)
	}
}

func TestKeepPathWithoutPreserveOmitsHostname(t *testing.T) {
	var stdout bytes.Buffer
	args := []string{"-name", "--keep-path", "-u", "example.com/assets/js/app.js"}
	if err := execute(args, strings.NewReader(""), &stdout, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "assets-js-app.js" {
		t.Fatalf("preview = %q", got)
	}
}

func TestCrawlScope(t *testing.T) {
	seed := mustURL(t, "https://example.com/")
	tests := []struct {
		name  string
		scope crawlScope
		raw   string
		want  bool
	}{
		{"same host", crawlScope{seed: seed}, "https://example.com/a.js", true},
		{"www twin", crawlScope{seed: seed}, "https://www.example.com/a.js", true},
		{"other subdomain denied", crawlScope{seed: seed}, "https://cdn.example.com/a.js", false},
		{"other site denied", crawlScope{seed: seed}, "https://example.org/a.js", false},
		{"lookalike suffix denied", crawlScope{seed: mustURL(t, "https://site.example/"), subdomains: true}, "https://badsite.example/a.js", false},
		{"subdomains allowed", crawlScope{seed: seed, subdomains: true}, "https://cdn.example.com/a.js", true},
		{"nested subdomain allowed", crawlScope{seed: seed, subdomains: true}, "https://a.b.example.com/a.js", true},
		{"allow host", crawlScope{seed: seed, hosts: []string{"cdn.other.example"}}, "https://cdn.other.example/a.js", true},
		{"allow host is exact", crawlScope{seed: seed, hosts: []string{"cdn.other.example"}}, "https://x.cdn.other.example/a.js", false},
		{"allow host wildcard", crawlScope{seed: seed, hosts: []string{"*.other.example"}}, "https://x.cdn.other.example/a.js", true},
		{"wildcard includes bare host", crawlScope{seed: seed, hosts: []string{"*.other.example"}}, "https://other.example/a.js", true},
		{"scheme downgrade denied", crawlScope{seed: seed}, "http://example.com/a.js", false},
		{"other port denied", crawlScope{seed: seed}, "https://example.com:8443/a.js", false},
		{"http seed may upgrade", crawlScope{seed: mustURL(t, "http://example.com/")}, "https://www.example.com/a.js", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.scope.allows(mustURL(t, tc.raw)); got != tc.want {
				t.Fatalf("allows(%s) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestCrawlFollowsRedirectToWWW(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://example.com/":           {status: 301, location: "https://www.example.com/"},
		"https://www.example.com/":       {contentType: "text/html", body: `<script src="/app.js"></script>`},
		"https://www.example.com/app.js": {body: "x"},
	})
	dir := t.TempDir()
	args := []string{"--crawl", "--basename", "-u", "example.com", "-e", ".js", "-o", dir}
	if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
		t.Fatalf("%v (requests %v)", err, *requests)
	}
	if got := directoryNames(t, dir); !reflect.DeepEqual(got, []string{"app.js"}) {
		t.Fatalf("files = %v", got)
	}
}

func TestCrawlAllowHostReachesCDN(t *testing.T) {
	pages := map[string]fixture{
		"https://example.com/":           {contentType: "text/html", body: `<script src="https://cdn.example.net/lib.js"></script><script src="https://other.example/no.js"></script>`},
		"https://cdn.example.net/lib.js": {body: "lib"},
	}
	run := func(extra ...string) []string {
		client, _ := fixtureClient(t, pages)
		dir := t.TempDir()
		args := append([]string{"--crawl", "--basename", "-u", "example.com", "-e", ".js", "-o", dir}, extra...)
		if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
			t.Fatal(err)
		}
		return directoryNames(t, dir)
	}
	if got := run("--allow-host", "cdn.example.net"); !reflect.DeepEqual(got, []string{"lib.js"}) {
		t.Fatalf("with --allow-host: %v", got)
	}
}

func TestScopeFlagValidation(t *testing.T) {
	for _, args := range [][]string{
		{"--allow-host", "cdn.example.net", "-u", "example.com"},
		{"--subdomains", "-u", "example.com"},
		{"--crawl", "--allow-host", "https://cdn.example.net", "-u", "example.com"},
		{"--crawl", "--allow-host", "a..b", "-u", "example.com"},
		{"--crawl", "--allow-host", ",", "-u", "example.com"},
	} {
		if _, err := parseOptions(args, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	o, err := parseOptions([]string{"--crawl", "--allow-host", "CDN.Example.net, *.Other.example,www.third.example", "-u", "example.com"}, io.Discard)
	if err != nil || !reflect.DeepEqual(o.allowHosts, []string{"cdn.example.net", "*.other.example", "third.example"}) {
		t.Fatalf("hosts = %v, %v", o.allowHosts, err)
	}
}
