# GoFileGrab

GoFileGrab is a fast and simple command-line tool for downloading files while
keeping track of where they came from. Give it a URL, a list of URLs, or a
website to crawl. By default, it saves
`https://cdn.example.com/assets/app.js` as
`cdn.example.com-assets-app.js`, making files with common names such as
`app.js` easy to tell apart. It runs on Linux, WSL, macOS, and Windows.

## What it does

- Downloads files from individual URLs, URL lists, or a website crawl.
- Filters downloads by file extension.
- Preserves hostnames and URL paths in filenames so files are easy to trace to
  their source.
- Avoids overwriting existing files and detects duplicate content.
- Can record the full URL for each saved file in a manifest.

## Install

With Go 1.26 or later:

```bash
go install github.com/SUBZ3RO7/gofilegrab@latest
```

Or build from source in the project directory:

```text
# Linux / WSL (Bash)
bash scripts/build.sh

# Windows (PowerShell)
./scripts/build.ps1 -TargetOS windows
```

## Examples

```bash
# Save the source in the filename: example.com-assets-app.js.
gofilegrab -u https://example.com/assets/app.js -o downloads

# Crawl a site for JavaScript files.
gofilegrab -u example.com --crawl -e .js -o downloads

# Crawl while excluding CSS and source maps.
gofilegrab -u example.com --crawl -ex .css,.map -o downloads

# Crawl sites from a list and record each URL-to-file mapping.
gofilegrab -l list.txt --crawl -e .js --manifest sources.csv -o downloads

# Save only the URL filename: app.js.
gofilegrab -u https://example.com/assets/app.js --basename -o downloads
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
| `-p` | Explicitly use the default hostname-and-path naming. Query variants get a short hash. |
| `--basename` | Save only the URL filename, such as `app.js`. Different content with the same name is numbered. |
| `--keep-path` | Include the URL path without the hostname: `assets-js-app.js`. |
| `--dedup auto\|name\|all` | Duplicate scope. `auto` checks each source-aware name separately, or the whole directory with `--basename` or `--keep-path`. |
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

Read the [full usage guide](docs/usage.md) for naming, duplicate handling, crawl
rules, output modes, limits, and failure handling.

## Development and publication

```bash
go test ./...
go vet ./...
```

Tests use simulated responses and make no target requests. Keep downloads, private
URL lists, credentials, logs, and reports outside the source tree. The Git ignore
rules explicitly allow known source files and exclude other local content.
See the [development guide](docs/development.md) for the repository layout and
release preparation.

## License

MIT. See [LICENSE](LICENSE).
