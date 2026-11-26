# Development

Go 1.26 or later is required. The module path is
`github.com/SUBZ3RO7/gofilegrab`; building a local checkout does not require
the GitHub repository to be populated.

## Build

Run from the repository root:

```bash
bash scripts/build.sh
# Equivalent direct build:
go build -trimpath -buildvcs=false -ldflags='-s -w' -o bin/gofilegrab .
```

PowerShell can cross-compile the Linux/WSL binary or build for Windows:

```powershell
./scripts/build.ps1
./scripts/build.ps1 -TargetOS windows -TargetArch amd64
./scripts/build.ps1 -TargetOS linux -TargetArch arm64
```

The PowerShell helper defaults to Linux amd64 and restores build environment
variables on exit. The Bash helper builds for the selected Go environment.
Both helpers disable CGO, omit local source paths and VCS metadata, and write
generated binaries under `bin/`.

The first build may download the pinned Go dependency. Building does not contact
download targets.

## Verify

```bash
go fmt ./...
go test ./...
go vet ./...
# Linux with a C compiler available:
go test -race ./...
```

Go tests stay beside the code they exercise. Linux-only tests also cover directory
locks, FIFO and symlink handling, subprocess saves, and the real-terminal spinner.
Other tests cover URL validation, filters, redirects, duplicate detection, naming,
summary counts, and diagnostics that omit private URL values. HTTP responses are
simulated in memory; tests do not contact targets.

## Repository layout

| Path | Responsibility |
| --- | --- |
| `.github/workflows/` | GitHub checks for Linux and Windows. |
| `docs/` | Full usage and development guides. |
| `scripts/` | Linux/WSL and PowerShell build helpers. |
| `main.go` | Calls the application entry point. |
| `go.mod`, `go.sum` | Required Go version and pinned dependency. |
| `internal/app/cli.go` | Options, URL lists, run coordination, and process exit handling. |
| `internal/app/download.go` | URL validation, HTTP requests, staging, and no-overwrite publication. |
| `internal/app/naming.go` | URL-based filename generation. |
| `internal/app/manifest.go` | CSV and JSON Lines URL-to-file records. |
| `internal/app/crawl.go` | Static HTML discovery, scope, extension filters, and crawl budgets. |
| `internal/app/request.go` | Redirect policy and safe request diagnostics. |
| `internal/app/console.go` | Help, colors, labels, and size formatting. |
| `internal/app/progress.go` | Spinner lifecycle and synchronized live counts. |
| `internal/app/dedup*.go` | Content comparison and platform-specific publication locks. |
| `internal/app/*_test.go` | Offline regression tests. |
| `examples/urls.txt` | Reserved-domain sample input. |
| `bin/`, `dist/` | Local binaries and release packages; ignored by Git. |

## GitHub checks

`.github/workflows/ci.yml` runs tests, vet, and builds on Linux and Windows,
with race detection on Linux. It grants read-only repository access, avoids
persisting checkout credentials, and does not publish releases or artifacts.
The official [checkout](https://github.com/actions/checkout/releases/tag/v7.0.1)
and [setup-go](https://github.com/actions/setup-go/releases/tag/v7.0.0) actions
are pinned to the verified release commits. Check their upstream releases when
updating the pins.

## Preparing a release

The root `.gitignore` explicitly allows the entry point, known files under
`internal/app/`, documentation, examples, build scripts, and the GitHub workflow.
New public files must be added to the allowlist. Downloads, URL lists outside the
synthetic example, generated binaries, reports, screenshots, caches, and local
data remain ignored.

Before publishing, review the staged files. The project uses the MIT License
(`LICENSE`). Ignore rules do not sanitize content or protect previously tracked
files; never force-add private data.

`bin/` contains local executables. Release packages can be built under `dist/`.
Both directories remain local and are not part of the public source tree. Rebuild
binaries after source changes, and regenerate any source archive before distributing it.

Keep the archive relative paths portable, include only reviewed public files,
and exclude local captures, audit records, credentials, and machine-specific
paths. Build redistributable executables with `-trimpath -buildvcs=false`.
