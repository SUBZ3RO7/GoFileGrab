# Usage guide

Download files by URL, or crawl a website for files with selected extensions.
By default, GoFileGrab includes the hostname and URL path in each filename so
you can tell where the file came from. Use `--basename` to save only the
original filename.

```bash
gofilegrab -u 'https://cdn.example.com/assets/main.123.js'
# cdn.example.com-assets-main.123.js

gofilegrab --basename -u 'https://cdn.example.com/assets/main.123.js'
# main.123.js

gofilegrab --directories -u 'https://cdn.example.com/assets/main.123.js'
# cdn.example.com/assets/main.123.js
```

## Build and install

Go 1.26 or later is required. Build from the project directory:

```bash
mkdir -p bin
go build -trimpath -buildvcs=false -ldflags='-s -w' -o bin/gofilegrab .
sudo install -m 755 bin/gofilegrab /usr/local/bin/gofilegrab
gofilegrab -h
```

These commands work in Linux and WSL. The compiled binary does not require Go
on the machine where it runs. Generated binaries and downloaded data are excluded
from the public source tree. Build flags omit local source paths and VCS metadata.

To install from GitHub, run
`go install github.com/SUBZ3RO7/gofilegrab@latest`. The binary goes to
`$(go env GOPATH)/bin` (`%USERPROFILE%\go\bin` on Windows).

The crawler uses the Go project's [HTML parser](https://pkg.go.dev/golang.org/x/net/html).
The first build downloads this dependency. Generated binaries are ignored by Git.

## Options

```text
gofilegrab [options] [URL ...]
```

| Option | Behavior |
| --- | --- |
| `-h`, `--help` | Show the help menu. |
| `-u URL` | Add a starting URL; repeat for multiple URLs. |
| `-l FILE` | Read a text file with one URL per line; repeat for multiple files. Use `-l -` for standard input. |
| `-o DIR` | Output directory, created if needed. Defaults to the current directory. |
| `-p` | Explicitly use the default hostname-and-path filename: `cdn.example.com-assets-main.js`. URLs with queries get a short hash before the extension; query values stay out of filenames. |
| `--basename` | Save only the URL filename without its hostname or parent path. If another file already has that name and different content, append a number before the extension. Cannot be combined with `-p` or `--keep-path`. |
| `--directories` | Save under hostname and URL path folders, for example `cdn.example.com/assets/main.js`. Cannot be combined with `-p`, `--basename`, or `--keep-path`. |
| `--keep-path` | Include the URL path without the hostname, for example `assets-js-app.js`. Very long names are shortened to 240 bytes with a short hash prefix. |
| `--dedup auto\|name\|all` | Choose duplicate scope. `auto` (default) checks the requested name family with source-aware filenames and the whole output directory with `--basename` or `--keep-path`. `name` checks the requested name family, keeping equal content under distinct source names. `all` skips equal content even across different names in the destination directory. With `--directories`, comparison stays within each hostname/path folder. |
| `--crawl` | Discover linked pages and file references on each starting website. The starting host and its `www` or non-`www` twin are always in scope. |
| `--allow-host cdn.example.net,*.example.org` | Let a crawl also visit these hosts, for example a CDN. `*.example.org` matches `example.org` and its subdomains. Requires `--crawl`. |
| `--subdomains` | Let a crawl visit any subdomain of the starting host. Requires `--crawl`. |
| `--sitemap` | Also read `/sitemap.xml` on each starting website, following sitemap indexes (up to 10 files). Its URLs count as depth 1 and follow the same scope, extension and `--max-urls` rules. A missing sitemap prints a note and is not a failure. Needs `--depth 1` or more. Requires `--crawl`. |
| `--manifest FILE` | Append a record of every URL to `FILE`. Columns: `url`, `final_url` (after redirects), `file` (relative to the output directory), `size`, `sha256`, `status` (`saved`, `duplicate`, `failed`), `error`. A name ending in `.jsonl` or `.ndjson` writes JSON Lines instead. The file is created if missing and never overwritten; a CSV header is written only to an empty file. Spreadsheet formulas are neutralised with a leading `'`. Cannot be combined with `-name`. |
| `-e .js,.html` | Save only the selected extensions. Case-insensitive; leading dots are optional. Defaults to all extensions. |
| `-ex .css,.map` | Exclude selected extensions. Case-insensitive; leading dots are optional. Exclusions override `-e`. |
| `-name` | Preview preferred direct-download filenames without making network requests. Collision numbers are chosen when saving. Cannot be combined with `--crawl`. |
| `-timeout 2m` | Timeout for each request including its body. Defaults to two minutes. |
| `--depth 5` | Maximum crawl link depth. The starting URL is depth zero. |
| `--max-urls 500` | Maximum unique URLs scheduled per crawl seed, including the seed. Redirect hops are counted separately. |
| `-fr`, `-fr=false` | Follow redirects (default: on). Use `-fr=false` to stop at a redirect. Crawl scope and HTTPS protections still apply. |
| `-q`, `--quiet` | Show errors and the final summary only. |
| `-v`, `--verbose` | Show request stages, HTTP status codes, timings, redirect origins, and discovery notes. |
| `--no-progress` | Disable the interactive spinner while keeping normal output. |

Options may go before or after URLs. URLs without a scheme use HTTPS. There is no
automatic fallback to HTTP. Quote URLs to protect shell characters such as `&`.

`gofilegrab -h` shows a grouped help menu with aligned options and examples.
Interactive terminals use color to distinguish saved files, skipped duplicates,
and failures. Redirected output stays plain text. Set `NO_COLOR=1` to disable
color, including in terminals:

```bash
NO_COLOR=1 gofilegrab -h
```

Run output uses `[SAVE]`, `[SKIP]`, `[FAIL]`, and `[NOTE]` labels. File sizes are
shown in B, KiB, MiB, or larger units. Each failed request is reported once, and
the final summary stays at the end. Runs with failures still exit nonzero.

Interactive stderr also shows a live spinner with the current stage, completed
URLs, queued URLs, saved files, duplicates, and failures. The queue grows as links
are discovered; no fixed completion percentage is assumed. Progress is cleared
before log messages and removed before the final summary. It is disabled for
redirected stderr, dumb terminals, quiet mode, and `--no-progress`. `NO_COLOR`
disables color while retaining the spinner; `--no-progress` removes animation.

Quiet mode suppresses the banner, saved/duplicate lines, and crawl-limit notes;
errors and the summary remain. Verbose mode adds `[INFO]` diagnostics. These modes
cannot be combined. Filename preview keeps its filename-only output in either
mode. Verbose request diagnostics show only the scheme and host: paths, queries,
fragments, credentials, response headers, and raw network error strings are not
printed.

```bash
gofilegrab -u example.com --crawl -e .js --quiet
gofilegrab -u example.com --crawl -e .js --verbose
gofilegrab -u example.com/app.js -fr=false --no-progress
```

Redirect following retains the existing default. `-fr` explicitly enables it;
`-fr=false` disables it and reports the redirect as a failed request without
saving the redirect response body. Direct downloads may follow redirects to
another HTTPS host. Crawls stay on their starting website (plus its `www` twin, `--subdomains` and `--allow-host` hosts) even with `-fr`.
Redirects containing credentials, HTTPS-to-HTTP downgrades, and chains exceeding
ten total requests are rejected.
Redirect requests omit the `Referer` header so the previous URL's private path
or query values are not forwarded as metadata, including on multi-hop redirects.

Failures distinguish timeouts, DNS lookup errors, certificate validation errors,
TLS protocol errors, refused connections, blocked redirects, redirect limits,
HTTP status codes, and interrupted response bodies. TLS verification remains
enabled. Error messages use fixed, safe descriptions rather than raw URLs.

## Examples

Crawl a site and save JavaScript and HTML files:

```bash
gofilegrab -u example.com --crawl -e .js,.html
```

Exclude CSS, or exclude several file types:

```bash
gofilegrab -u example.com --crawl -ex .css
gofilegrab -u example.com --crawl -ex .css,.map,.png
gofilegrab -l urls.txt -e .js,.css,.html -ex .css -o ./downloads
```

`-ex` applies to direct downloads, URL lists, filename preview, and crawling.
Matching uses the URL path, ignoring query strings and fragments. Non-page
extensions are excluded before requests are made and before discovered links
consume the crawl URL budget. Redirect destinations are checked before following
them. An exclusion is a filtered result, not a failure or a skipped duplicate.
During crawling, HTML-like pages may still be fetched for link discovery, even
when excluded from saving; excluding `.html` also prevents extensionless HTML
responses from being saved. Both the original and final URL are checked before
saving a crawled response.

Save source-aware filenames in an output directory:

```bash
gofilegrab -u example.com --crawl -e .js,.html -o ./downloads
```

Download several files directly:

```bash
gofilegrab -u example.com/app.js -u example.com/index.html -o ./downloads
gofilegrab -o ./downloads 'https://one.example/main.js' 'https://two.example/main.js'
```

Download or crawl a list of URLs:

```bash
gofilegrab -l urls.txt -o ./downloads
gofilegrab -l urls.txt --crawl -e .js -o ./downloads
gofilegrab -l - -o ./downloads < urls.txt
```

Example `urls.txt` (blank lines and lines starting with `#` are ignored):

```text
# Starting URLs
https://one.example/app.js
https://two.example/main.js
```

`-u` and `-l` can be combined. Duplicate input URLs and fragment variants are
processed once. The legacy positional URL and positional `-` stdin forms work
too; standard input accepts one URL per line.

Preview names or increase the request timeout:

```bash
gofilegrab -name -u 'https://example.com/assets/app.js?v=2'
gofilegrab -timeout 5m -u 'https://example.com/assets/app.js'
```

Save into hostname and URL path folders:

```bash
gofilegrab -u example.com --crawl -e .js --directories -o ./downloads
```

For example, `https://example.com/assets/app.js` becomes
`downloads/example.com/assets/app.js`. Preview mode shows the preferred path
without creating directories. Saved-file messages and manifests show paths
relative to the output directory.

For a URL with sensitive query values, use a hidden prompt or protected input file
to keep it out of shell history and process arguments:

```bash
read -r -s -p 'URL: ' download_url
printf '\n'
printf '%s\n' "$download_url" | gofilegrab -l -
unset download_url
```

## Crawl behavior

- Follows HTML `href` and `src` references, plus object `data` references, using
  the page's final URL and first HTML `base` element to resolve relative URLs.
- Stays on the starting hostname, scheme, and port. An explicit HTTP seed may
  upgrade to HTTPS on the same hostname's standard port. Other hosts, subdomains,
  ports, and HTTPS-to-HTTP downgrades are excluded, including redirect hops.
- Fetches HTML pages for discovery even when `-e` or `-ex` excludes HTML from saved files.
  With a filter, it follows extensionless routes and common HTML page extensions
  (`.html`, `.htm`, `.php`, `.asp`, `.aspx`, `.jsp`), plus the selected file types.
  Other known file extensions are skipped without requesting their bodies.
- Extension matching uses the URL path and ignores queries/fragments. When
  `.html` or `.htm` is selected, extensionless responses identified as HTML are
  also saved. An HTML response at `/` uses `index.html` as its basename.
- Crawls sequentially with a default depth of 5 and budget of 500 URLs per seed.
  A shared visited set prevents repeat visits across seeds. Limit messages are
  printed when the URL budget excludes discovered links.
- Limits each HTML page to 8 MiB, including decompressed HTML, and removes failed
  downloads. Ordinary non-HTML downloads are streamed to disk.
- Limits raw and encoded URLs to 16 KiB. Oversized HTML base URLs fail the page;
  oversized individual links are skipped before resolution. Discovery retains
  at most 1 MiB of URL metadata per page and 16 MiB across the run's crawl URL
  state. Hitting the run budget skips further discovered URLs with a limit note.
  Link extraction is skipped when the configured depth cannot schedule children.
- Discovers static HTML and CSS references, including `srcset` attributes.
  It does not execute JavaScript or inspect references inside JavaScript,
  browser events, or form submissions. External CDN files require their own
  input URL or an explicit `--allow-host` crawl rule.

## Naming, duplicate content, and failures

Names come from the original requested URL, even after redirects. Fragments are
omitted. By default, the lowercase hostname (dots kept), any explicitly
supplied port, and the URL path are joined with dashes:
`<hostname>-<port>-<path>-<file>`. `-p` selects this default explicitly.
`--basename` omits the hostname and parent directories; `--keep-path` keeps
the path without the hostname. `--directories` keeps the hostname and URL path
as separate folders. With source-aware naming, including `--directories`, a
query adds `-q` and twelve hexadecimal characters before the file extension.
The hash distinguishes query variants without writing query values into
filenames. Use `--manifest` for the full URL.

A server-provided `Content-Disposition` filename replaces the URL basename. An
HTML page at `/` becomes `index.html`; an extensionless URL such as `/about`
can become `about.html` when the response is HTML. Filename preview (`-name`)
cannot see response headers, so it shows only the URL-based name.

Characters outside ASCII letters, digits, dots, underscores, and dashes become
dashes. Empty or dot/dash-only basenames become `download`. With `--basename`,
filenames longer than 240 bytes are rejected. Flat source-aware and
`--keep-path` names are shortened with a hash when their combined name exceeds
240 bytes. Downloads are saved flat unless `--directories` is set; in that
mode, each path component is shortened separately when needed. URL-derived
components are sanitized, and existing symlinks in the folder path are
rejected. Windows-reserved names such as `con.txt` get a `_` prefix, and
trailing dots are removed.

Existing files, directories, and symlinks are never replaced. By default,
GoFileGrab checks only the requested source-aware name and its numbered
variants, so different source names keep separate files even when their
content is equal. With `--basename` or `--keep-path`, it checks for duplicates
across the whole output directory, including files from earlier runs.
`--dedup=name` selects name-scoped checking explicitly; `--dedup=all` selects
whole-directory checking. When content is skipped, it prints
`[SKIP] Same content as main.js` using the existing file's name.
A duplicate is a successful result and does not stop the crawl or other inputs.
With `--directories`, both duplicate modes check the destination folder only;
equal content under another host or path keeps its own file.

For different content, GoFileGrab uses the first available numbered name:
`main.js`, `main-1.js`, `main-2.js`, and so on. The number is inserted before the final
extension (`main.min-1.js`, `archive.tar-1.gz`); names without an extension use
`download-1`, and dotfiles use `.config-1`. Dots in a hostname are not
treated as an extension, so `example.com-api-data` becomes
`example.com-api-data-1`. This applies to direct downloads, batches, crawling,
and source-aware names such as `example.com-main-1.js`.

Comparison uses file size and SHA-256 content hashes, computed while streaming the
download to a temporary file. Existing regular files are hashed without loading
their contents into memory. Symlinks and special files are skipped without reading
their targets. If an existing regular file cannot be read, the download reports a
comparison error rather than assuming its content differs.

Duplicate checking never searches nested directories or follows symlinks.
GoFileGrab's `.gofilegrab-*.part` temporary files and publication lock file are
excluded. When the preferred name is occupied, name-scoped checking also checks
numbered versions beyond gaps. Whole-directory checking prefers the requested
name or its numbered versions, then filename order for other matches. Existing
duplicate files are left in place. Content comparison requires receiving the
response body; it saves disk space rather than avoiding the initial download.
For a new preferred name, name-scoped mode avoids scanning the output directory,
which helps large batches of distinct URLs.

Numbering skips names already occupied by numbered files and safely retries if
another process takes a name while saving. On Linux/WSL, an operating-system lock
on the output directory coordinates comparison and publication across GoFileGrab
processes. When a filesystem cannot lock directories, a persistent
`.gofilegrab-publication.lock` file is used instead. Other platforms coordinate
saves within one process. Different content gets separate files.
The completed response is reused, so a filename collision does not cause a second
download. The saved-file message shows the actual numbered name. Base filenames
remain limited to 240 bytes, with room for an added suffix up to the 255-byte
filename limit. Preview mode (`-name`) shows the preferred name before numbering;
the final name depends on what is available when saving.

Any failed download makes the final exit status nonzero while other inputs
continue. A file may be filtered by `-e` or `-ex` without counting as a failure.

The downloader verifies TLS certificates and limits redirect chains to ten total
requests each. It creates owner-only files where the filesystem supports Unix
permissions, and uses an atomic hard link to publish completed downloads without
replacing existing files when supported. Otherwise it uses an exclusive copy:
the destination is never overwritten, but a forced kill during this final copy
can leave an incomplete destination file. A forced kill can also leave a hidden
`.gofilegrab-*.part` file.

GoFileGrab runs directly on the machine where you invoke it. Filename normalization
does not alter downloaded content. Keep downloaded files outside the source tree.
Request diagnostics omit private paths and query values, but source-aware
filenames reveal the hostname and URL path. Review saved filenames before
sharing them.

## End-of-run summary

Every download or crawl run ends with a single summary, including runs with failed
requests. The totals cover all input URLs and crawl seeds in that invocation:

```text
  SUMMARY
  --------------------------------
    Downloaded              12
    Skipped duplicates       5
    Failed                   2
    Bytes saved          8.93 MiB
    Elapsed              12.4s
```

- **Downloaded:** new files successfully saved, including numbered filenames.
- **Skipped as duplicates:** response bodies matching an existing file's content.
- **Failed:** failed downloads or crawl requests, including fetch, parsing,
  comparison, and file-writing errors. Each failed crawl URL is counted once;
  the parent seed's error message does not add another failure.
- **Bytes saved:** bytes in newly saved files, excluding duplicate responses and
  HTML fetched only for discovery. This is disk output, not total network traffic.
- **Elapsed:** time spent on the run, including requests, comparisons, and saves.

Successfully fetched HTML pages used only for discovery do not count as downloaded
or duplicate files; failed discovery requests still count as failures. Saved HTML
pages count like any other file. Files filtered by `-e` or `-ex`, repeated input URLs,
visited links, and URLs excluded by scope or crawl limits do not add to the totals.
A repeated run has its own totals. Help, filename preview, and errors before the
run starts do not print a download summary.

Build checks, source organization, and publishing guidance are in the [development guide](development.md).

## Link discovery

A crawl reads these references in HTML: `href`, `src`, `srcset`, `poster`,
`data-src`, `data-srcset`, `object data`, and `<meta http-equiv="refresh">`.
Stylesheets are also read for `url(...)` and `@import`, resolved against the
stylesheet's own URL. `data:` URLs are ignored. A stylesheet is fetched for
discovery even when `-e` would not save it, unless `-ex` excludes it. Styles
inside `<style>` blocks and `style=` attributes are not read.

## Manifest

```bash
gofilegrab -u example.com --crawl -e .pdf --manifest files.csv -o downloads
```

The manifest holds full URLs, including query strings. Keep it outside shared
folders if your URLs contain tokens or personal data. A manifest write or close
failure makes the command exit nonzero, even if the downloads succeeded.
