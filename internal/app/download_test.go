package app

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := parseURL(raw)
	if err != nil {
		t.Fatalf("parseURL: %v", err)
	}
	return u
}

func TestCopyPublicationNeverReplacesExistingFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "source.part"), []byte("new body"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := copyNoReplace(root, "source.part", "result.js"); err != nil {
		t.Fatal(err)
	}
	if err := copyNoReplace(root, "source.part", "result.js"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second publication = %v, want existing-file error", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "result.js"))
	if err != nil || string(data) != "new body" {
		t.Fatalf("result = %q, %v", data, err)
	}
}

func TestParseURL(t *testing.T) {
	for _, raw := range []string{
		"https://example.com/main.js",
		"http://example.com:8080/main.js?version=2#section",
	} {
		if _, err := parseURL(raw); err != nil {
			t.Errorf("valid URL rejected: %v", err)
		}
	}
	for _, raw := range []string{
		"",
		"/main.js",
		"ftp://example.com/main.js",
		"https:///main.js",
		"https://example-user@example.com/main.js",
		"https://example.com:invalid/main.js",
		"https://example.com/%zz?private=example-placeholder",
	} {
		_, err := parseURL(raw)
		if err == nil {
			t.Error("invalid URL accepted")
			continue
		}
		if raw != "" && strings.Contains(err.Error(), raw) {
			t.Error("parse error discloses input URL")
		}
		if strings.Contains(err.Error(), "example-placeholder") {
			t.Error("parse error discloses query contents")
		}
	}
}

func TestFilenameFor(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"original basename", "https://cdn.example.com/assets/main.123.js", "cdn.example.com-assets-main.123.js"},
		{"case", "https://EXAMPLE.COM/a/main.123.js", "example.com-a-main.123.js"},
		{"query and fragment", "https://example.com/a.js?version=2#section", "example.com-a-qd99d8af6a581.js"},
		{"port", "https://example.com:8443/main.js", "example.com-8443-main.js"},
		{"empty path", "https://example.com", "example.com-download"},
		{"trailing slash", "https://example.com/a/", "example.com-a-download"},
		{"dot only", "https://example.com/...", "example.com-download"},
		{"encoded dot only", "https://example.com/%2e%2e", "example.com-download"},
		{"encoded slash", "https://example.com/a%2Fb.js", "example.com-a-b.js"},
		{"encoded traversal", "https://example.com/%2e%2e%2fmain.js", "example.com-..-main.js"},
		{"unsafe run", "https://example.com/a%3F%2A%20b.js", "example.com-a-b.js"},
		{"backslash", "https://example.com/a%5Cb.js", "example.com-a-b.js"},
		{"control character", "https://example.com/a%00b.js", "example.com-a-b.js"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := filenameFor(mustURL(t, tc.raw), true)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("filename = %q, want %q", got, tc.want)
			}
			if filepath.Base(got) != got {
				t.Error("filename contains a directory component")
			}
		})
	}
}

func TestFilenameLength(t *testing.T) {
	for _, size := range []int{240, 241} {
		u := mustURL(t, "https://example.com/"+strings.Repeat("a", size-3)+".js")
		name, err := filenameFor(u, false)
		if size == 240 {
			if err != nil || len(name) != size {
				t.Errorf("240-byte name: length=%d, error=%v", len(name), err)
			}
		} else if err == nil {
			t.Error("oversized filename accepted")
		}
	}
	// With -p the name includes the path, so long names are shortened instead.
	u := mustURL(t, "https://example.com/"+strings.Repeat("a", 300)+".js")
	if name, err := filenameFor(u, true); err != nil || len(name) != 240 || !strings.HasSuffix(name, ".js") {
		t.Errorf("-p long name: %q (%d), %v", name, len(name), err)
	}
}

func responseClient(status int, body io.ReadCloser) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: status,
			Header:     make(http.Header),
			Body:       body,
			Request:    r,
		}, nil
	})}
}

func directoryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}

func TestDownloadSuccess(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "example.com-main.js")
	body := "console.log('example');\n"
	client := responseClient(http.StatusOK, io.NopCloser(strings.NewReader(body)))
	savedPath, n, _, err := download(client, mustURL(t, "https://example.com/main.js"), destination)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if savedPath != destination || string(got) != body || n != int64(len(body)) {
		t.Errorf("downloaded %d bytes with content %q", n, got)
	}
	if names := directoryNames(t, dir); len(names) != 1 || names[0] != filepath.Base(destination) {
		t.Errorf("unexpected leftover files: %v", names)
	}
}

func TestDownloadHTTPErrorCleansUp(t *testing.T) {
	dir := t.TempDir()
	client := responseClient(http.StatusNotFound, io.NopCloser(strings.NewReader("not found")))
	_, _, _, err := download(client, mustURL(t, "https://example.com/main.js"), filepath.Join(dir, "main.js"))
	if err == nil {
		t.Fatal("HTTP error accepted")
	}
	if names := directoryNames(t, dir); len(names) != 0 {
		t.Errorf("failed download left files: %v", names)
	}
}

type truncatedReader struct {
	sent bool
}

func (r *truncatedReader) Read(p []byte) (int, error) {
	if r.sent {
		return 0, io.ErrUnexpectedEOF
	}
	r.sent = true
	return copy(p, "partial content"), nil
}

func TestDownloadBodyErrorCleansUp(t *testing.T) {
	dir := t.TempDir()
	client := responseClient(http.StatusOK, io.NopCloser(&truncatedReader{}))
	_, _, _, err := download(client, mustURL(t, "https://example.com/main.js"), filepath.Join(dir, "main.js"))
	if err == nil {
		t.Fatal("truncated body accepted")
	}
	if names := directoryNames(t, dir); len(names) != 0 {
		t.Errorf("failed download left files: %v", names)
	}
}

func TestDownloadExistingDestinationIsPreserved(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "main.js")
	if err := os.WriteFile(destination, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	client := responseClient(http.StatusOK, io.NopCloser(strings.NewReader("replacement")))
	savedPath, _, _, err := download(client, mustURL(t, "https://example.com/main.js"), destination)
	if err != nil {
		t.Fatal(err)
	}
	if savedPath != filepath.Join(dir, "main-1.js") {
		t.Fatalf("unexpected numbered path: %s", savedPath)
	}
	downloaded, err := os.ReadFile(savedPath)
	if err != nil || string(downloaded) != "replacement" {
		t.Fatalf("numbered download missing: %q, %v", downloaded, err)
	}
	got, readErr := os.ReadFile(destination)
	if readErr != nil || string(got) != "existing" {
		t.Errorf("existing file changed: %q, %v", got, readErr)
	}
	if names := directoryNames(t, dir); len(names) != 2 {
		t.Errorf("unexpected leftover files: %v", names)
	}
}

func TestDownloadConcurrentDestinationIsPreserved(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "main.js")
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		// A competing process occupies the name during the request.
		if err := os.WriteFile(destination, []byte("other process"), 0600); err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("replacement")),
			Request:    r,
		}, nil
	})}
	savedPath, _, _, err := download(client, mustURL(t, "https://example.com/main.js"), destination)
	if err != nil {
		t.Fatal(err)
	}
	if savedPath != filepath.Join(dir, "main-1.js") {
		t.Fatalf("unexpected numbered path: %s", savedPath)
	}
	downloaded, err := os.ReadFile(savedPath)
	if err != nil || string(downloaded) != "replacement" {
		t.Fatalf("numbered download missing: %q, %v", downloaded, err)
	}
	got, readErr := os.ReadFile(destination)
	if readErr != nil || string(got) != "other process" {
		t.Errorf("concurrent file changed: %q, %v", got, readErr)
	}
	if names := directoryNames(t, dir); len(names) != 2 {
		t.Errorf("unexpected leftover files: %v", names)
	}
}

func TestDownloadSymlinkIsPreserved(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "original.js")
	destination := filepath.Join(dir, "main.js")
	if err := os.WriteFile(target, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, destination); err != nil {
		t.Skip("symlinks unavailable")
	}
	client := responseClient(http.StatusOK, io.NopCloser(strings.NewReader("replacement")))
	savedPath, _, _, err := download(client, mustURL(t, "https://example.com/main.js"), destination)
	if err != nil {
		t.Fatal(err)
	}
	if savedPath != filepath.Join(dir, "main-1.js") {
		t.Fatalf("unexpected numbered path: %s", savedPath)
	}
	downloaded, err := os.ReadFile(savedPath)
	if err != nil || string(downloaded) != "replacement" {
		t.Fatalf("numbered download missing: %q, %v", downloaded, err)
	}
	got, readErr := os.ReadFile(target)
	if readErr != nil || string(got) != "existing" {
		t.Errorf("symlink target changed: %q, %v", got, readErr)
	}
	info, statErr := os.Lstat(destination)
	if statErr != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("destination symlink was removed or replaced")
	}
	if names := directoryNames(t, dir); len(names) != 3 {
		t.Errorf("unexpected leftover files: %v", names)
	}
}

func TestDownloadRequestErrorRedactsURL(t *testing.T) {
	dir := t.TempDir()
	u := mustURL(t, "https://example.com/main.js?private=example-placeholder")
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("simulated error for %s: %w", r.URL, errors.New("unavailable"))
	})}
	_, _, _, err := download(client, u, filepath.Join(dir, "main.js"))
	if err == nil {
		t.Fatal("request error ignored")
	}
	if strings.Contains(err.Error(), u.String()) || strings.Contains(err.Error(), "example-placeholder") {
		t.Error("request error discloses URL query")
	}
	if names := directoryNames(t, dir); len(names) != 0 {
		t.Errorf("failed request left files: %v", names)
	}
}

func TestClientRedirectPolicy(t *testing.T) {
	client := newClient(30 * time.Second)
	if client.Timeout != 30*time.Second {
		t.Error("client does not retain the requested timeout")
	}
	if client.CheckRedirect == nil {
		t.Fatal("redirect checks are missing")
	}
	origin := &http.Request{URL: mustURL(t, "https://example.com/main.js")}
	secure := &http.Request{URL: mustURL(t, "https://cdn.example.com/main.js")}
	if err := client.CheckRedirect(secure, []*http.Request{origin}); err != nil {
		t.Errorf("HTTPS redirect rejected: %v", err)
	}
	insecure := &http.Request{URL: mustURL(t, "http://example.com/main.js")}
	if err := client.CheckRedirect(insecure, []*http.Request{origin}); err == nil {
		t.Error("HTTPS to HTTP redirect accepted")
	}
	withUser := *secure.URL
	withUser.User = url.User("example-user")
	if err := client.CheckRedirect(&http.Request{URL: &withUser}, []*http.Request{origin}); err == nil {
		t.Error("redirect with embedded user information accepted")
	}
	via := make([]*http.Request, 10)
	for i := range via {
		via[i] = origin
	}
	if err := client.CheckRedirect(secure, via); err == nil {
		t.Error("unbounded redirect chain accepted")
	}
}

func TestDuplicateFilenameCannotInjectTerminalControls(t *testing.T) {
	for _, name := range []string{"example\x1b[31m.js", "example\nspoofed-status.js", "example\r.js", "example\u202e.js"} {
		var output strings.Builder
		reportSave(&output, name, 123, true)
		if strings.ContainsAny(output.String(), "\x1b\r\u202e") || strings.Count(output.String(), "\n") != 1 {
			t.Fatalf("unescaped control characters in output: %q", output.String())
		}
	}
}
