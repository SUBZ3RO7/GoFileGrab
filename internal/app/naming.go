package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"mime"
	"net/url"
	"path/filepath"
	"strings"
)

// nameOptions controls how a URL becomes a filename.
type nameOptions struct {
	preserve    bool // prefix the hostname and include the URL path
	keepPath    bool // include the URL path without the hostname
	directories bool // save hostname and URL path as separate directories
}

func (o options) naming() nameOptions {
	return nameOptions{preserve: o.preserveNames(), keepPath: o.keepPath, directories: o.directories}
}

// Flat source-aware names are the default. -p keeps the explicit form
// available; the other flags select alternate layouts.
func (o options) preserveNames() bool {
	return o.preserve || o.directories || (!o.basename && !o.keepPath)
}

// Each URL component stays within one filesystem path element. Long elements
// retain their tail and a hash so a single URL segment cannot exceed the usual
// filesystem name limit.
func treeComponent(raw string) string {
	component := unsafeFilename.ReplaceAllString(raw, "-")
	if strings.Trim(component, ".-") == "" {
		component = "_"
	}
	component = finalizeName(component)
	if len(component) > 240 {
		sum := sha256.Sum256([]byte(component))
		component = hex.EncodeToString(sum[:4]) + "-" + component[len(component)-231:]
		component = finalizeName(component)
	}
	return component
}

// typeExtensions maps response types to an extension for names without one.
// A fixed table keeps names identical across platforms. text/plain and
// application/octet-stream are left out because they say nothing useful.
var typeExtensions = map[string]string{
	"text/html":                ".html",
	"application/xhtml+xml":    ".html",
	"text/css":                 ".css",
	"text/javascript":          ".js",
	"application/javascript":   ".js",
	"application/x-javascript": ".js",
	"application/json":         ".json",
	"application/xml":          ".xml",
	"text/xml":                 ".xml",
	"application/pdf":          ".pdf",
	"application/zip":          ".zip",
	"image/svg+xml":            ".svg",
	"image/png":                ".png",
	"image/jpeg":               ".jpg",
	"image/gif":                ".gif",
	"image/webp":               ".webp",
}

var windowsReserved = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
	"com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
	"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

func mediaType(header string) string {
	mt, _, err := mime.ParseMediaType(header)
	if err != nil {
		return ""
	}
	return mt
}

// dispositionName returns a sanitized filename from a Content-Disposition
// header, or "" when there is none. Any directory part is discarded.
func dispositionName(header string) string {
	if header == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(header)
	if err != nil && len(params) == 0 {
		return ""
	}
	name := params["filename"]
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = unsafeFilename.ReplaceAllString(name, "-")
	if strings.Trim(name, ".-") == "" {
		return ""
	}
	return name
}

// finalizeName avoids names Windows cannot create: trailing dots are dropped
// and reserved device names such as CON or NUL are prefixed.
func finalizeName(name string) string {
	name = strings.TrimRight(name, ".")
	stem := name
	if i := strings.IndexByte(name, '.'); i >= 0 {
		stem = name[:i]
	}
	if windowsReserved[strings.ToLower(stem)] {
		name = "_" + name
	}
	return name
}

// buildName creates the saved filename. disposition and contentType come from
// the response and may be empty, as they are in --name previews.
func buildName(u *url.URL, n nameOptions, disposition, contentType string) (string, error) {
	// The hostname keeps its dots so the source stays readable:
	// app.example.com-static-js-osinfo.js.
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" {
		host += "-" + port
	}
	escaped := u.EscapedPath()
	split := strings.LastIndex(escaped, "/") + 1
	base, err := url.PathUnescape(escaped[split:])
	if err != nil {
		return "", errors.New("invalid URL filename")
	}
	base = unsafeFilename.ReplaceAllString(base, "-")
	if served := dispositionName(disposition); served != "" {
		base = served
	}
	typ := mediaType(contentType)
	if strings.Trim(base, ".-") == "" {
		if typeExtensions[typ] == ".html" {
			base = "index"
		} else {
			base = "download"
		}
	}
	if !strings.Contains(base, ".") {
		base += typeExtensions[typ]
	}
	if n.preserve && (u.RawQuery != "" || u.ForceQuery) {
		// Keep query values out of filenames while distinguishing versioned URLs.
		sum := sha256.Sum256([]byte("?" + u.RawQuery))
		extension := nameExtension(base)
		base = strings.TrimSuffix(base, extension) + "-q" + hex.EncodeToString(sum[:6]) + extension
	}
	if n.directories {
		parts := []string{treeComponent(host)}
		for _, raw := range strings.Split(escaped[:split], "/") {
			if raw == "" {
				continue
			}
			segment, err := url.PathUnescape(raw)
			if err != nil {
				return "", errors.New("invalid URL directory")
			}
			parts = append(parts, treeComponent(segment))
		}
		parts = append(parts, treeComponent(base))
		return filepath.Join(parts...), nil
	}

	var parts []string
	if n.preserve {
		parts = append(parts, unsafeFilename.ReplaceAllString(host, "-"))
	}
	// -p records where a file came from, so it includes the path as well.
	includePath := n.keepPath || n.preserve
	if includePath {
		for _, raw := range strings.Split(escaped[:split], "/") {
			segment, err := url.PathUnescape(raw)
			if err != nil {
				return "", errors.New("invalid URL filename")
			}
			segment = unsafeFilename.ReplaceAllString(segment, "-")
			if strings.Trim(segment, ".-") != "" {
				parts = append(parts, segment)
			}
		}
	}
	parts = append(parts, base)
	name := strings.Join(parts, "-")
	if len(name) > 240 {
		if !includePath {
			return "", errors.New("generated filename exceeds 240 bytes; use a shorter URL filename")
		}
		// Keep the end of the path, where the file's own name and extension
		// are, and add a short hash of the full name so names stay distinct.
		sum := sha256.Sum256([]byte(name))
		name = hex.EncodeToString(sum[:4]) + "-" + name[len(name)-231:]
	}
	return finalizeName(name), nil
}

// filenameFor returns the name implied by the URL alone.
func filenameFor(u *url.URL, preserve bool) (string, error) {
	return buildName(u, nameOptions{preserve: preserve}, "", "")
}
