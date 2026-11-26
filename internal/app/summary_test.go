package app

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func assertSummary(t *testing.T, output, want string) {
	t.Helper()
	const heading = "\n  SUMMARY\n"
	if strings.Count(output, heading) != 1 {
		t.Fatalf("expected one final summary, got:\n%s", output)
	}
	var downloaded, duplicates, failed int
	if _, err := fmt.Sscanf(want, "Summary: %d downloaded, %d skipped as duplicates, %d failed", &downloaded, &duplicates, &failed); err != nil {
		t.Fatal(err)
	}
	section := strings.SplitN(output, heading, 2)[1]
	for label, count := range map[string]int{"Downloaded": downloaded, "Skipped duplicates": duplicates, "Failed": failed} {
		pattern := regexp.MustCompile(`(?m)^ +` + regexp.QuoteMeta(label) + ` +([0-9]+)[ \t]*$`)
		matches := pattern.FindAllStringSubmatch(section, -1)
		if len(matches) != 1 || matches[0][1] != strconv.Itoa(count) {
			t.Fatalf("expected %q, got:\n%s", want, output)
		}
	}
	if !regexp.MustCompile(`(?m)^ +Bytes saved +[0-9.]+ [A-Za-z]+$`).MatchString(section) {
		t.Fatal("summary is missing saved bytes")
	}
	if !regexp.MustCompile(`(?s)\n +Elapsed +[^\n]+\n\s*$`).MatchString(section) {
		t.Fatal("elapsed time is not the final summary row")
	}
}

func TestSummaryForMixedURLList(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://one.example/main.js":     {body: "same"},
		"https://two.example/copy.js":     {body: "same"},
		"https://three.example/main.js":   {body: "diff"},
		"https://four.example/missing.js": {status: 404},
	})
	list := "one.example/main.js\ntwo.example/copy.js\nthree.example/main.js\nfour.example/missing.js\nfive.example/filtered.css\none.example/main.js#again\n"
	// Capture the combined terminal stream so the summary must follow errors too.
	var stdout bytes.Buffer
	err := execute([]string{"--basename", "-l", "-", "-e", ".js", "-o", t.TempDir()}, strings.NewReader(list), &stdout, &stdout, client)
	if err == nil {
		t.Fatal("failed URL did not set failure status")
	}
	assertSummary(t, stdout.String(), "Summary: 2 downloaded, 1 skipped as duplicates, 1 failed")
	if len(*requests) != 4 {
		t.Fatalf("unexpected requests: %v", *requests)
	}
	if !strings.Contains(stdout.String(), "[SAVE]  main-1.js") {
		t.Fatal("numbered file was not saved")
	}
}

func TestSummaryAggregatesCrawlRequestsWithoutDoubleCountingSeeds(t *testing.T) {
	client, requests := fixtureClient(t, map[string]fixture{
		"https://one.example/":            {contentType: "text/html", body: `<script src="/main.js"></script><script src="/main.js#again"></script><script src="/copy.js"></script><script src="/unique.js"></script><script src="/missing.js"></script><script src="/missing2.js"></script><img src="/filtered.png">`},
		"https://one.example/main.js":     {body: "same"},
		"https://one.example/copy.js":     {body: "same"},
		"https://one.example/unique.js":   {body: "diff"},
		"https://one.example/missing.js":  {status: 404},
		"https://one.example/missing2.js": {status: 500},
		"https://two.example/":            {status: 503},
	})
	var stdout, stderr bytes.Buffer
	err := execute([]string{"--crawl", "--basename", "-u", "one.example", "-u", "two.example", "-e", ".js", "-o", t.TempDir()}, strings.NewReader(""), &stdout, &stderr, client)
	if err == nil {
		t.Fatal("crawl failures did not set failure status")
	}
	assertSummary(t, stdout.String(), "Summary: 2 downloaded, 1 skipped as duplicates, 3 failed")
	if len(*requests) != 7 {
		t.Fatalf("unexpected requests: %v", *requests)
	}
}

func TestSummaryCountsOnlyCurrentRun(t *testing.T) {
	client, _ := fixtureClient(t, map[string]fixture{"https://example.com/main.js": {body: "same"}})
	dir := t.TempDir()
	for _, want := range []string{
		"Summary: 1 downloaded, 0 skipped as duplicates, 0 failed",
		"Summary: 0 downloaded, 1 skipped as duplicates, 0 failed",
	} {
		var stdout bytes.Buffer
		if err := execute([]string{"-u", "example.com/main.js", "-o", dir}, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
			t.Fatal(err)
		}
		assertSummary(t, stdout.String(), want)
	}
}

func TestSummaryCountsInterruptedDownloadOnce(t *testing.T) {
	for _, crawl := range []bool{false, true} {
		dir := t.TempDir()
		args := []string{"-u", "example.com/main.js", "-o", dir}
		if crawl {
			args = append(args, "--crawl")
		}
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/javascript"}}, Body: io.NopCloser(&truncatedReader{}), Request: r}, nil
		})}
		var stdout bytes.Buffer
		if err := execute(args, strings.NewReader(""), &stdout, io.Discard, client); err == nil {
			t.Fatal("interrupted download succeeded")
		}
		assertSummary(t, stdout.String(), "Summary: 0 downloaded, 0 skipped as duplicates, 1 failed")
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("partial output remained: %v %v", entries, err)
		}
	}
}

func TestSummaryWhenAllFilesAreFiltered(t *testing.T) {
	client, requests := fixtureClient(t, nil)
	var stdout bytes.Buffer
	if err := execute([]string{"-u", "example.com/main.css", "-e", ".js", "-o", t.TempDir()}, strings.NewReader(""), &stdout, io.Discard, client); err != nil {
		t.Fatal(err)
	}
	assertSummary(t, stdout.String(), "Summary: 0 downloaded, 0 skipped as duplicates, 0 failed")
	if len(*requests) != 0 {
		t.Fatal("filtered URL was requested")
	}
}

func TestHelpPreviewAndInvalidInputsDoNotPrintDownloadSummary(t *testing.T) {
	client, requests := fixtureClient(t, nil)
	for _, args := range [][]string{{"-h"}, {"-name", "-u", "example.com/main.js"}, {"-u", "ftp://example.com/main.js"}} {
		var stdout bytes.Buffer
		execute(args, strings.NewReader(""), &stdout, io.Discard, client)
		if strings.Contains(stdout.String(), "SUMMARY") {
			t.Fatal("non-download command printed a download summary")
		}
	}
	if len(*requests) != 0 {
		t.Fatal("non-download command made a request")
	}
}
