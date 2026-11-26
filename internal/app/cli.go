package app

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type stringList []string

func (s *stringList) String() string         { return strings.Join(*s, ", ") }
func (s *stringList) Set(value string) error { *s = append(*s, value); return nil }

type options struct {
	urls, lists                                     stringList
	output                                          string
	preserve, basename, directories, crawl, preview bool
	keepPath, subdomains, sitemap                   bool
	allowHosts                                      []string
	manifestPath                                    string
	manifest                                        *manifest
	dedup                                           string
	extensions, exclusions                          []string
	timeout                                         time.Duration
	depth, maxURLs                                  int
	quiet, verbose, noProgress, followRedirects     bool
	ui                                              *runUI
}

func parseOptions(args []string, out io.Writer) (options, error) {
	var o options
	var extensions, exclusions, allowHosts string
	f := flag.NewFlagSet("gofilegrab", flag.ContinueOnError)
	f.SetOutput(out)
	f.Var(&o.urls, "u", "URL to download or crawl; repeat for multiple URLs (HTTPS assumed)")
	f.Var(&o.lists, "l", "file with one URL per line; use - for stdin; repeat for multiple lists")
	f.StringVar(&o.output, "o", ".", "output directory (created if needed)")
	f.BoolVar(&o.preserve, "p", false, "use the default hostname-and-path filename, for example example.com-assets-app.js")
	f.BoolVar(&o.basename, "basename", false, "save only the URL filename, without its hostname or parent path")
	f.BoolVar(&o.directories, "od", false, "save under hostname and URL path directories, for example example.com/assets/app.js")
	f.BoolVar(&o.directories, "directories", false, "save under hostname and URL path directories, for example example.com/assets/app.js")
	f.BoolVar(&o.keepPath, "keep-path", false, "include the URL path without the hostname, for example assets-js-app.js")
	f.StringVar(&allowHosts, "allow-host", "", "comma-separated extra hosts a crawl may visit, for example cdn.example.com or *.example.com")
	f.StringVar(&o.manifestPath, "manifest", "", "append a CSV (or .jsonl) record of every URL, saved file and hash to this file")
	f.StringVar(&o.dedup, "dedup", "auto", "duplicate scope: auto (name with source-aware filenames, otherwise all), name, or all")
	f.BoolVar(&o.sitemap, "sitemap", false, "also read /sitemap.xml on each starting website to find pages")
	f.BoolVar(&o.subdomains, "subdomains", false, "let a crawl visit subdomains of the starting host")
	f.BoolVar(&o.crawl, "crawl", false, "follow HTML links and file references on each starting website")
	f.StringVar(&extensions, "e", "", "comma-separated extensions to save, for example .js,.html (default: all)")
	f.StringVar(&exclusions, "ex", "", "comma-separated extensions to exclude, for example .css,.map (overrides -e)")
	f.BoolVar(&o.preview, "name", false, "preview preferred filenames without network requests (numbers chosen when saving)")
	f.DurationVar(&o.timeout, "timeout", 2*time.Minute, "timeout per request, including its body")
	f.IntVar(&o.depth, "depth", 5, "maximum crawl link depth; seed is depth 0")
	f.IntVar(&o.maxURLs, "max-urls", 500, "maximum unique URLs scheduled per crawl seed (excluding redirects)")
	f.BoolVar(&o.followRedirects, "fr", true, "follow redirects (use -fr=false to disable)")
	f.BoolVar(&o.quiet, "quiet", false, "only show errors and the final summary")
	f.BoolVar(&o.quiet, "q", false, "alias for --quiet")
	f.BoolVar(&o.verbose, "verbose", false, "show safe request diagnostics")
	f.BoolVar(&o.verbose, "v", false, "alias for --verbose")
	f.BoolVar(&o.noProgress, "no-progress", false, "disable the interactive spinner")
	f.Usage = func() { printHelp(out, false) }
	// The flag package stops at the first positional argument, so options after a
	// URL (gofilegrab URL -p) would be read as URLs. Parse again after each run
	// of positional URLs. Everything after "--" stays positional.
	rest := args
	for {
		if err := f.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return o, flag.ErrHelp
			}
			// Flag parser errors may include user-provided argument values.
			return o, errors.New("invalid command options; use -h for help")
		}
		consumed := len(rest) - f.NArg()
		rest = f.Args()
		if consumed > 0 && args[len(args)-len(rest)-1] == "--" {
			o.urls = append(o.urls, rest...)
			break
		}
		for len(rest) > 0 && (rest[0] == "-" || !strings.HasPrefix(rest[0], "-")) {
			o.urls = append(o.urls, rest[0])
			rest = rest[1:]
		}
		if len(rest) == 0 {
			break
		}
	}
	if o.quiet && o.verbose {
		return o, errors.New("--quiet and --verbose cannot be combined")
	}
	if len(o.urls) == 0 && len(o.lists) == 0 {
		return o, errors.New("provide -u URL, -l FILE, or a positional URL; use -h for help")
	}
	if o.timeout <= 0 || o.depth < 0 || o.maxURLs < 1 {
		return o, errors.New("timeout and max-urls must be positive; depth must be zero or greater")
	}
	if (allowHosts != "" || o.subdomains || o.sitemap) && !o.crawl {
		return o, errors.New("--allow-host, --subdomains and --sitemap require --crawl")
	}
	if o.preview && o.manifestPath != "" {
		return o, errors.New("-name cannot be combined with --manifest; previews save nothing")
	}
	if o.preview && o.crawl {
		return o, errors.New("-name cannot be combined with --crawl; discovering links requires network requests")
	}
	if o.dedup != "auto" && o.dedup != "name" && o.dedup != "all" {
		return o, errors.New("--dedup must be auto, name, or all")
	}
	if o.basename && (o.preserve || o.keepPath) {
		return o, errors.New("--basename cannot be combined with -p or --keep-path")
	}
	if o.directories && (o.basename || o.preserve || o.keepPath) {
		return o, errors.New("-od cannot be combined with -p, --basename or --keep-path")
	}
	if strings.TrimSpace(o.output) == "" {
		return o, errors.New("output directory cannot be empty")
	}
	if strings.Contains(o.output, "://") {
		return o, errors.New("output location must be a filesystem directory")
	}
	var err error
	if o.extensions, err = parseExtensions(extensions); err != nil {
		return o, err
	}
	if o.exclusions, err = parseExtensions(exclusions); err != nil {
		return o, err
	}
	if o.allowHosts, err = parseHosts(allowHosts); err != nil {
		return o, err
	}
	return o, nil
}

func parseHosts(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var result []string
	for _, host := range strings.Split(raw, ",") {
		host = strings.ToLower(strings.TrimSpace(host))
		name := strings.TrimPrefix(host, "*.")
		if name == "" || strings.ContainsAny(name, "/\\?#@:*[] \t\r\n") || strings.HasPrefix(name, ".") || strings.Contains(name, "..") {
			return nil, errors.New("--allow-host takes comma-separated hostnames such as cdn.example.com or *.example.com")
		}
		result = append(result, normalizeHost(host))
	}
	return result, nil
}

func parseExtensions(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var result []string
	seen := make(map[string]bool)
	for _, extension := range strings.Split(raw, ",") {
		extension = strings.ToLower(strings.TrimSpace(extension))
		if !strings.HasPrefix(extension, ".") {
			extension = "." + extension
		}
		if strings.Trim(extension, ".-_") == "" || strings.ContainsAny(extension, "/\\?# \t\r\n") || unsafeFilename.MatchString(extension) {
			return nil, errors.New("extensions must be comma-separated suffixes such as .js,.html")
		}
		if !seen[extension] {
			result = append(result, extension)
			seen[extension] = true
		}
	}
	return result, nil
}

func userURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") && !strings.HasPrefix(raw, "/") {
		raw = "https://" + raw
	}
	u, err := parseURL(raw)
	if err != nil {
		return nil, err
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment, u.RawFragment = "", ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u, nil
}

func readURLList(reader io.Reader) ([]string, error) {
	var result []string
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line != "" && !strings.HasPrefix(line, "#") {
			result = append(result, line)
		}
	}
	if scanner.Err() != nil {
		return nil, errors.New("cannot read URL list; check line length and input file")
	}
	return result, nil
}

func collectURLs(o options, stdin io.Reader) ([]*url.URL, error) {
	rawURLs := []string{}
	stdinUsed := false
	readStdin := func() ([]string, error) {
		if stdinUsed {
			return nil, errors.New("standard input may only be used once")
		}
		stdinUsed = true
		return readURLList(stdin)
	}
	for _, raw := range o.urls {
		if raw == "-" {
			list, err := readStdin()
			if err != nil {
				return nil, err
			}
			rawURLs = append(rawURLs, list...)
		} else {
			rawURLs = append(rawURLs, raw)
		}
	}
	for _, filename := range o.lists {
		var list []string
		var err error
		if filename == "-" {
			list, err = readStdin()
		} else {
			file, openErr := os.Open(filename)
			if openErr != nil {
				return nil, errors.New("cannot open URL list file")
			}
			list, err = readURLList(file)
			file.Close()
		}
		if err != nil {
			return nil, err
		}
		rawURLs = append(rawURLs, list...)
	}
	seen := make(map[string]bool)
	var result []*url.URL
	for i, raw := range rawURLs {
		u, err := userURL(raw)
		if err != nil {
			return nil, fmt.Errorf("URL entry %d: %w", i+1, err)
		}
		if !seen[u.String()] {
			result = append(result, u)
			seen[u.String()] = true
		}
	}
	if len(result) == 0 {
		return nil, errors.New("no URLs found in input")
	}
	return result, nil
}

type runSummary struct {
	downloaded, duplicates, failed int
	bytesSaved                     int64
	started                        time.Time
	elapsed                        time.Duration
}

func (s *runSummary) recordSave(duplicate bool, n int64) {
	if duplicate {
		s.duplicates++
	} else {
		s.downloaded++
		s.bytesSaved += n
	}
}

func (s *runSummary) print(out io.Writer) {
	color := colorEnabled(out)
	fmt.Fprintf(out, "\n  %s\n  %s\n", paint("SUMMARY", consoleBold, color), paint(strings.Repeat("-", 32), consoleMuted, color))
	for _, row := range []struct {
		label string
		count int
		style string
	}{
		{"Downloaded", s.downloaded, consoleGreen},
		{"Skipped duplicates", s.duplicates, consoleCyan},
		{"Failed", s.failed, consoleRed},
	} {
		style := row.style
		if row.count == 0 {
			style = consoleMuted
		}
		fmt.Fprintf(out, "    %-20s %s\n", row.label, paint(fmt.Sprintf("%5d", row.count), style, color))
	}
	fmt.Fprintf(out, "    %-20s %s\n", "Bytes saved", formatBytes(s.bytesSaved))
	fmt.Fprintf(out, "    %-20s %s\n", "Elapsed", formatDuration(s.elapsed))
	fmt.Fprintln(out)
}

// Each failed URL is already reported in the run. Keep a failing exit status
// without printing another aggregate error after the final summary.
type runFailure struct{ inputs int }

var errManifestWrite = errors.New("manifest file could not be fully written")

func finishManifest(m *manifest, stderr io.Writer, resultErr error) error {
	if err := m.close(); err != nil {
		printFailure(stderr, "", errManifestWrite)
		return errors.Join(resultErr, errManifestWrite)
	}
	return resultErr
}

func (e *runFailure) Error() string {
	return fmt.Sprintf("%d input(s) failed; see errors above", e.inputs)
}

func execute(args []string, stdin io.Reader, stdout, stderr io.Writer, client *http.Client) (resultErr error) {
	// Parse errors and help go to a buffer first so malformed arguments cannot
	// print a sensitive URL through flag's default diagnostics.
	var help strings.Builder
	o, err := parseOptions(args, &help)
	if errors.Is(err, flag.ErrHelp) {
		printHelp(stdout, colorEnabled(stdout))
		return nil
	}
	if err != nil {
		return err
	}
	targets, err := collectURLs(o, stdin)
	if err != nil {
		return err
	}
	if client == nil {
		client = newClient(o.timeout)
	}
	if !o.preview {
		if err := os.MkdirAll(o.output, 0700); err != nil {
			return errors.New("cannot create output directory")
		}
	}
	var summary runSummary
	if !o.preview {
		queued := 0
		for _, target := range targets {
			if (o.crawl && !o.excludesRequest(target)) || (!o.crawl && o.matchesSave(target, false)) {
				queued++
			}
		}
		if o.manifestPath != "" {
			if o.manifest, err = openManifest(o.manifestPath); err != nil {
				return err
			}
			defer func() { resultErr = finishManifest(o.manifest, stderr, resultErr) }()
		}
		summary.started = time.Now()
		o.ui = newRunUI(stdout, stderr, o, queued)
		client = configuredClient(client, o, o.ui)
		if !o.quiet {
			printRunHeader(o.ui.stdout, o, len(targets))
		}
		defer func() { o.ui.close(); summary.elapsed = time.Since(summary.started); summary.print(o.ui.stdout) }()
	}
	failed := 0
	seen := &crawlState{urls: make(map[string]bool)}
	for i, target := range targets {
		if o.crawl {
			if o.excludesRequest(target) {
				o.ui.trace(fmt.Sprintf("Input %d excluded by -ex", i+1))
				continue
			}
			if err := crawlSite(client, target, o, stdout, stderr, seen, &summary); err != nil {
				failed++
			}
			continue
		}
		if !o.matchesSave(target, false) {
			if o.ui != nil {
				o.ui.trace(fmt.Sprintf("Input %d excluded by extension filter", i+1))
			}
			continue
		}
		if o.ui != nil {
			o.ui.begin(fmt.Sprintf("Input %d: %s", i+1, safeOrigin(target)))
		}
		// Check the URL-based name first so a bad name fails before any request.
		name, err := buildName(target, o.naming(), "", "")
		if err == nil && o.preview {
			fmt.Fprintln(stdout, filepath.Join(o.output, name))
			continue
		}
		var result savedFile
		if err == nil {
			result, err = downloadNamed(client, target, o.output, o.naming(), o.dedupMode())
		}
		if errors.Is(err, errExtensionExcluded) {
			o.ui.trace("Redirect destination excluded by -ex")
			o.ui.finish(&summary)
			continue
		}
		if err != nil {
			if o.ui != nil {
				o.ui.failure(fmt.Sprintf("Input %d", i+1), err)
			} else {
				printFailure(stderr, fmt.Sprintf("Input %d", i+1), err)
			}
			failed++
			summary.failed++
			o.manifest.addFailure(target, err)
			if o.ui != nil {
				o.ui.finish(&summary)
			}
			continue
		}
		summary.recordSave(result.duplicate, result.size)
		o.manifest.addSaved(target, result.finalURL, o.output, result.path, result.size, result.duplicate, result.digest)
		o.ui.save(result.path, result.size, result.duplicate)
		o.ui.finish(&summary)
	}
	if failed > 0 {
		return &runFailure{inputs: failed}
	}
	return nil
}

// Run starts the command using the process arguments and standard streams.
func Run() {
	if err := execute(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, nil); err != nil {
		var reported *runFailure
		if !errors.As(err, &reported) && !errors.Is(err, errManifestWrite) {
			printFailure(os.Stderr, "", err)
		}
		os.Exit(1)
	}
}
