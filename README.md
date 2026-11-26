# GoFileGrab

Download files with names that show where they came from.

GoFileGrab is a small Go command for collecting JavaScript and other files from
URLs or a website crawl. When many sites serve a file called `app.js`, use `-p`
to save `https://cdn.example.com/assets/app.js` as
`cdn.example.com-assets-app.js`. A manifest can record the full URL for each
saved file. GoFileGrab runs on Linux, WSL, macOS, and Windows.

## What it does

- Downloads individual URLs or a list of URLs; optionally crawls static HTML and
  CSS references on a website.
- Saves selected file types with `-e` and skips unwanted types with `-ex`.
- Keeps the hostname and path in filenames with `-p`. Query values stay out of
  filenames; a short hash distinguishes URLs that differ by query.
- Avoids overwriting existing files, checks for duplicate content, and can write
  a CSV or JSON Lines manifest mapping URLs to saved files.

## Quick start

Install with Go 1.26 or later:

```bash
go install github.com/SUBZ3RO7/gofilegrab@latest
gofilegrab -h
```

This puts `gofilegrab` in `$(go env GOPATH)/bin`; add that folder to your `PATH`
if the command is not found.

Or build from the project directory:

```bash
bash scripts/build.sh
./bin/gofilegrab -h
# Optional Linux/WSL system-wide install:
sudo install -m 755 bin/gofilegrab /usr/local/bin/gofilegrab
```

The binary runs without Go installed. Build directly with
`go build -trimpath -buildvcs=false -ldflags='-s -w' -o bin/gofilegrab .`
if preferred.

From PowerShell, build the Linux/WSL binary with:

```powershell
./scripts/build.ps1
# Build a Windows executable instead:
./scripts/build.ps1 -TargetOS windows
```

See the [development guide](docs/development.md) for build and verification details.

## Examples

```bash
# Save the source in the filename: example.com-assets-app.js.
gofilegrab -u https://example.com/assets/app.js -p -o downloads

# Crawl a site for JavaScript files.
gofilegrab -u example.com --crawl -e .js -p -o downloads

# Crawl while excluding CSS and source maps.
gofilegrab -u example.com --crawl -ex .css,.map -p -o downloads

# Crawl sites from a list and record each URL-to-file mapping.
gofilegrab -l list.txt --crawl -e .js -p --manifest sources.csv -o downloads
```

Options may go before or after URLs. URLs without a scheme use HTTPS.
Quote URLs containing shell characters such as `&`. The
[sample URL list](examples/urls.txt) shows the input format with reserved domains;
replace them with real targets before downloading.

## Main options

| Option | Purpose |
| --- | --- |
| `-u URL` | Download or crawl a URL; repeat for several URLs. |
| `-l FILE` | Read one URL per line; use `-` for standard input. |
| `-o DIR` | Output directory; defaults to the current directory. |
| `-p` | Include hostname and URL path; add a short hash when the URL has a query. Distinct names keep separate files. |
| `--keep-path` | Include the URL path without the hostname: `assets-js-app.js`. |
| `--dedup auto\|name\|all` | Duplicate scope. `auto` uses name-scoped checking with `-p`, otherwise whole-directory checking. |
| `--crawl` | Discover static HTML links and file references on the starting website. |
| `--allow-host cdn.example.net,*.example.org` | Let a crawl also visit these hosts, such as a CDN. |
| `--subdomains` | Let a crawl visit subdomains of the starting host. |
| `--sitemap` | Also read `/sitemap.xml` (and sitemap indexes) to find pages. |
| `--manifest FILE` | Append one row per URL (saved file, size, SHA-256, status) to a CSV, or JSON Lines if the name ends in `.jsonl`. |
| `-e .js,.html` | Save only these extensions. |
| `-ex .css,.map` | Exclude these extensions; overrides `-e`. |
| `-fr=false` | Stop at redirects; following redirects is enabled by default. |
| `--depth N` | Crawl depth; defaults to `3`. |
| `--max-urls N` | URL budget per crawl seed; defaults to `500`. |
| `--timeout 30s` | Per-request timeout; defaults to `2m`. |
| `--name` | Preview direct-download filenames without requests. |
| `-q` / `-v` | Quiet output or safe request diagnostics. |
| `--no-progress` | Disable the interactive spinner. |
| `-h` | Show all options and examples. |

Extension matching ignores case and URL query strings. HTML pages can still be
fetched for crawl discovery when excluded from saving. The same applies to CSS
files unless `-ex` excludes them. Crawling reads static HTML (links, sources,
`srcset`, posters, lazy-load attributes, meta refresh) and CSS (`url()`, `@import`).
It does not execute JavaScript or inspect references inside JavaScript files.

## Files and duplicate content

- The default filename is the original URL's basename. `-p` adds the hostname and
  path as `<hostname>-<path>-<file>`. A URL query adds a short hash before the
  extension without exposing query values. `--keep-path` adds the path only.
- A `Content-Disposition` filename from the server replaces the URL basename.
- A page at `/` is saved as `index.html`. A name with no extension gets one from the
  response type, so `/about` becomes `about.html`. `--name` previews cannot see
  response headers, so they show the URL-based name only.
- Windows-reserved names such as `con.txt` get a `_` prefix, and trailing dots are removed.
- By default, `-p` keeps one filename per source name; identical content from
  different names is saved separately. Without `-p`, whole-directory duplicate
  checking still skips identical content across names. Use `--dedup=all` with
  `-p` to restore that behavior, or `--dedup=name` for faster name-scoped saves.
- Different content with the same filename gets a number: `app.js`, `app-1.js`.
- Existing files, directories, and symlinks are never replaced.
- Runs finish with downloaded, duplicate, and failed counts, saved bytes, and time.
- A failed request or manifest write makes the exit status nonzero; other inputs continue.
- `--manifest` is never overwritten, only appended to. It holds full URLs, including
  query strings, so treat it as sensitive if your URLs contain tokens or personal data.
- Filesystems without hard links use an exclusive-copy fallback. A forced kill
  during that final copy can leave an incomplete destination file.

TLS certificates are verified. Redirects reject embedded credentials and HTTPS
downgrades; crawl redirects remain within the starting website. Diagnostics omit
private paths and query values. Filenames still reveal their own basename and,
with `-p`, hostname and path, so review downloaded files before sharing them.

## Repository layout

```text
.github/workflows/  GitHub checks for Linux and Windows
docs/              Full usage and development guides
examples/          Synthetic URL list
internal/app/      Command implementation and adjacent Go tests
scripts/           Linux/WSL and PowerShell build helpers
main.go            Small executable entry point
go.mod, go.sum     Go version and pinned dependency
bin/               Local generated binaries; ignored by Git
dist/              Local release packages; ignored by Git
```

Read the [full usage guide](docs/usage.md) for crawl rules, naming, duplicate
comparison, output modes, limits, and failure handling.

## Development and publication

```bash
go test ./...
go vet ./...
```

Tests use simulated responses and make no target requests. Keep downloads, private
URL lists, credentials, logs, and reports outside the source tree. The Git ignore
rules explicitly allow known source files and exclude other local content.
See [preparing a release](docs/development.md#preparing-a-release).

## License

MIT. See [LICENSE](LICENSE).
