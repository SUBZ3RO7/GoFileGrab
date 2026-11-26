package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

type progressState struct {
	phase                                        string
	processed, queued, saved, duplicates, failed int
}

// One owned goroutine animates the terminal. Snapshot updates and writes share a
// mutex, and close waits for the goroutine before the final summary is printed.
type runUI struct {
	mu                              sync.Mutex
	out                             io.Writer
	stdout, stderr                  io.Writer
	outputDir                       string
	enabled, active, quiet, verbose bool
	directories                     bool
	state                           progressState
	frame                           int
	stop, done                      chan struct{}
	once                            sync.Once
}

type progressWriter struct {
	base io.Writer
	ui   *runUI
}

func (w *progressWriter) originalWriter() io.Writer { return w.base }
func (w *progressWriter) Write(data []byte) (int, error) {
	w.ui.mu.Lock()
	defer w.ui.mu.Unlock()
	if w.ui.active {
		w.ui.clearLocked()
	}
	n, err := w.base.Write(data)
	if w.ui.active {
		w.ui.renderLocked()
	}
	return n, err
}

func newRunUI(stdout, stderr io.Writer, o options, queued int) *runUI {
	p := &runUI{out: stderr, quiet: o.quiet, verbose: o.verbose, outputDir: o.output, directories: o.directories, state: progressState{phase: "Starting", queued: queued}, stop: make(chan struct{}), done: make(chan struct{})}
	p.stdout = &progressWriter{stdout, p}
	p.stderr = &progressWriter{stderr, p}
	p.enabled = terminalOutput(stderr) && !o.quiet && !o.noProgress
	if !p.enabled {
		close(p.done)
		return p
	}
	p.active = true
	p.mu.Lock()
	p.renderLocked()
	p.mu.Unlock()
	go func() {
		defer close(p.done)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				p.mu.Lock()
				p.frame++
				p.renderLocked()
				p.mu.Unlock()
			case <-p.stop:
				p.mu.Lock()
				p.clearLocked()
				p.active = false
				p.mu.Unlock()
				return
			}
		}
	}()
	return p
}

func (p *runUI) clearLocked() { fmt.Fprint(p.out, "\r\x1b[2K") }
func (p *runUI) renderLocked() {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	s := p.state
	line := fmt.Sprintf("  %s  %s | %d done, %d queued | %d saved, %d dup, %d failed", frames[p.frame%len(frames)], s.phase, s.processed, s.queued, s.saved, s.duplicates, s.failed)
	width := 80
	if columns, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && columns >= 20 {
		width = columns
	}
	runes := []rune(line)
	if len(runes) >= width {
		line = string(runes[:width-4]) + "..."
	}
	fmt.Fprintf(p.out, "\r\x1b[2K%s", paint(line, consoleCyan, colorEnabled(p.out)))
}
func (p *runUI) close()             { p.once.Do(func() { close(p.stop); <-p.done }) }
func (p *runUI) phase(phase string) { p.mu.Lock(); p.state.phase = phase; p.mu.Unlock() }
func (p *runUI) queue(delta int) {
	p.mu.Lock()
	p.state.queued += delta
	if p.state.queued < 0 {
		p.state.queued = 0
	}
	p.mu.Unlock()
}
func (p *runUI) begin(label string) { p.queue(-1); p.phase("Fetching"); p.trace(label) }
func (p *runUI) finish(s *runSummary) {
	p.mu.Lock()
	p.state.processed++
	p.state.saved = s.downloaded
	p.state.duplicates = s.duplicates
	p.state.failed = s.failed
	p.state.phase = "Processing"
	p.mu.Unlock()
}
func (p *runUI) save(path string, n int64, duplicate bool) {
	if !p.quiet {
		name := filepath.Base(path)
		if p.directories {
			if relative, err := filepath.Rel(p.outputDir, path); err == nil && filepath.IsLocal(relative) {
				name = filepath.ToSlash(relative)
			}
		}
		reportSave(p.stdout, name, n, duplicate)
	}
}
func (p *runUI) failure(label string, err error) { printFailure(p.stderr, label, err) }
func (p *runUI) limit(maxURLs int) {
	if !p.quiet {
		printLimit(p.stderr, maxURLs)
	}
}
func (p *runUI) note(message string) {
	if !p.quiet {
		fmt.Fprintf(p.stderr, "  %s  %s\n", paint("[NOTE]", consoleYellow, colorEnabled(p.stderr)), message)
	}
}
func (p *runUI) trace(message string) {
	if p.verbose {
		fmt.Fprintf(p.stderr, "  %s  %s\n", paint("[INFO]", consoleMuted, colorEnabled(p.stderr)), message)
	}
}

func formatDuration(d time.Duration) string {
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return d.Round(time.Second).String()
}
