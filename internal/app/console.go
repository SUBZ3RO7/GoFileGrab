package app

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
)

const (
	consoleReset  = "\x1b[0m"
	consoleBold   = "\x1b[1m"
	consoleMuted  = "\x1b[2m"
	consoleCyan   = "\x1b[36m"
	consoleGreen  = "\x1b[32m"
	consoleRed    = "\x1b[31m"
	consoleYellow = "\x1b[33m"
)

func colorEnabled(out io.Writer) bool {
	if _, disabled := os.LookupEnv("NO_COLOR"); disabled {
		return false
	}
	return terminalOutput(out)
}

func terminalOutput(out io.Writer) bool {
	if wrapped, ok := out.(interface{ originalWriter() io.Writer }); ok {
		out = wrapped.originalWriter()
	}
	if term := os.Getenv("TERM"); term == "" || term == "dumb" {
		return false
	}
	file, ok := out.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func paint(text, style string, enabled bool) string {
	if !enabled {
		return text
	}
	return style + text + consoleReset
}

func printHelp(out io.Writer, color bool) {
	fmt.Fprintf(out, "\n  %s\n  %s\n", paint("GoFileGrab", consoleBold+consoleGreen, color), "Download files with source-aware names, or crawl static links.")
	section := func(title string) { fmt.Fprintf(out, "\n  %s\n", paint(title, consoleBold+consoleGreen, color)) }
	option := func(name, description string) {
		fmt.Fprintf(out, "    %s  %s\n", paint(fmt.Sprintf("%-20s", name), consoleBold, color), description)
	}
	section("USAGE")
	fmt.Fprintln(out, "    gofilegrab [options] [URL ...]")
	section("GET FILES")
	option("-u URL", "URL to download; repeat for multiple URLs")
	option("-l FILE", "Read a URL list; use - for stdin")
	option("-e EXT,...", "Extensions, e.g. .js,.html (default: all)")
	option("-ex EXT,...", "Exclude extensions, e.g. .css,.map (overrides -e)")
	section("SAVE FILES")
	option("-o DIR", "Output directory (default: current directory)")
	option("-p", "Use hostname and path (default)")
	option("--basename", "Use only the filename; number collisions")
	option("--directories", "Save under hostname and URL path folders")
	option("--keep-path", "Use the URL path without the hostname")
	option("--dedup MODE", "auto, name, or all (within destination folder)")
	option("--manifest FILE", "Append URL-to-file records as CSV or JSON Lines")
	option("--name", "Preview filenames without downloading")
	section("CRAWL")
	option("--crawl", "Follow links and file references on the same site")
	option("--allow-host H,...", "Add crawl hosts, e.g. cdn.example.com or *.example.com")
	option("--sitemap", "Also read /sitemap.xml to find pages")
	option("--subdomains", "Let a crawl visit subdomains of the starting host")
	option("--depth N", "Maximum link depth (default: 5)")
	option("--max-urls N", "URLs per seed, excluding redirects (default: 500)")
	section("REQUESTS & OUTPUT")
	option("--timeout TIME", "Request timeout, e.g. 30s or 5m (default: 2m)")
	option("-fr[=false]", "Follow redirects (default: on; crawl stays in scope)")
	option("-q, --quiet", "Only errors and the final summary")
	option("-v, --verbose", "Safe request stages, status codes, and timings")
	option("--no-progress", "Disable the interactive progress spinner")
	option("-h, --help", "Show this help")
	section("EXAMPLES")
	for i, example := range []struct{ label, command string }{
		{"Download a file and preserve its source", "gofilegrab -u example.com/app.js"},
		{"Crawl a site for JavaScript", "gofilegrab -u example.com --crawl -e .js"},
		{"Crawl sites from a URL list", "gofilegrab -l list.txt --crawl -e .js"},
		{"Save without the hostname or path", "gofilegrab -u example.com/assets/app.js --basename"},
		{"Save using hostname and path folders", "gofilegrab -u example.com/assets/app.js --directories"},
	} {
		if i > 0 {
			fmt.Fprintln(out)
		}
		fmt.Fprintf(out, "    %s\n      %s\n", paint(example.label, consoleBold, color), example.command)
	}
	fmt.Fprintln(out, "\n  URLs default to HTTPS. Options may go before or after URLs.")
	fmt.Fprintln(out)
}

func printRunHeader(out io.Writer, o options, inputs int) {
	color := colorEnabled(out)
	mode := "DOWNLOAD"
	if o.crawl {
		mode = "CRAWL"
	}
	inputLabel := "starting URLs"
	if inputs == 1 {
		inputLabel = "starting URL"
	}
	selection := "all extensions"
	if len(o.extensions) > 0 {
		selection = strings.Join(o.extensions, ", ")
	}
	if len(o.exclusions) > 0 {
		selection += "  |  excluding " + strings.Join(o.exclusions, ", ")
	}
	fmt.Fprintf(out, "\n  %s\n  %s\n\n", paint("GoFileGrab", consoleBold+consoleGreen, color), paint(fmt.Sprintf("%s  |  %d %s  |  %s", mode, inputs, inputLabel, selection), consoleMuted, color))
}

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	return fmt.Sprintf("%.2f %s", value, units[unit])
}

func displayFilename(path string) string {
	name := path
	// Existing files found by deduplication can have names we did not create.
	// Escape invisible characters so filenames cannot inject terminal controls.
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return strconv.Quote(name)
		}
	}
	return name
}

func printFailure(out io.Writer, context string, err error) {
	message := err.Error()
	if context != "" {
		message = context + ": " + message
	}
	color := colorEnabled(out)
	prefix := "  " + paint("[FAIL]", consoleRed, color) + "  "
	// Wrap explanatory text while keeping continuation lines under the message.
	line := ""
	for _, word := range strings.Fields(message) {
		if line != "" && len(line)+1+len(word) > 70 {
			fmt.Fprintln(out, prefix+line)
			prefix = "          "
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	fmt.Fprintln(out, prefix+line)
}

func printLimit(out io.Writer, maxURLs int) {
	fmt.Fprintf(out, "  %s  Crawl limit reached (%d URLs); remaining links skipped.\n", paint("[NOTE]", consoleYellow, colorEnabled(out)), maxURLs)
}
