package joboffer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrBrightDataNotConfigured is the error both the not-configured stub and the
// real adapter surface when BrightData is not set up. The 002 stub returns it
// for every Fetch; issue 003's real adapter is simply never wired when
// NOMI_BRIGHTDATA_API_KEY is unset, so the composition root falls back to the
// stub and the caller sees the same sentinel — a caller never has to distinguish
// "stubbed out" from "real but unconfigured". Both are the same clear,
// actionable failure the frontend renders verbatim.
var ErrBrightDataNotConfigured = errors.New(
	"job offer: BrightData is not configured " +
		"(set NOMI_BRIGHTDATA_API_KEY to capture job offers)",
)

// DefaultClient is the not-configured BrightDataClient stub inherited from
// issue 002. It always fails Fetch with ErrBrightDataNotConfigured — by design,
// so a freshly-cloned Nomi builds and runs end to end, the capture endpoint is
// reachable, and the failure is a clear message rather than a missing route or a
// panic. The composition root (main) wires this whenever
// NOMI_BRIGHTDATA_API_KEY is unset; once the key is set it wires the real
// HTTPClient below instead.
type DefaultClient struct{}

// NewDefaultClient builds the not-configured BrightDataClient stub.
func NewDefaultClient() *DefaultClient { return &DefaultClient{} }

// Fetch always returns ErrBrightDataNotConfigured.
func (DefaultClient) Fetch(context.Context, string) (string, error) {
	return "", ErrBrightDataNotConfigured
}

var _ BrightDataClient = (*DefaultClient)(nil)

// HTTPClient is the real BrightDataClient: it fetches a job posting's rendered
// page through BrightData's Web Unlocker super-proxy and returns the raw
// response body (HTML/text) verbatim. It owns only the fetch — the returned text
// is handed to the Extractor for structured-field parsing, never interpreted
// here. This is the resilient-to-markup-changes integration point CONTEXT.md
// describes: whatever BrightData's Web Unlocker returns for a given site, the
// same Ollama extraction runs over it, so per-site markup or a different
// BrightData product never reaches this code's assumptions.
//
// Auth follows BrightData's Web Unlocker connection model: the proxy username
// and host both encode the customer id and zone, and the zone password is the
// API key. All four (customer, zone, key, port) are configured on the adapter at
// construction; a request to the target URL is then tunnelled through the proxy,
// with BrightData doing the anti-bot unlocking and rendering server-side.
type HTTPClient struct {
	http *http.Client
}

// NewHTTPClient builds the real BrightData fetcher from the Web Unlocker zone
// credentials. customer and zone form the proxy username and host; apiKey is the
// zone password; port is the super-proxy port. The constructed client uses a
// generous timeout — Web Unlocker rendering can take tens of seconds behind
// anti-bot challenges.
func NewHTTPClient(customer, zone, apiKey, port string) *HTTPClient {
	// BrightData's super-proxy username and hostname both encode the
	// customer id and zone name in the documented `brd-customer-<c>-zone-<z>`
	// shape, so the two are derived together and cannot drift apart.
	token := fmt.Sprintf("brd-customer-%s-zone-%s", customer, zone)
	host := fmt.Sprintf("brd-customer-%s-zone-%s.brightdata.com", customer, zone)

	// Proxy auth is carried as the userinfo of a single proxy URL; http.ProxyURL
	// applies it transparently to every outgoing request this client makes.
	proxyURL := &url.URL{
		Scheme: "http",
		User:   url.UserPassword(token, apiKey),
		Host:   host + ":" + port,
	}
	return &HTTPClient{
		http: &http.Client{
			Timeout: 90 * time.Second,
			Transport: &http.Transport{
				Proxy: http.ProxyURL(proxyURL),
			},
		},
	}
}

var _ BrightDataClient = (*HTTPClient)(nil)

// Fetch returns the raw body BrightData's Web Unlocker produced for the URL.
// Any transport error or non-200 status is wrapped into a clear error so the
// Capture service surfaces it (and persists nothing) — exactly like a stub
// not-configured failure.
func (c *HTTPClient) Fetch(ctx context.Context, targetURL string) (string, error) {
	if strings.TrimSpace(targetURL) == "" {
		return "", errors.New("job offer: brightdata fetch requires a non-empty URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", fmt.Errorf("job offer: brightdata fetch %s: build request: %w", targetURL, err)
	}
	// Web Unlocker reacts to a browser-like Accept header; the default Go
	// User-Agent is fine (BrightData identifies the session itself), but asking
	// for HTML keeps some sites from redirecting to a bot wall.
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("job offer: brightdata fetch %s: %w", targetURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("job offer: brightdata fetch %s: upstream status %d", targetURL, resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("job offer: brightdata fetch %s: read body: %w", targetURL, err)
	}
	return string(body), nil
}
