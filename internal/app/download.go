// gofilegrab downloads files, optionally preserving their hostname in the name.
package app

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var unsafeFilename = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

const maxURLBytes = 16 << 10

func parseURL(raw string) (*url.URL, error) {
	if len(raw) > maxURLBytes {
		return nil, errors.New("URL exceeds the 16 KiB limit")
	}
	u, err := url.Parse(strings.Clone(raw))
	if err != nil {
		return nil, errors.New("invalid URL")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Opaque != "" {
		return nil, errors.New("provide a full http:// or https:// URL")
	}
	if u.User != nil {
		return nil, errors.New("URLs with embedded usernames or passwords are not supported")
	}
	if len(u.String()) > maxURLBytes {
		return nil, errors.New("encoded URL exceeds the 16 KiB limit")
	}
	return u, nil
}

func newClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// net/http creates this header from the previous complete URL.
			// Never forward private paths or query values as redirect metadata.
			defer func() { stripReferer(req) }()
			if len(via) >= 10 {
				return errRedirectLimit
			}
			validated, err := parseURL(req.URL.String())
			if err != nil {
				return errRedirectInvalid
			}
			// Detach redirect URL fields from potentially large header buffers.
			req.URL = validated
			if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme == "http" {
				return errRedirectDowngrade
			}
			return nil
		},
	}
}

func download(client *http.Client, u *url.URL, outputPath string) (string, int64, bool, error) {
	resp, err := fetch(client, u)
	if err != nil {
		return "", 0, false, err
	}
	defer resp.Body.Close()
	return saveBody(resp.Body, outputPath)
}

// savedFile describes a completed download.
type savedFile struct {
	path      string
	size      int64
	duplicate bool
	digest    []byte
	finalURL  *url.URL
}

// downloadNamed names the file after the response arrives, so Content-Disposition
// and Content-Type can improve the name.
func downloadNamed(client *http.Client, u *url.URL, dir string, naming nameOptions, dedup dedupMode) (savedFile, error) {
	resp, err := fetch(client, u)
	if err != nil {
		return savedFile{}, err
	}
	defer resp.Body.Close()
	name, err := buildName(u, naming, resp.Header.Get("Content-Disposition"), resp.Header.Get("Content-Type"))
	if err != nil {
		return savedFile{}, err
	}
	path, n, duplicate, digest, err := saveNamedBody(resp.Body, dir, name, dedup)
	return savedFile{path, n, duplicate, digest, resp.Request.URL}, err
}

// openNamedDirectory creates URL-derived directories one component at a time.
// A root handle confines traversal to the requested output directory, and
// existing symlinks or non-directories are rejected before each descent.
func openNamedDirectory(outputDir, relativeDir string) (*os.Root, error) {
	if !filepath.IsLocal(relativeDir) {
		return nil, errors.New("invalid destination directory")
	}
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return nil, errors.New("cannot open output directory")
	}
	for _, part := range strings.Split(relativeDir, string(filepath.Separator)) {
		if part == "." {
			continue
		}
		info, err := root.Lstat(part)
		if errors.Is(err, os.ErrNotExist) {
			if err := root.Mkdir(part, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				root.Close()
				return nil, errors.New("cannot create destination directory")
			}
			info, err = root.Lstat(part)
		}
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			root.Close()
			return nil, errors.New("destination path contains a symlink or non-directory")
		}
		next, err := root.OpenRoot(part)
		root.Close()
		if err != nil {
			return nil, errors.New("cannot open destination directory")
		}
		root = next
	}
	return root, nil
}

func saveNamedBody(body io.Reader, outputDir, relativeName string, mode dedupMode) (string, int64, bool, []byte, error) {
	if !filepath.IsLocal(relativeName) {
		return "", 0, false, nil, errors.New("invalid destination filename")
	}
	outputPath := filepath.Join(outputDir, relativeName)
	if filepath.Dir(relativeName) == "." {
		return saveBodyDigestWithMode(body, outputPath, mode)
	}
	root, err := openNamedDirectory(outputDir, filepath.Dir(relativeName))
	if err != nil {
		return "", 0, false, nil, err
	}
	defer root.Close()
	return saveBodyDigestInRoot(body, root, outputPath, mode)
}

func numberedPath(outputPath string, number int) (string, error) {
	if number == 0 {
		return outputPath, nil
	}
	name := filepath.Base(outputPath)
	extension := nameExtension(name)
	name = strings.TrimSuffix(name, extension) + fmt.Sprintf("-%d", number) + extension
	if len(name) > 255 {
		return "", errors.New("numbered filename exceeds filesystem name limit")
	}
	return filepath.Join(filepath.Dir(outputPath), name), nil
}

func fetch(client *http.Client, u *url.URL) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("cannot create download request")
	}
	req.Header.Set("User-Agent", "gofilegrab/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyRequestError(err, false)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	resp.Body = &checkedBody{ReadCloser: resp.Body}
	return resp, nil
}

func saveBody(body io.Reader, outputPath string) (string, int64, bool, error) {
	path, n, duplicate, _, err := saveBodyDigest(body, outputPath)
	return path, n, duplicate, err
}

func saveBodyDigest(body io.Reader, outputPath string) (string, int64, bool, []byte, error) {
	return saveBodyDigestWithMode(body, outputPath, dedupAll)
}

func saveBodyDigestWithMode(body io.Reader, outputPath string, mode dedupMode) (string, int64, bool, []byte, error) {
	root, err := os.OpenRoot(filepath.Dir(outputPath))
	if err != nil {
		return "", 0, false, nil, errors.New("cannot open destination directory")
	}
	defer root.Close()
	return saveBodyDigestInRoot(body, root, outputPath, mode)
}

func saveBodyDigestInRoot(body io.Reader, root *os.Root, outputPath string, mode dedupMode) (string, int64, bool, []byte, error) {
	tempName := ".gofilegrab-" + rand.Text() + ".part"
	tmp, err := root.OpenFile(tempName, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", 0, false, nil, errors.New("cannot create download file in destination directory")
	}
	defer root.Remove(tempName)
	defer tmp.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), body)
	if err != nil {
		var request *requestError
		if errors.As(err, &request) {
			return "", 0, false, nil, fmt.Errorf("%w; partial file removed", err)
		}
		return "", 0, false, nil, errors.New("download interrupted or disk write failed; partial file removed")
	}
	if err := tmp.Close(); err != nil {
		return "", 0, false, nil, errors.New("cannot finish writing download")
	}
	// Compare and publish under the output directory's publication lock.
	unlock, err := lockPublication(root)
	if err != nil {
		return "", 0, false, nil, err
	}
	defer unlock()
	// Scan the output directory before publishing, rescanning on a name race.
	blocked := make(map[int]bool)
	for {
		candidate, duplicate, err := selectDestination(root, filepath.Base(outputPath), n, hash.Sum(nil), blocked, mode)
		if err != nil {
			return "", 0, false, nil, err
		}
		if duplicate {
			return filepath.Join(filepath.Dir(outputPath), candidate), n, true, hash.Sum(nil), nil
		}
		err = publishNoReplace(root, tempName, candidate)
		if err == nil {
			return filepath.Join(filepath.Dir(outputPath), candidate), n, false, hash.Sum(nil), nil
		}
		// Some platforms report access denied for an existing directory or
		// symlink. Check the directory entry itself without following symlinks.
		_, statErr := root.Lstat(candidate)
		if errors.Is(err, os.ErrExist) || statErr == nil {
			// Also handle filesystem aliases not recognized by the directory
			// listing, without repeatedly selecting the same occupied spelling.
			identical, compareErr := identicalFile(root, candidate, n, hash.Sum(nil))
			if compareErr != nil {
				return "", 0, false, nil, compareErr
			}
			if identical {
				return filepath.Join(filepath.Dir(outputPath), candidate), n, true, hash.Sum(nil), nil
			}
			number, _ := familyNumber(filepath.Base(outputPath), candidate)
			blocked[number] = true
			continue
		}
		return "", 0, false, nil, errors.New("cannot save file; check directory permissions and free space")
	}
}

// publishNoReplace prefers an atomic hard link. Some output filesystems do not
// support hard links; on those, an exclusive copy still avoids overwriting an
// existing path. A failed copy removes the incomplete destination.
func publishNoReplace(root *os.Root, tempName, candidate string) error {
	if err := root.Link(tempName, candidate); err == nil || errors.Is(err, os.ErrExist) {
		return err
	} else if _, statErr := root.Lstat(candidate); !errors.Is(statErr, os.ErrNotExist) {
		return err
	}
	return copyNoReplace(root, tempName, candidate)
}

func copyNoReplace(root *os.Root, tempName, candidate string) error {
	source, err := root.OpenFile(tempName, comparisonOpenFlags(), 0)
	if err != nil {
		return err
	}
	defer source.Close()
	destination, err := root.OpenFile(candidate, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	created, statErr := destination.Stat()
	_, copyErr := io.Copy(destination, source)
	closeErr := destination.Close()
	if statErr == nil && copyErr == nil && closeErr == nil {
		return nil
	}
	// The exclusive open reserved this path. Remove it only while it still
	// identifies the file we created, so a replacement is not deleted.
	if current, err := root.Lstat(candidate); err == nil && statErr == nil && os.SameFile(created, current) {
		if err := root.Remove(candidate); err != nil {
			return errors.New("cannot remove incomplete saved file")
		}
	}
	return errors.New("cannot finish copying saved file")
}

func reportSave(out io.Writer, path string, n int64, duplicate bool) {
	color := colorEnabled(out)
	if duplicate {
		fmt.Fprintf(out, "  %s  Same content as %s  %s\n", paint("[SKIP]", consoleCyan, color), displayFilename(path), paint("("+formatBytes(n)+")", consoleMuted, color))
		return
	}
	fmt.Fprintf(out, "  %s  %s  %s\n", paint("[SAVE]", consoleGreen, color), displayFilename(path), paint("("+formatBytes(n)+")", consoleMuted, color))
}
