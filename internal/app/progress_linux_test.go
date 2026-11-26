package app

import (
	"bytes"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestInteractiveProgressHelper(t *testing.T) {
	if os.Getenv("GOFILEGRAB_PROGRESS_HELPER") != "1" {
		t.Skip("PTY helper")
	}
	client, _ := fixtureClient(t, map[string]fixture{
		"https://example.com/one.js": {body: "first"},
		"https://example.com/two.js": {body: "other"},
	})
	base := client.Transport
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		time.Sleep(300 * time.Millisecond)
		return base.RoundTrip(r)
	})
	args := []string{"-u", "example.com/one.js", "-u", "example.com/two.js", "-o", t.TempDir()}
	switch os.Getenv("GOFILEGRAB_PROGRESS_MODE") {
	case "quiet":
		args = append(args, "--quiet")
	case "no-progress":
		args = append(args, "--no-progress")
	}
	if err := execute(args, strings.NewReader(""), os.Stdout, os.Stderr, client); err != nil {
		t.Fatal(err)
	}
	// A stopped spinner must not write after execute has printed its summary.
	time.Sleep(150 * time.Millisecond)
}

func TestProgressInRealTerminalAndOutputModes(t *testing.T) {
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("util-linux script is unavailable")
	}
	for _, mode := range []string{"normal", "quiet", "no-progress"} {
		t.Run(mode, func(t *testing.T) {
			quoted := "'" + strings.ReplaceAll(os.Args[0], "'", "'\"'\"'") + "'"
			command := exec.Command(script, "-q", "-e", "-c", quoted+" -test.run=^TestInteractiveProgressHelper$ -test.timeout=10s", "/dev/null")
			command.Env = append(os.Environ(), "GOFILEGRAB_PROGRESS_HELPER=1", "GOFILEGRAB_PROGRESS_MODE="+mode, "TERM=xterm-256color", "COLUMNS=80", "NO_COLOR=1")
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("PTY run failed: %v: %s", err, output)
			}
			clear := []byte("\r\x1b[2K")
			if mode == "normal" {
				if !bytes.Contains(output, clear) || !bytes.Contains(output, []byte("⠙")) || !bytes.Contains(output, []byte("1 done")) || !bytes.Contains(output, []byte("1 queued")) {
					t.Fatalf("live progress did not animate or count URLs: %q", output)
				}
				if bytes.LastIndex(output, clear) > bytes.Index(output, []byte("\n  SUMMARY")) {
					t.Fatal("spinner continued after summary")
				}
			} else if bytes.Contains(output, clear) {
				t.Fatalf("spinner enabled in %s mode", mode)
			}
			if mode == "quiet" && (bytes.Contains(output, []byte("[SAVE]")) || bytes.Contains(output, []byte("GoFileGrab"))) {
				t.Fatal("quiet mode emitted ordinary output")
			}
			if !bytes.Contains(output, []byte("Bytes saved")) || !bytes.Contains(output, []byte("Elapsed")) {
				t.Fatal("PTY run lost final summary")
			}
		})
	}
}
