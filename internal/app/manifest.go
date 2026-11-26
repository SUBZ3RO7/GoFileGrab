package app

import (
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// manifestEntry records what happened to one requested URL.
type manifestEntry struct {
	URL      string `json:"url"`
	FinalURL string `json:"final_url,omitempty"`
	File     string `json:"file,omitempty"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256,omitempty"`
	Status   string `json:"status"` // saved, duplicate or failed
	Error    string `json:"error,omitempty"`
}

// manifest appends one row per URL to a CSV or JSON Lines file. A nil manifest
// ignores every call, so callers need no checks.
type manifest struct {
	file  *os.File
	csv   *csv.Writer
	jsonl bool
	err   error
}

// openManifest opens path for appending, creating it when missing. Existing
// content is never replaced. Names ending in .jsonl or .ndjson use JSON Lines;
// anything else is CSV.
func openManifest(path string) (*manifest, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, errors.New("cannot open manifest file")
	}
	m := &manifest{file: file}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jsonl", ".ndjson":
		m.jsonl = true
	default:
		m.csv = csv.NewWriter(file)
		if info, err := file.Stat(); err == nil && info.Size() == 0 {
			m.csv.Write([]string{"url", "final_url", "file", "size", "sha256", "status", "error"})
			m.csv.Flush()
			m.err = m.csv.Error()
		}
	}
	return m, nil
}

// spreadsheetSafe stops spreadsheet programs from running cell text as a formula.
func spreadsheetSafe(cell string) string {
	if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
		return "'" + cell
	}
	return cell
}

func (m *manifest) add(e manifestEntry) {
	if m == nil || m.err != nil {
		return
	}
	if m.jsonl {
		line, err := json.Marshal(e)
		if err == nil {
			_, err = m.file.Write(append(line, '\n'))
		}
		m.err = err
		return
	}
	m.csv.Write([]string{
		spreadsheetSafe(e.URL), spreadsheetSafe(e.FinalURL), spreadsheetSafe(e.File),
		strconv.FormatInt(e.Size, 10), e.SHA256, e.Status, spreadsheetSafe(e.Error),
	})
	m.csv.Flush()
	m.err = m.csv.Error()
}

func (m *manifest) addSaved(requested, final *url.URL, outputDir, path string, n int64, duplicate bool, digest []byte) {
	if m == nil {
		return
	}
	relative, err := filepath.Rel(outputDir, path)
	if err != nil || !filepath.IsLocal(relative) {
		relative = filepath.Base(path)
	}
	entry := manifestEntry{URL: requested.String(), File: filepath.ToSlash(relative), Size: n, SHA256: hex.EncodeToString(digest), Status: "saved"}
	if final != nil && final.String() != entry.URL {
		entry.FinalURL = final.String()
	}
	if duplicate {
		entry.Status = "duplicate"
	}
	m.add(entry)
}

func (m *manifest) addFailure(requested *url.URL, err error) {
	if m == nil {
		return
	}
	m.add(manifestEntry{URL: requested.String(), Status: "failed", Error: err.Error()})
}

// close reports whether every row was written.
func (m *manifest) close() error {
	if m == nil {
		return nil
	}
	err := m.file.Close()
	if m.err != nil {
		return m.err
	}
	return err
}
