package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var (
	errRedirectLimit     = errors.New("redirect limit reached (10 requests)")
	errRedirectDowngrade = errors.New("redirect blocked: HTTPS cannot redirect to HTTP")
	errRedirectScope     = errors.New("redirect blocked: destination leaves the starting website")
	errRedirectDisabled  = errors.New("redirect not followed (-fr=false); use -fr to enable")
	errRedirectInvalid   = errors.New("redirect blocked: invalid URL or embedded credentials")
	errExtensionExcluded = errors.New("redirect destination excluded by -ex")
)

// requestError contains only messages owned by this program. In particular, raw
// net/http errors and Location headers can contain sensitive URLs and are dropped.
type requestError struct{ message string }

func stripReferer(req *http.Request) {
	for key := range req.Header {
		if strings.EqualFold(key, "Referer") {
			delete(req.Header, key)
		}
	}
}

func (e *requestError) Error() string { return e.message }

func classifyRequestError(err error, reading bool) error {
	if errors.Is(err, errExtensionExcluded) {
		return errExtensionExcluded
	}
	var knownRequest *requestError
	if errors.As(err, &knownRequest) {
		return knownRequest
	}
	for _, known := range []error{errRedirectLimit, errRedirectDowngrade, errRedirectScope, errRedirectDisabled, errRedirectInvalid} {
		if errors.Is(err, known) {
			return &requestError{known.Error()}
		}
	}
	var deadline net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &deadline) && deadline.Timeout()) {
		phase := "request"
		if reading {
			phase = "response download"
		}
		return &requestError{phase + " timed out; consider increasing --timeout"}
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return &requestError{"DNS lookup failed; check the hostname and resolver"}
	}
	var verification *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	if errors.As(err, &verification) || errors.As(err, &authority) || errors.As(err, &hostname) || errors.As(err, &invalid) {
		return &requestError{"TLS certificate validation failed; check the certificate and hostname"}
	}
	var record tls.RecordHeaderError
	if errors.As(err, &record) {
		return &requestError{"TLS handshake failed; confirm the URL uses the correct protocol and port"}
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return &requestError{"connection refused; check the server and port"}
	}
	if errors.Is(err, context.Canceled) {
		return &requestError{"request canceled"}
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return &requestError{"server closed the connection before the response was complete"}
	}
	var network *net.OpError
	if errors.As(err, &network) {
		return &requestError{"network connection failed; check connectivity and server availability"}
	}
	if reading {
		return &requestError{"could not read the complete response body"}
	}
	return &requestError{"network request failed; use --verbose to see request stages"}
}

type checkedBody struct {
	io.ReadCloser
	ui *runUI
}

func (b *checkedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.ui != nil {
		if n > 0 {
			b.ui.phase("Downloading")
		}
		if err == io.EOF {
			b.ui.phase("Checking files")
		}
	}
	if err != nil && err != io.EOF {
		return n, classifyRequestError(err, true)
	}
	return n, err
}

type diagnosticTransport struct {
	base http.RoundTripper
	ui   *runUI
}

func (t *diagnosticTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	t.ui.phase("Connecting")
	t.ui.trace("GET " + safeOrigin(req.URL))
	response, err := t.base.RoundTrip(req)
	if err == nil {
		t.ui.trace(fmt.Sprintf("HTTP %d %s (%s)", response.StatusCode, http.StatusText(response.StatusCode), formatDuration(time.Since(start))))
		t.ui.phase("Downloading")
		response.Body = &checkedBody{ReadCloser: response.Body, ui: t.ui}
	}
	return response, err
}

func safeOrigin(u *url.URL) string {
	// URL paths, queries, fragments, and userinfo are deliberately omitted.
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}

func configuredClient(client *http.Client, o options, ui *runUI) *http.Client {
	configured := *client
	originalRedirect := client.CheckRedirect
	configured.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		// Run after any injected callback as well, so none can restore a source URL.
		defer func() { stripReferer(req) }()
		if !o.followRedirects {
			return errRedirectDisabled
		}
		if originalRedirect != nil {
			if err := originalRedirect(req, via); err != nil {
				return err
			}
		}
		if err := newClient(o.timeout).CheckRedirect(req, via); err != nil {
			return err
		}
		if o.excludesRequest(req.URL) {
			return errExtensionExcluded
		}
		ui.trace("Redirect -> " + safeOrigin(req.URL))
		return nil
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	configured.Transport = &diagnosticTransport{base, ui}
	return &configured
}
