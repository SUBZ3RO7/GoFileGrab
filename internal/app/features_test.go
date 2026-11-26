package app

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fixture struct {
	contentType, body, location string
	disposition                 string
	status                      int
}

func fixtureClient(t *testing.T, pages map[string]fixture) (*http.Client, *[]string) {
	t.Helper()
	requests := []string{}
	client := newClient(0)
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.String())
		page, ok := pages[r.URL.String()]
		if !ok {
			t.Errorf("unexpected request: %s", r.URL)
			return nil, fmt.Errorf("unconfigured simulated request")
		}
		status := page.status
		if status == 0 {
			status = http.StatusOK
		}
		headers := make(http.Header)
		if page.contentType != "" {
			headers.Set("Content-Type", page.contentType)
		}
		if page.disposition != "" {
			headers.Set("Content-Disposition", page.disposition)
		}
		if page.location != "" {
			headers.Set("Location", page.location)
		}
		return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(page.body)), Request: r}, nil
	})
	return client, &requests
}

func TestDefaultAndPreservedNames(t *testing.T) {
	u := mustURL(t, "https://cdn.example.com/assets/main.123.js?version=2")
	for _, tc := range []struct {
		preserve bool
		want     string
	}{{false, "main.123.js"}, {true, "cdn.example.com-assets-main.123-qd99d8af6a581.js"}} {
		got, err := filenameFor(u, tc.preserve)
		if err != nil || got != tc.want {
			t.Fatalf("got %q, %v; want %q", got, err, tc.want)
		}
	}
	name, err := filenameFor(mustURL(t, "https://example.com/a%2Fb%5C..%00.js"), false)
	if err != nil || strings.ContainsAny(name, "/\\\x00") || filepath.Base(name) != name {
		t.Fatalf("unsafe name %q (%v)", name, err)
	}
}

func TestHelpAndPreviewDoNotRequest(t *testing.T) {
	client, requests := fixtureClient(t, nil)
	for _, arg := range []string{"-h", "--help"} {
		var out, stderr bytes.Buffer
		if err := execute([]string{arg}, strings.NewReader(""), &out, &stderr, client); err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{
			"-u ", "-l ", "-o ", "-p", "--basename", "-crawl", "-e ", "-ex ", "-h",
			"gofilegrab -u example.com/app.js",
			"gofilegrab -u example.com --crawl -e .js",
			"gofilegrab -l list.txt --crawl -e .js",
			"gofilegrab -u example.com/assets/app.js --basename",
			"gofilegrab -u example.com/assets/app.js -od",
		} {
			if !strings.Contains(out.String(), text) {
				t.Errorf("help missing %s", text)
			}
		}
	}
	for _, basename := range []bool{false, true} {
		args := []string{"-name", "-u", "example.com/main.js"}
		want := "example.com-main.js\n"
		if basename {
			args = append(args, "--basename")
			want = "main.js\n"
		}
		var out bytes.Buffer
		if err := execute(args, strings.NewReader(""), &out, io.Discard, client); err != nil {
			t.Fatal(err)
		}
		if out.String() != want {
			t.Errorf("preview=%q want=%q", out.String(), want)
		}
	}
	if len(*requests) != 0 {
		t.Fatal("help/preview made a request")
	}
}

func TestInputListsAndRepeatedURLs(t *testing.T) {
	listPath := filepath.Join(t.TempDir(), "urls.txt")
	if err := os.WriteFile(listPath, []byte("\ufeff# urls\r\nexample.com/b.js\r\n\r\nhttps://example.com/a.js#duplicate\n"), 0600); err != nil {
		t.Fatal(err)
	}
	o, err := parseOptions([]string{"-u", "example.com/a.js", "-u", "example.com/c.js", "-l", listPath, "-l", "-"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	urls, err := collectURLs(o, strings.NewReader("# stdin\nexample.com/d.js\nexample.com/b.js\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, u := range urls {
		got = append(got, u.String())
	}
	want := []string{"https://example.com/a.js", "https://example.com/c.js", "https://example.com/b.js", "https://example.com/d.js"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestDefaultCrawlDepthIsFive(t *testing.T) {
	o, err := parseOptions([]string{"--crawl", "-u", "example.com"}, io.Discard)
	if err != nil || o.depth != 5 {
		t.Fatalf("default depth = %d, %v", o.depth, err)
	}
}

func TestDirectoryFlagAliases(t *testing.T) {
	for _, flag := range []string{"-od", "--directories"} {
		o, err := parseOptions([]string{flag, "-u", "example.com/assets/app.js"}, io.Discard)
		if err != nil || !o.directories {
			t.Fatalf("%s did not enable directory mode: %v", flag, err)
		}
	}
}

func TestInvalidInputFailsBeforeNetwork(t *testing.T) {
	client, requests := fixtureClient(t, nil)
	for _, args := range [][]string{
		{}, {"--crawl", "-name", "-u", "example.com"}, {"-timeout", "0s", "-u", "example.com"},
		{"--basename", "-p", "-u", "example.com"}, {"--basename", "--keep-path", "-u", "example.com"},
		{"-od", "-p", "-u", "example.com"}, {"-od", "--basename", "-u", "example.com"}, {"-od", "--keep-path", "-u", "example.com"},
		{"-depth", "-1", "-u", "example.com"}, {"-max-urls", "0", "-u", "example.com"},
		{"-e", ".js,,.html", "-u", "example.com"}, {"-e", "../js", "-u", "example.com"},
		{"-ex", ".css,,.map", "-u", "example.com"}, {"-ex", "../css", "-u", "example.com"},
		{"-u", "example.com/valid.js", "-u", "ftp://example.com/invalid.js"},
		{"-u", "https://example-user@example.com/file.js"},
		{"-l", "-", "-u", "-"},
	} {
		if err := execute(args, strings.NewReader("example.com\n"), io.Discard, io.Discard, client); err == nil {
			t.Errorf("invalid options accepted: %v", args)
		}
	}
	if len(*requests) != 0 {
		t.Fatal("invalid input caused requests")
	}
}

func TestDirectBatchFilterAndOutput(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://example.com/a.js":     {body: "one"},
		"https://example.com/b.JS?v=2": {body: "two"},
	})
	output := filepath.Join(t.TempDir(), "new", "output")
	args := []string{"--basename", "-u", "example.com/a.js", "-u", "example.com/b.JS?v=2", "-u", "example.com/skip.css", "-e", "js", "-o", output}
	if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 2 {
		t.Fatalf("requests=%v", *requests)
	}
	for name, want := range map[string]string{"a.js": "one", "b.JS": "two"} {
		got, err := os.ReadFile(filepath.Join(output, name))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

func TestBatchCollisionContinuesWithoutOverwrite(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://one.example/main.js":  {body: "first"},
		"https://two.example/main.js":  {body: "second"},
		"https://two.example/other.js": {body: "other"},
	})
	output := t.TempDir()
	args := []string{"--basename", "-o", output, "-u", "one.example/main.js", "-u", "two.example/main.js", "-u", "two.example/other.js"}
	var stderr bytes.Buffer
	var stdout bytes.Buffer
	if err := execute(args, strings.NewReader(""), &stdout, &stderr, client); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(output, "main.js"))
	if string(got) != "first" {
		t.Fatalf("file overwritten: %q", got)
	}
	if len(*requests) != 3 {
		t.Errorf("batch did not fetch all inputs: %v", *requests)
	}
	got, err := os.ReadFile(filepath.Join(output, "main-1.js"))
	if err != nil || string(got) != "second" {
		t.Fatalf("numbered download missing: %q, %v", got, err)
	}
	if !strings.Contains(stdout.String(), "[SAVE]  main-1.js") {
		t.Fatalf("output did not show actual filename: %s", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(output, "other.js")); err != nil {
		t.Fatal("remaining input not downloaded")
	}
}

func crawlFixtures() map[string]fixture {
	return map[string]fixture{
		"https://example.com/":                         {contentType: "text/html", body: `<html><script src=/app.js></script><a href="/pages/about.html#top">About</a><a href="/pages/about.html">Again</a><img src="/ignored.png"><script src="https://foreign.example/out.js"></script><a href="https://example.com.evil.example/trap.js">Bad</a><a href="/">cycle</a></html>`},
		"https://example.com/app.js":                   {contentType: "text/javascript", body: "app"},
		"https://example.com/pages/about.html":         {contentType: "text/html; charset=utf-8", body: `<base href="/assets/"><script src=second.JS?v=1&amp;x=2></script><a href="/">cycle</a>`},
		"https://example.com/assets/second.JS?v=1&x=2": {contentType: "text/javascript", body: "second"},
	}
}

func TestCrawlFiltersLinksAndPreservesNames(t *testing.T) {
	for _, extension := range []string{".js", ".js,.html"} {
		t.Run(extension, func(t *testing.T) {
			client, requests := fixtureClient(t, crawlFixtures())
			output := t.TempDir()
			args := []string{"-u", "example.com", "--crawl", "-e", extension, "-p", "-o", output}
			if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
				t.Fatal(err)
			}
			if len(*requests) != 4 {
				t.Errorf("unexpected crawl requests: %v", *requests)
			}
			want := []string{"example.com-app.js", "example.com-assets-second-qeb2d24dd95d3.JS"}
			if extension == ".js,.html" {
				want = []string{"example.com-app.js", "example.com-assets-second-qeb2d24dd95d3.JS", "example.com-index.html", "example.com-pages-about.html"}
			}
			if got := directoryNames(t, output); !reflect.DeepEqual(got, want) {
				t.Errorf("saved=%v want=%v", got, want)
			}
		})
	}
}

func TestCrawlLimits(t *testing.T) {
	for _, tc := range []struct {
		flag, value string
		requests    int
	}{{"-depth", "0", 1}, {"-depth", "1", 3}, {"-max-urls", "2", 2}} {
		t.Run(tc.flag+tc.value, func(t *testing.T) {
			client, requests := fixtureClient(t, crawlFixtures())
			args := []string{"-u", "example.com", "--crawl", "-e", ".js", "-o", t.TempDir(), tc.flag, tc.value}
			if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
				t.Fatal(err)
			}
			if len(*requests) != tc.requests {
				t.Errorf("got %d requests: %v", len(*requests), *requests)
			}
		})
	}
}

func TestCrawlRedirectCannotLeaveScope(t *testing.T) {
	for _, destination := range []string{"https://foreign.example/main.js", "https://example.com:8443/main.js", "http://example.com/main.js", "https://example-user@example.com/main.js"} {
		client, requests := fixtureClient(t, map[string]fixture{"https://example.com/": {status: 302, location: destination}})
		args := []string{"--crawl", "-u", "example.com", "-o", t.TempDir()}
		if err := execute(args, strings.NewReader(""), io.Discard, io.Discard, client); err == nil {
			t.Errorf("out-of-scope redirect accepted: %s", destination)
		}
		if len(*requests) != 1 {
			t.Errorf("followed unsafe redirect: %v", *requests)
		}
	}
}

func TestCrawlUpgradeAndRedirectRelativeLinks(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"http://example.com/":               {status: 302, location: "https://example.com/pages/start"},
		"https://example.com/pages/start":   {contentType: "text/html", body: `<script src="main.js"></script><script src="http://example.com/unsafe.js"></script>`},
		"https://example.com/pages/main.js": {body: "ok", contentType: "text/javascript"},
	})
	output := t.TempDir()
	if err := execute([]string{"--crawl", "--basename", "-u", "http://example.com", "-e", ".js", "-o", output}, strings.NewReader(""), io.Discard, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 3 {
		t.Errorf("requests=%v", *requests)
	}
	got, _ := os.ReadFile(filepath.Join(output, "main.js"))
	if string(got) != "ok" {
		t.Fatalf("relative URL after redirect failed: %q", got)
	}
}

func TestCrawlLargeHTMLAndErrorsAreBoundedAndRedacted(t *testing.T) {
	for _, page := range []fixture{
		{contentType: "text/html", body: strings.Repeat("x", maxHTMLBytes+1)},
		{status: 404, body: "unavailable"},
	} {
		output := t.TempDir()
		client, _ := fixtureClient(t, map[string]fixture{"https://example.com/?private=example-placeholder": page})
		var stderr bytes.Buffer
		err := execute([]string{"--crawl", "-u", "https://example.com/?private=example-placeholder", "-o", output}, strings.NewReader(""), io.Discard, &stderr, client)
		if err == nil {
			t.Fatal("response error ignored")
		}
		if strings.Contains(stderr.String(), "example-placeholder") {
			t.Fatal("query value disclosed")
		}
		if len(directoryNames(t, output)) != 0 {
			t.Fatal("failed response left files")
		}
	}
}

func TestDiscoveryDoesNotSpendLimitOnExcludedReferences(t *testing.T) {
	page := mustURL(t, "https://example.com/")
	markup := `<script>const fake = '<a href="/fake.js">';</script><!-- <a href=/comment.js> -->`
	for i := 0; i < 20; i++ {
		markup += fmt.Sprintf(`<img src="/image%d.png"><script src="https://foreign.example/%d.js"></script>`, i, i)
	}
	markup += `<script src="real.js?a=1&amp;b=2"></script><base href="/assets/">`
	links, err := extractLinks([]byte(markup), page, crawlScope{seed: page}, []string{".js"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].String() != "https://example.com/assets/real.js?a=1&b=2" {
		t.Fatalf("unexpected discovery: %v", links)
	}
}

func TestCLIValidationAndRequestErrorsDoNotDiscloseQuery(t *testing.T) {
	const raw = "https://example.com/main.js?private=example-placeholder"
	var out, stderr bytes.Buffer
	err := execute([]string{"-timeout", raw, "-u", "example.com"}, strings.NewReader(""), &out, &stderr, nil)
	if err == nil || strings.Contains(err.Error()+stderr.String()+out.String(), "example-placeholder") {
		t.Fatal("invalid-option diagnostics disclosed argument")
	}
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { return nil, fmt.Errorf("transport failed: %s", r.URL) })}
	err = execute([]string{"-u", raw, "-o", t.TempDir()}, strings.NewReader(""), &out, &stderr, client)
	if err == nil || strings.Contains(err.Error()+stderr.String()+out.String(), "example-placeholder") {
		t.Fatal("batch request diagnostics disclosed query")
	}
}

func TestExcludedExtensionsNormalizeAndOverrideIncludes(t *testing.T) {
	o, err := parseOptions([]string{"-u", "example.com", "-e", ".js,.css", "-ex", " CSS,.MAP,css "}, io.Discard)
	if err != nil || !reflect.DeepEqual(o.exclusions, []string{".css", ".map"}) {
		t.Fatalf("exclusions were not normalized: %v %v", o.exclusions, err)
	}
	if o.matchesSave(mustURL(t, "https://example.com/style.CSS?version=1"), false) {
		t.Fatal("-e overrode an explicit exclusion")
	}
}

func TestDirectExtensionExclusionsApplyToURLsAndLists(t *testing.T) {
	for _, list := range []bool{false, true} {
		for _, include := range []bool{false, true} {
			t.Run(fmt.Sprintf("list=%t/include=%t", list, include), func(t *testing.T) {
				const allowed = "https://example.com/app.JS?file=style.css"
				client, requests := fixtureClient(t, map[string]fixture{allowed: {body: "sample"}})
				output := t.TempDir()
				args := []string{"--basename", "-ex", "CSS,.map", "-o", output}
				if include {
					args = append(args, "-e", ".js,.css,.map")
				}
				urls := []string{"https://example.com/style.CSS?version=1", "https://example.com/main.js.map", allowed}
				input := ""
				if list {
					args = append(args, "-l", "-")
					input = strings.Join(urls, "\n")
				} else {
					for _, raw := range urls {
						args = append(args, "-u", raw)
					}
				}
				var stdout bytes.Buffer
				if err := execute(args, strings.NewReader(input), &stdout, io.Discard, client); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(*requests, []string{allowed}) {
					t.Fatalf("excluded URLs were fetched: %v", *requests)
				}
				entries, err := os.ReadDir(output)
				if err != nil || len(entries) != 1 || entries[0].Name() != "app.JS" {
					t.Fatal("excluded files were saved or the allowed file was lost")
				}
				assertSummary(t, stdout.String(), "Summary: 1 downloaded, 0 skipped as duplicates, 0 failed")
			})
		}
	}
}

func TestCrawlExcludedHTMLStillDiscoversJavaScript(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://example.com/index.html": {contentType: "text/html", body: `<link href="/style.css"><a href="/about.html">About</a>`},
		"https://example.com/about.html": {contentType: "text/html", body: `<script src="/app.js"></script>`},
		"https://example.com/app.js":     {body: "sample"},
	})
	output := t.TempDir()
	var stdout bytes.Buffer
	args := []string{"--basename", "-u", "example.com/index.html", "--crawl", "-e", ".js,.css,.html", "-ex", ".css,.html", "-o", output}
	if err := execute(args, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 3 {
		t.Fatalf("HTML discovery or exclusions failed: %v", *requests)
	}
	entries, err := os.ReadDir(output)
	if err != nil || len(entries) != 1 || entries[0].Name() != "app.js" {
		t.Fatal("excluded HTML was saved or its JavaScript was not discovered")
	}
	assertSummary(t, stdout.String(), "Summary: 1 downloaded, 0 skipped as duplicates, 0 failed")
}

func TestExcludedLinksDoNotConsumeCrawlLimit(t *testing.T) {
	markup := ""
	for index := 0; index < 10; index++ {
		markup += fmt.Sprintf(`<link href="/style-%d.css">`, index)
	}
	markup += `<script src="/app.js"></script>`
	client, requests := fixtureClient(t, map[string]fixture{
		"https://example.com/":       {contentType: "text/html", body: markup},
		"https://example.com/app.js": {body: "sample"},
	})
	var stdout bytes.Buffer
	args := []string{"-u", "example.com", "--crawl", "--max-urls", "2", "-ex", ".css", "-o", t.TempDir()}
	if err := execute(args, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 2 || (*requests)[1] != "https://example.com/app.js" {
		t.Fatalf("excluded links displaced the allowed file: %v", *requests)
	}
	assertSummary(t, stdout.String(), "Summary: 2 downloaded, 0 skipped as duplicates, 0 failed")
}

func TestExcludedCrawlSeedsAndPreviewMakeNoRequests(t *testing.T) {
	client, requests := fixtureClient(t, nil)
	var stdout bytes.Buffer
	if err := execute([]string{"-u", "example.com/style.CSS", "--crawl", "-ex", "css", "-o", t.TempDir()}, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	assertSummary(t, stdout.String(), "Summary: 0 downloaded, 0 skipped as duplicates, 0 failed")
	stdout.Reset()
	if err := execute([]string{"--basename", "-u", "example.com/style.css", "-u", "example.com/app.js", "-ex", ".css", "-name"}, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "app.js\n" || len(*requests) != 0 {
		t.Fatal("exclusions were not applied to crawl seeds or filename preview")
	}
}

func TestExcludedRedirectTargetsAreNotRequestedOrFailed(t *testing.T) {
	for _, crawl := range []bool{false, true} {
		t.Run(fmt.Sprintf("crawl=%t", crawl), func(t *testing.T) {
			client, requests := fixtureClient(t, map[string]fixture{
				"https://example.com/start": {status: 302, location: "/style.CSS?version=1"},
			})
			args := []string{"-u", "example.com/start", "-ex", ".css", "-o", t.TempDir()}
			if crawl {
				args = append(args, "--crawl")
			}
			var stdout bytes.Buffer
			if err := execute(args, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
				t.Fatal(err)
			}
			if len(*requests) != 1 {
				t.Fatal("redirect exclusion did not prevent the destination request")
			}
			assertSummary(t, stdout.String(), "Summary: 0 downloaded, 0 skipped as duplicates, 0 failed")
		})
	}
}

func TestExcludedHTMLRedirectIsUsedOnlyForDiscovery(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://example.com/start.js":  {status: 302, location: "/page.html"},
		"https://example.com/page.html": {contentType: "text/html", body: `<script src="/app.js"></script>`},
		"https://example.com/app.js":    {body: "sample"},
	})
	output := t.TempDir()
	var stdout bytes.Buffer
	if err := execute([]string{"--basename", "-u", "example.com/start.js", "--crawl", "-ex", ".html", "-o", output}, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(output)
	if err != nil || len(entries) != 1 || entries[0].Name() != "app.js" || len(*requests) != 3 {
		t.Fatal("redirected HTML was saved or its links were not discovered")
	}
	assertSummary(t, stdout.String(), "Summary: 1 downloaded, 0 skipped as duplicates, 0 failed")
}

func TestMultipleCrawlSeeds(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://one.example/":        {contentType: "text/html", body: `<script src="/main.js"></script>`},
		"https://one.example/main.js": {body: "one"},
		"https://two.example/":        {contentType: "text/html", body: `<script src="/main.js"></script>`},
		"https://two.example/main.js": {body: "two"},
	})
	output := t.TempDir()
	err := execute([]string{"--crawl", "-p", "-e", ".js", "-u", "one.example", "-u", "two.example", "-o", output}, strings.NewReader(""), io.Discard, io.Discard, client)
	if err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 4 {
		t.Fatalf("requests=%v", *requests)
	}
	for name, want := range map[string]string{"one.example-main.js": "one", "two.example-main.js": "two"} {
		got, err := os.ReadFile(filepath.Join(output, name))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}
