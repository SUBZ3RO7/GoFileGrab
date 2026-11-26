package app

import (
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

func TestReleaseRedirectsDoNotSendSourceReferer(t *testing.T) {
	hops := 0
	client := newClient(0)
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hops++
		if r.Header.Get("Referer") != "" {
			t.Errorf("redirect hop %d sent an unintended Referer header", hops)
		}
		headers := make(http.Header)
		status := http.StatusOK
		switch hops {
		case 1:
			status = http.StatusFound
			headers.Set("Location", "https://cdn.example/one.js")
		case 2:
			status = http.StatusFound
			headers.Set("Location", "https://second.example/two.js")
		}
		return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader("sample")), Request: r}, nil
	})
	var output strings.Builder
	err := execute([]string{"-u", "https://source.example/private-placeholder/main.js?private=example-placeholder", "-o", t.TempDir()}, strings.NewReader(""), &output, &output, client)
	if err != nil {
		t.Fatal(err)
	}
	if hops != 3 {
		t.Fatalf("expected three offline redirect hops, got %d", hops)
	}
}

func TestReleaseHTMLBaseLengthBound(t *testing.T) {
	page := mustURL(t, "https://example.com/")
	markup := `<base href="https://example.com/` + strings.Repeat("a", 64<<10) + `/">`
	for i := 0; i < 24; i++ {
		markup += `<a href="` + string(rune('a'+i)) + `.js">link</a>`
	}
	if _, err := extractLinks([]byte(markup), page, crawlScope{seed: page}, nil, 500); err == nil {
		t.Fatal("oversized HTML base was accepted without a URL-length bound")
	}
}

func TestReleaseDiscoveryHasAggregateURLBudget(t *testing.T) {
	page := mustURL(t, "https://example.com/")
	markup := `<base href="https://example.com/` + strings.Repeat("a", 12<<10) + `/">`
	for i := 0; i < 128; i++ {
		markup += `<a href="` + strings.Repeat("b", i+1) + `.js">link</a>`
	}
	links, err := extractLinks([]byte(markup), page, crawlScope{seed: page}, nil, 500)
	if err != nil {
		return
	}
	retained := 0
	for _, link := range links {
		retained += len(link.String())
	}
	if retained > 1<<20 {
		t.Fatal("discovery retained more than the 1 MiB URL budget")
	}
}

func TestReleaseDirectClientStripsReferer(t *testing.T) {
	hops := 0
	client := newClient(0)
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hops++
		if r.Header.Get("Referer") != "" {
			t.Fatal("direct client exposed a Referer")
		}
		header := make(http.Header)
		status := 200
		if hops == 1 {
			status = 302
			header.Set("Location", "https://cdn.example/main.js")
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader("sample")), Request: r}, nil
	})
	response, err := fetch(client, mustURL(t, "https://example.com/private-placeholder/main.js?private=example-placeholder"))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if hops != 2 {
		t.Fatal("redirect not exercised")
	}
}

func TestReleaseConfiguredClientRemovesCallbackReferer(t *testing.T) {
	client := newClient(0)
	client.CheckRedirect = func(r *http.Request, _ []*http.Request) error {
		r.Header = http.Header{
			"Referer": []string{"https://example.invalid/private-placeholder?private=example-placeholder"},
			"referer": []string{"https://example.invalid/another-placeholder"},
		}
		return nil
	}
	hops := 0
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hops++
		for key := range r.Header {
			if strings.EqualFold(key, "Referer") {
				t.Fatal("callback restored a sensitive Referer")
			}
		}
		header := make(http.Header)
		status := 200
		if hops == 1 {
			status = 302
			header.Set("Location", "https://cdn.example/main.js")
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader("sample")), Request: r}, nil
	})
	if err := execute([]string{"-u", "example.com/main.js", "-o", t.TempDir()}, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseRawAndEncodedURLLimits(t *testing.T) {
	for _, raw := range []string{
		"https://example.com/?q=" + strings.Repeat("a", 16<<10),
		"https://example.com/" + strings.Repeat("☃", 3000) + "/main.js",
	} {
		if _, err := parseURL(raw); err == nil {
			t.Fatal("oversized raw or encoded URL accepted")
		}
	}
}

func TestReleaseOverlongLinkIsSkippedWithoutLosingValidLinks(t *testing.T) {
	page := mustURL(t, "https://example.com/")
	markup := `<a href="` + strings.Repeat("a", 20<<10) + `.js">large</a><script src="/app.js"></script>`
	links, err := extractLinks([]byte(markup), page, crawlScope{seed: page}, nil, 500)
	if err != nil || len(links) != 1 || links[0].String() != "https://example.com/app.js" {
		t.Fatalf("valid reference lost: %v %v", links, err)
	}
}

func TestReleaseRetainedCrawlBudget(t *testing.T) {
	const key = "https://example.com/main.js"
	state := &crawlState{urls: make(map[string]bool), urlBytes: maxRetainedCrawlURLBytes - len(key)}
	if !state.reserve(key) || state.urlBytes != maxRetainedCrawlURLBytes {
		t.Fatal("exact budget boundary failed")
	}
	if !state.reserve(key) || state.urlBytes != maxRetainedCrawlURLBytes {
		t.Fatal("duplicate URL consumed budget twice")
	}
	if state.reserve("https://example.com/another.js") {
		t.Fatal("global crawl URL metadata budget exceeded")
	}
}

func TestReleaseDepthZeroDoesNotExtractLinks(t *testing.T) {
	body := `<base href="https://example.com/` + strings.Repeat("a", 64<<10) + `/"><script src="app.js"></script>`
	client, requests := fixtureClient(t, map[string]fixture{"https://example.com/": {contentType: "text/html", body: body}})
	var out strings.Builder
	if err := execute([]string{"--crawl", "--depth", "0", "-u", "example.com", "-o", t.TempDir()}, strings.NewReader(""), &out, &out, client); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 1 {
		t.Fatal("depth-zero crawl discovered another request")
	}
	assertSummary(t, out.String(), "Summary: 1 downloaded, 0 skipped as duplicates, 0 failed")
}

func TestReleaseParsedReferencesDetachLargeBackingStrings(t *testing.T) {
	padded := strings.Repeat(" ", 1<<20) + "https://example.com/main.js?version=1" + strings.Repeat(" ", 1<<20)
	trimmed := strings.TrimSpace(padded)
	for _, parse := range []func(string) (*url.URL, error){parseDetachedReference, parseURL} {
		parsed, err := parse(trimmed)
		if err != nil {
			t.Fatal(err)
		}
		// Read-only pointer comparison is test-only: retained URL fields must
		// point outside the large attacker-controlled backing allocation.
		start := uintptr(unsafe.Pointer(unsafe.StringData(padded)))
		end := start + uintptr(len(padded))
		for _, field := range []string{parsed.Scheme, parsed.Host, parsed.Path, parsed.RawPath, parsed.RawQuery, parsed.Fragment} {
			if len(field) == 0 {
				continue
			}
			address := uintptr(unsafe.Pointer(unsafe.StringData(field)))
			if address >= start && address < end {
				t.Fatal("short parsed URL retained a large attribute allocation")
			}
		}
	}
	runtime.KeepAlive(padded)
}
