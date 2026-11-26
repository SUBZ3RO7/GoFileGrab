package app

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestQuietShowsErrorsAndSummaryOnly(t *testing.T) {
	client, _ := fixtureClient(t, map[string]fixture{
		"https://example.com/main.js":    {body: "same"},
		"https://example.com/copy.js":    {body: "same"},
		"https://example.com/missing.js": {status: 404},
	})
	var stdout, stderr bytes.Buffer
	err := execute([]string{"--quiet", "--basename", "-u", "example.com/main.js", "-u", "example.com/copy.js", "-u", "example.com/missing.js", "-o", t.TempDir()}, strings.NewReader(""), &stdout, &stderr, client)
	if err == nil {
		t.Fatal("quiet mode lost failure exit status")
	}
	assertSummary(t, stdout.String(), "Summary: 1 downloaded, 1 skipped as duplicates, 1 failed")
	for _, text := range []string{"GoFileGrab", "[SAVE]", "[SKIP]", "[INFO]", "\x1b", "\r"} {
		if strings.Contains(stdout.String()+stderr.String(), text) {
			t.Fatalf("quiet output contains %q", text)
		}
	}
	if !strings.Contains(stderr.String(), "HTTP 404 Not Found") {
		t.Fatalf("quiet output hid failure: %s", stderr.String())
	}
	if !strings.Contains(stdout.String(), "Bytes saved          4 B") {
		t.Fatalf("duplicate bytes counted as saved: %s", stdout.String())
	}
}

func TestVerboseDiagnosticsDoNotDiscloseSensitiveURLComponents(t *testing.T) {
	const raw = "https://example.com/private-placeholder/main.js?private=example-placeholder#fragment-placeholder"
	client, _ := fixtureClient(t, map[string]fixture{"https://example.com/private-placeholder/main.js?private=example-placeholder": {body: "sample"}})
	var out bytes.Buffer
	if err := execute([]string{"--verbose", "--basename", "-u", raw, "-o", t.TempDir()}, strings.NewReader(""), &out, &out, client); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, private := range []string{"private-placeholder", "example-placeholder", "fragment-placeholder"} {
		if strings.Contains(text, private) {
			t.Fatalf("diagnostic disclosed URL component: %s", text)
		}
	}
	for _, expected := range []string{"[INFO]", "GET https://example.com", "HTTP 200 OK", "Elapsed"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("missing diagnostic %q: %s", expected, text)
		}
	}
	if strings.ContainsAny(text, "\x1b\r") {
		t.Fatal("redirected output contains terminal controls")
	}
}

func TestOutputModeValidationAndAliases(t *testing.T) {
	if _, err := parseOptions([]string{"-q", "-v", "-u", "example.com"}, io.Discard); err == nil {
		t.Fatal("quiet and verbose accepted together")
	}
	o, err := parseOptions([]string{"-v", "--no-progress", "-fr=false", "-u", "example.com"}, io.Discard)
	if err != nil || !o.verbose || !o.noProgress || o.followRedirects {
		t.Fatalf("flags not applied: %+v %v", o, err)
	}
	o, err = parseOptions([]string{"-q", "-fr", "-u", "example.com"}, io.Discard)
	if err != nil || !o.quiet || !o.followRedirects {
		t.Fatalf("aliases not applied: %+v %v", o, err)
	}
}

func TestRedirectFlagControlsFollowing(t *testing.T) {
	for _, tc := range []struct {
		label  string
		flags  []string
		follow bool
	}{
		{"default", nil, true}, {"explicit", []string{"-fr"}, true}, {"disabled", []string{"-fr=false"}, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			client, requests := fixtureClient(t, map[string]fixture{
				"https://example.com/main.js":                                   {status: 302, location: "https://cdn.example.com/actual.js?private=example-placeholder"},
				"https://cdn.example.com/actual.js?private=example-placeholder": {body: "redirected"},
			})
			dir := t.TempDir()
			args := append([]string{"--basename"}, tc.flags...)
			args = append(args, "-u", "example.com/main.js", "-o", dir)
			var out bytes.Buffer
			err := execute(args, strings.NewReader(""), &out, &out, client)
			if tc.follow {
				if err != nil || len(*requests) != 2 {
					t.Fatalf("redirect not followed: %v %v", err, *requests)
				}
				body, _ := os.ReadFile(filepath.Join(dir, "main.js"))
				if string(body) != "redirected" {
					t.Fatal("redirected body not saved under original name")
				}
			} else {
				if err == nil || len(*requests) != 1 || !strings.Contains(out.String(), "redirect not followed") {
					t.Fatalf("redirect setting ignored: %v %v %s", err, *requests, out.String())
				}
				if len(directoryNames(t, dir)) != 0 {
					t.Fatal("redirect response body saved")
				}
			}
			if strings.Contains(out.String(), "example-placeholder") {
				t.Fatal("redirect query disclosed")
			}
		})
	}
}

func TestRedirectFlagCannotBypassCrawlOrTLSRestrictions(t *testing.T) {
	for _, crawl := range []bool{false, true} {
		for _, target := range []string{"http://example.com/main.js", "https://example-user@example.com/main.js", "https://outside.example/main.js"} {
			if !crawl && target == "https://outside.example/main.js" {
				continue
			}
			client, requests := fixtureClient(t, map[string]fixture{"https://example.com/main.js": {status: 302, location: target}})
			args := []string{"-fr", "-u", "example.com/main.js", "-o", t.TempDir()}
			if crawl {
				args = append(args, "--crawl")
			}
			var out bytes.Buffer
			if err := execute(args, strings.NewReader(""), &out, &out, client); err == nil || len(*requests) != 1 {
				t.Fatalf("unsafe redirect followed: %v %v", err, *requests)
			}
			if !strings.Contains(out.String(), "redirect blocked") {
				t.Fatalf("blocked redirect reason missing: %s", out.String())
			}
		}
	}
}

func TestRequestFailureCategoriesRedactUnderlyingURLs(t *testing.T) {
	const privateURL = "https://example.com/main.js?private=example-placeholder"
	for _, tc := range []struct {
		err    error
		reason string
	}{
		{context.DeadlineExceeded, "timed out"},
		{&net.DNSError{Err: "example-placeholder", Name: "example-placeholder"}, "DNS lookup failed"},
		{x509.HostnameError{Host: "example-placeholder"}, "TLS certificate validation failed"},
		{&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, "connection refused"},
		{errRedirectLimit, "redirect limit"}, {errRedirectScope, "leaves the starting website"},
		{errors.New(privateURL), "network request failed"},
	} {
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, &url.Error{Op: "Get", URL: privateURL, Err: tc.err}
		})}
		var out bytes.Buffer
		err := execute([]string{"-v", "-u", privateURL, "-o", t.TempDir()}, strings.NewReader(""), &out, &out, client)
		if err == nil || !strings.Contains(out.String(), tc.reason) {
			t.Fatalf("wrong reason, want %q: %v %s", tc.reason, err, out.String())
		}
		if strings.Contains(out.String(), "example-placeholder") {
			t.Fatal("raw network error disclosed URL components")
		}
	}
}

func TestSummaryBytesExcludeDuplicatesAndDiscovery(t *testing.T) {
	client, _ := fixtureClient(t, map[string]fixture{
		"https://example.com/":        {contentType: "text/html", body: `<script src="/main.js"></script><script src="/copy.js"></script>`},
		"https://example.com/main.js": {body: strings.Repeat("x", 2048)},
		"https://example.com/copy.js": {body: strings.Repeat("x", 2048)},
	})
	var out bytes.Buffer
	if err := execute([]string{"--crawl", "--basename", "-u", "example.com", "-e", ".js", "-o", t.TempDir()}, strings.NewReader(""), &out, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	assertSummary(t, out.String(), "Summary: 1 downloaded, 1 skipped as duplicates, 0 failed")
	if !strings.Contains(out.String(), "Bytes saved          2.00 KiB") {
		t.Fatalf("incorrect saved byte total: %s", out.String())
	}
}

func TestProgressStateAndLifecycleWithoutTerminal(t *testing.T) {
	var out bytes.Buffer
	p := newRunUI(&out, &out, options{}, 3)
	if p.enabled {
		t.Fatal("progress enabled for a log buffer")
	}
	p.begin("request one")
	p.queue(2)
	s := runSummary{}
	s.recordSave(false, 123)
	p.finish(&s)
	p.mu.Lock()
	snapshot := p.state
	p.mu.Unlock()
	if snapshot.processed != 1 || snapshot.queued != 4 || snapshot.saved != 1 {
		t.Fatalf("wrong progress: %+v", snapshot)
	}
	p.close()
	p.close()
	select {
	case <-p.done:
	case <-time.After(time.Second):
		t.Fatal("progress did not stop")
	}
	if strings.ContainsAny(out.String(), "\r\x1b") {
		t.Fatal("non-terminal progress contains terminal codes")
	}
}

func TestBodyTimeoutKeepsSpecificReasonAndRemovesPartialFile(t *testing.T) {
	dir := t.TempDir()
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(timeoutReader{})}, nil
	})}
	var out bytes.Buffer
	if err := execute([]string{"-u", "example.com/main.js", "-o", dir}, strings.NewReader(""), &out, &out, client); err == nil {
		t.Fatal("timed out body succeeded")
	}
	if !strings.Contains(out.String(), "response download timed out") || !strings.Contains(out.String(), "partial file removed") {
		t.Fatalf("lost timeout reason: %s", out.String())
	}
	if len(directoryNames(t, dir)) != 0 {
		t.Fatal("timeout left partial download")
	}
}

type timeoutReader struct{}

func (timeoutReader) Read([]byte) (int, error) {
	return 0, fmt.Errorf("read: %w", context.DeadlineExceeded)
}
