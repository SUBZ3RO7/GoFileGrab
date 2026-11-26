package app

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

const maxHTMLBytes = 8 << 20
const maxDiscoveredURLBytes = 1 << 20
const maxRetainedCrawlURLBytes = 16 << 20

func parseDetachedReference(raw string) (*url.URL, error) {
	if len(raw) > maxURLBytes {
		return nil, errors.New("HTML URL reference exceeds the 16 KiB limit")
	}
	// A trimmed short reference may still share a multi-megabyte attribute
	// allocation. Parsed host/query fields must not keep that allocation alive.
	return url.Parse(strings.Clone(raw))
}

func matchesExtension(u *url.URL, extensions []string, isHTML bool) bool {
	if len(extensions) == 0 {
		return true
	}
	for _, extension := range extensions {
		if strings.HasSuffix(strings.ToLower(u.Path), extension) {
			return true
		}
		// HTML routes such as / and /about remain useful with -e .html.
		if isHTML && (extension == ".html" || extension == ".htm") && filepath.Ext(u.Path) == "" {
			return true
		}
	}
	return false
}

func (o options) excludesSave(u *url.URL, isHTML bool) bool {
	return len(o.exclusions) > 0 && matchesExtension(u, o.exclusions, isHTML)
}

func (o options) matchesSave(u *url.URL, isHTML bool) bool {
	return matchesExtension(u, o.extensions, isHTML) && !o.excludesSave(u, isHTML)
}

func (o options) excludesRequest(u *url.URL) bool {
	// Crawl pages remain available for discovery, even when excluded from saving.
	return o.excludesSave(u, false) && (!o.crawl || !isCrawlPage(u))
}

func effectivePort(u *url.URL) string {
	if u.Port() != "" {
		return u.Port()
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// normalizeHost lowercases a host and drops a leading "www.", so example.com and
// www.example.com count as the same site.
func normalizeHost(host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if rest, ok := strings.CutPrefix(host, "www."); ok && strings.Contains(rest, ".") {
		return rest
	}
	return host
}

// crawlScope decides which URLs a crawl may visit. The starting host and its
// www/non-www twin are always in scope. Subdomains and other hosts need
// --subdomains or --allow-host.
type crawlScope struct {
	seed       *url.URL
	hosts      []string // normalized; "*.name" matches name and its subdomains
	subdomains bool
}

func (o options) scope(seed *url.URL) crawlScope {
	return crawlScope{seed: seed, hosts: o.allowHosts, subdomains: o.subdomains}
}

func (s crawlScope) hostAllowed(host string) bool {
	target := normalizeHost(host)
	base := normalizeHost(s.seed.Hostname())
	if target == base || (s.subdomains && strings.HasSuffix(target, "."+base)) {
		return true
	}
	for _, allowed := range s.hosts {
		if name, wildcard := strings.CutPrefix(allowed, "*."); wildcard {
			if target == name || strings.HasSuffix(target, "."+name) {
				return true
			}
		} else if target == allowed {
			return true
		}
	}
	return false
}

func (s crawlScope) allows(target *url.URL) bool {
	if _, err := parseURL(target.String()); err != nil {
		return false
	}
	if !s.hostAllowed(target.Hostname()) {
		return false
	}
	seed := s.seed
	if seed.Scheme == target.Scheme && effectivePort(seed) == effectivePort(target) {
		return true
	}
	return seed.Scheme == "http" && effectivePort(seed) == "80" && target.Scheme == "https" && effectivePort(target) == "443"
}

func scopedClient(client *http.Client, scope crawlScope) *http.Client {
	scoped := *client
	scoped.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		// Always keep TLS/userinfo/redirect-count checks even for injected clients.
		if err := newClient(client.Timeout).CheckRedirect(req, via); err != nil {
			return err
		}
		if client.CheckRedirect != nil {
			if err := client.CheckRedirect(req, via); err != nil {
				return err
			}
		}
		if !scope.allows(req.URL) {
			return errRedirectScope
		}
		return nil
	}
	return &scoped
}

// extractLinks tokenizes HTML, including unquoted attributes and escaped entities.
// The output and tokenizer buffer are bounded independently of the page's links.
func extractLinks(body []byte, page *url.URL, scope crawlScope, extensions []string, limit int, exclusions ...string) ([]*url.URL, error) {
	z := html.NewTokenizer(bytes.NewReader(body))
	z.SetMaxBuf(maxHTMLBytes)
	base := page
	// Resolve against the first base element, even when it appears after a link.
	baseFound := false
	for !baseFound {
		typeOfToken := z.Next()
		if typeOfToken == html.ErrorToken {
			break
		}
		if typeOfToken != html.StartTagToken && typeOfToken != html.SelfClosingTagToken {
			continue
		}
		token := z.Token()
		if token.Data != "base" {
			continue
		}
		for _, attr := range token.Attr {
			if attr.Key == "href" {
				raw := strings.TrimSpace(attr.Val)
				if len(raw) > maxURLBytes {
					return nil, errors.New("HTML base URL exceeds the 16 KiB limit")
				}
				ref, err := parseDetachedReference(raw)
				if err == nil {
					resolved := page.ResolveReference(ref)
					if len(resolved.String()) > maxURLBytes {
						return nil, errors.New("resolved HTML base URL exceeds the 16 KiB limit")
					}
					base = resolved
					baseFound = true
				}
				break
			}
		}
	}
	z = html.NewTokenizer(bytes.NewReader(body))
	z.SetMaxBuf(maxHTMLBytes)
	collector := newLinkCollector(base, page, scope, extensions, exclusions, limit)
	for {
		switch z.Next() {
		case html.ErrorToken:
			if !errors.Is(z.Err(), io.EOF) {
				return nil, errors.New("cannot parse HTML links")
			}
			return collector.links, nil
		case html.StartTagToken, html.SelfClosingTagToken:
			for _, raw := range tagReferences(z.Token()) {
				done, err := collector.add(raw)
				if err != nil {
					return nil, err
				}
				if done {
					return collector.links, nil
				}
			}
		}
	}
}

// tagReferences lists the URL references in one start tag: links, sources,
// responsive image sets, lazy-load attributes, posters and meta refreshes.
func tagReferences(token html.Token) []string {
	if token.Data == "base" {
		return nil
	}
	var refs []string
	refresh := false
	content := ""
	for _, attr := range token.Attr {
		switch {
		case attr.Key == "href" || attr.Key == "src" || attr.Key == "poster" || attr.Key == "data-src" ||
			(token.Data == "object" && attr.Key == "data"):
			refs = append(refs, attr.Val)
		case attr.Key == "srcset" || attr.Key == "data-srcset":
			refs = append(refs, srcsetURLs(attr.Val)...)
		case token.Data == "meta" && attr.Key == "http-equiv":
			refresh = strings.EqualFold(strings.TrimSpace(attr.Val), "refresh")
		case token.Data == "meta" && attr.Key == "content":
			content = attr.Val
		}
	}
	if refresh {
		// content="5; url=/next"
		if i := strings.Index(strings.ToLower(content), "url="); i >= 0 {
			refs = append(refs, strings.Trim(strings.TrimSpace(content[i+4:]), `"'`))
		}
	}
	return refs
}

// srcsetURLs returns the URL of each comma-separated candidate in a srcset value.
func srcsetURLs(value string) []string {
	var urls []string
	for _, candidate := range strings.Split(value, ",") {
		if fields := strings.Fields(candidate); len(fields) > 0 {
			urls = append(urls, fields[0])
		}
	}
	return urls
}

// linkCollector applies the same limits and scope rules to links found in HTML,
// CSS and sitemaps.
type linkCollector struct {
	base, page    *url.URL
	scope         crawlScope
	extensions    []string
	exclusions    []string
	limit         int
	links         []*url.URL
	seen          map[string]bool
	retainedBytes int
}

func newLinkCollector(base, page *url.URL, scope crawlScope, extensions, exclusions []string, limit int) *linkCollector {
	return &linkCollector{base: base, page: page, scope: scope, extensions: extensions, exclusions: exclusions, limit: limit, seen: make(map[string]bool)}
}

// add records one reference. It reports true once the link limit is reached.
func (c *linkCollector) add(raw string) (bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "#") || len(raw) > maxURLBytes {
		return false, nil
	}
	ref, err := parseDetachedReference(raw)
	if err != nil {
		return false, nil
	}
	u := c.base.ResolveReference(ref)
	u.Fragment, u.RawFragment = "", ""
	u.Host = strings.ToLower(u.Host)
	key := u.String()
	if len(key) > maxURLBytes {
		return false, nil
	}
	if c.page.Scheme == "https" && u.Scheme == "http" {
		return false, nil
	}
	if !c.scope.allows(u) || !shouldVisit(u, c.extensions, c.exclusions...) || c.seen[key] {
		return false, nil
	}
	if len(key) > maxDiscoveredURLBytes-c.retainedBytes {
		return false, errors.New("link metadata exceeds the 1 MiB limit")
	}
	c.retainedBytes += len(key)
	c.seen[key] = true
	c.links = append(c.links, u)
	return len(c.links) >= c.limit, nil
}

// cssReference matches url(...) and @import "..." references.
var cssReference = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]*)"|'([^']*)'|([^)\s"']+))\s*\)|@import\s+["']([^"']+)["']`)

// extractCSSLinks finds fonts, images and imported stylesheets in a CSS file.
// It scans one match at a time, so memory does not grow with the match count.
func extractCSSLinks(body []byte, page *url.URL, scope crawlScope, extensions []string, limit int, exclusions ...string) ([]*url.URL, error) {
	collector := newLinkCollector(page, page, scope, extensions, exclusions, limit)
	for rest := body; len(rest) > 0; {
		loc := cssReference.FindSubmatchIndex(rest)
		if loc == nil {
			break
		}
		for group := 1; group <= 4; group++ {
			if start := loc[2*group]; start >= 0 {
				done, err := collector.add(string(rest[start:loc[2*group+1]]))
				if err != nil {
					return nil, err
				}
				if done {
					return collector.links, nil
				}
				break
			}
		}
		rest = rest[loc[1]:]
	}
	return collector.links, nil
}

func shouldVisit(u *url.URL, extensions []string, exclusions ...string) bool {
	if isCrawlPage(u) {
		return true
	}
	// Stylesheets are read for fonts and images unless -ex excludes them, even
	// when -e would not save them.
	if strings.EqualFold(filepath.Ext(u.Path), ".css") && (len(exclusions) == 0 || !matchesExtension(u, exclusions, false)) {
		return true
	}
	return matchesExtension(u, extensions, false) &&
		(len(exclusions) == 0 || !matchesExtension(u, exclusions, false))
}

func isCrawlPage(u *url.URL) bool {
	switch strings.ToLower(filepath.Ext(u.Path)) {
	case "", ".html", ".htm", ".php", ".asp", ".aspx", ".jsp":
		return true
	}
	return false
}

type crawlItem struct {
	u     *url.URL
	depth int
}

type crawlState struct {
	// False reserves an enqueued URL; true records a completed/attempted URL.
	urls     map[string]bool
	urlBytes int
}

func (s *crawlState) reserve(key string) bool {
	if _, known := s.urls[key]; known {
		return true
	}
	if len(key) > maxRetainedCrawlURLBytes-s.urlBytes {
		return false
	}
	s.urls[key] = false
	s.urlBytes += len(key)
	return true
}

func crawlSite(client *http.Client, seed *url.URL, o options, stdout, stderr io.Writer, state *crawlState, summary *runSummary) error {
	scope := o.scope(seed)
	client = scopedClient(client, scope)
	if !state.reserve(seed.String()) {
		err := errors.New("crawl URL metadata exceeds the 16 MiB run limit")
		o.ui.begin("Crawl seed excluded by URL metadata limit")
		o.ui.failure("Crawl seed", err)
		summary.failed++
		o.ui.finish(summary)
		return err
	}
	queue := []crawlItem{{seed, 0}}
	queued := map[string]bool{seed.String(): true}
	failures, requested := 0, 0
	limited := false
	metadataLimited := false
	enqueue := func(links []*url.URL, depth int) {
		for _, link := range links {
			key := link.String()
			if !scope.allows(link) || !shouldVisit(link, o.extensions, o.exclusions...) || queued[key] || state.urls[key] {
				continue
			}
			if len(queued) >= o.maxURLs {
				limited = true
				continue
			}
			if !state.reserve(key) {
				metadataLimited = true
				continue
			}
			queued[key] = true
			queue = append(queue, crawlItem{link, depth})
			o.ui.queue(1)
		}
	}
	if o.sitemap && o.depth >= 1 {
		o.ui.phase("Reading sitemap")
		links, err := sitemapLinks(client, seed, scope, o)
		if err != nil {
			o.ui.note("No readable sitemap at /sitemap.xml; crawling links only.")
		} else {
			o.ui.trace(fmt.Sprintf("Found %d eligible sitemap URLs", len(links)))
			enqueue(links, 1)
		}
	}
	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		key := item.u.String()
		if state.urls[key] {
			o.ui.queue(-1)
			continue
		}
		state.urls[key] = true
		requested++
		o.ui.begin(fmt.Sprintf("Crawl request %d: %s", requested, safeOrigin(item.u)))
		links, finalURL, err := crawlURL(client, item.u, scope, o, stdout, summary, item.depth < o.depth)
		if err != nil {
			// Query values and paths are deliberately absent from diagnostics.
			o.ui.failure(fmt.Sprintf("Crawl request %d", requested), err)
			o.manifest.addFailure(item.u, err)
			failures++
			summary.failed++
		}
		o.ui.finish(summary)
		if finalURL != nil {
			finalKey := finalURL.String()
			if state.reserve(finalKey) {
				state.urls[finalKey] = true
			} else {
				metadataLimited = true
			}
		}
		if item.depth >= o.depth {
			continue
		}
		enqueue(links, item.depth+1)
	}
	if limited {
		o.ui.limit(o.maxURLs)
	}
	if metadataLimited {
		o.ui.note("Crawl URL metadata limit reached (16 MiB); remaining links skipped.")
	}
	if failures > 0 {
		return fmt.Errorf("%d crawl request(s) failed", failures)
	}
	return nil
}

func crawlURL(client *http.Client, u *url.URL, scope crawlScope, o options, stdout io.Writer, summary *runSummary, discover bool) ([]*url.URL, *url.URL, error) {
	resp, err := fetch(client, u)
	if errors.Is(err, errExtensionExcluded) {
		o.ui.trace("Redirect destination excluded by -ex")
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	finalURL := resp.Request.URL
	reader := bufio.NewReader(resp.Body)
	contentType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if contentType == "" {
		sample, _ := reader.Peek(512)
		contentType, _, _ = mime.ParseMediaType(http.DetectContentType(sample))
	}
	isHTML := contentType == "text/html" || contentType == "application/xhtml+xml"
	var body io.Reader = reader
	var links []*url.URL
	if contentType == "text/css" && discover {
		// A stylesheet over the limit is still saved, just not searched.
		data, err := io.ReadAll(io.LimitReader(reader, maxHTMLBytes+1))
		if err != nil {
			return nil, finalURL, fmt.Errorf("cannot read CSS response: %w", err)
		}
		body = io.MultiReader(bytes.NewReader(data), reader)
		if len(data) <= maxHTMLBytes {
			o.ui.phase("Parsing CSS")
			links, err = extractCSSLinks(data, finalURL, scope, o.extensions, o.maxURLs+1, o.exclusions...)
			if err != nil {
				return nil, finalURL, err
			}
			o.ui.trace(fmt.Sprintf("Found %d eligible CSS references", len(links)))
		}
	}
	if isHTML {
		data, err := io.ReadAll(io.LimitReader(reader, maxHTMLBytes+1))
		if err != nil {
			return nil, finalURL, fmt.Errorf("cannot read HTML response: %w", err)
		}
		if len(data) > maxHTMLBytes {
			return nil, finalURL, errors.New("HTML page exceeds 8 MiB crawl limit")
		}
		if discover {
			o.ui.phase("Parsing HTML")
			links, err = extractLinks(data, finalURL, scope, o.extensions, o.maxURLs+1, o.exclusions...)
			if err != nil {
				return nil, finalURL, err
			}
			o.ui.trace(fmt.Sprintf("Found %d eligible HTML links", len(links)))
		} else {
			o.ui.trace("Depth limit reached; HTML link extraction skipped")
		}
		body = bytes.NewReader(data)
	}
	if !o.matchesSave(u, isHTML) || o.excludesSave(finalURL, isHTML) {
		o.ui.trace("Response used for discovery only; excluded from saved files by extension filters")
		return links, finalURL, nil
	}
	name, err := buildName(u, o.naming(), resp.Header.Get("Content-Disposition"), contentType)
	if err != nil {
		return links, finalURL, err
	}
	o.ui.phase("Checking files")
	savedPath, n, duplicate, digest, err := saveBodyDigestWithMode(body, filepath.Join(o.output, name), o.dedupMode())
	if err != nil {
		return links, finalURL, err
	}
	summary.recordSave(duplicate, n)
	o.manifest.addSaved(u, finalURL, savedPath, n, duplicate, digest)
	o.ui.save(savedPath, n, duplicate)
	return links, finalURL, nil
}

const maxSitemapFiles = 10

// sitemapLinks reads /sitemap.xml on the seed's origin, following sitemap
// indexes to at most maxSitemapFiles files. Only the first file must exist.
func sitemapLinks(client *http.Client, seed *url.URL, scope crawlScope, o options) ([]*url.URL, error) {
	first := &url.URL{Scheme: seed.Scheme, Host: seed.Host, Path: "/sitemap.xml"}
	files := []*url.URL{first}
	collector := newLinkCollector(first, first, scope, o.extensions, o.exclusions, o.maxURLs)
	for i := 0; i < len(files) && i < maxSitemapFiles; i++ {
		resp, err := fetch(client, files[i])
		if err != nil {
			if i == 0 {
				return nil, err
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxHTMLBytes+1))
		resp.Body.Close()
		if err != nil || len(data) > maxHTMLBytes {
			if i == 0 {
				return nil, errors.New("sitemap unreadable or too large")
			}
			continue
		}
		decoder := xml.NewDecoder(bytes.NewReader(data))
		decoder.Strict = false
		isIndex := false
		for {
			token, err := decoder.Token()
			if err != nil {
				break
			}
			element, ok := token.(xml.StartElement)
			if !ok {
				continue
			}
			switch element.Name.Local {
			case "sitemapindex":
				isIndex = true
			case "loc":
				var loc string
				if decoder.DecodeElement(&loc, &element) != nil {
					continue
				}
				loc = strings.TrimSpace(loc)
				if isIndex {
					ref, err := parseDetachedReference(loc)
					if err != nil || len(files) >= maxSitemapFiles {
						continue
					}
					if next := files[i].ResolveReference(ref); scope.allows(next) {
						files = append(files, next)
					}
				} else if done, err := collector.add(loc); err != nil {
					return nil, err
				} else if done {
					return collector.links, nil
				}
			}
		}
	}
	return collector.links, nil
}
