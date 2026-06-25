package joboffer

import (
	"context"
	"os"
	"testing"
)

// TestNewHTTPClientBuildsProxyClient confirms the real fetcher constructs
// without panicking and wires a non-nil HTTP client. It does not reach the
// network — the proxy URL it builds is only ever contacted on Fetch, so this is
// a pure construction smoke. (The real-network round-trip is the gated
// TestHTTPClientSmoke below.)
func TestNewHTTPClientBuildsProxyClient(t *testing.T) {
	c := NewHTTPClient("CUSTOMER", "web_unlocker", "secret-key", "22225")
	if c == nil || c.http == nil {
		t.Fatal("expected a non-nil client with a configured http.Client")
	}
}

// TestDefaultClientFetchNotConfigured confirms the not-configured stub surfaces
// the documented sentinel from Fetch (the method main gates on), so the wired
// failure shape is identical whether or not a real account exists.
func TestDefaultClientFetchNotConfigured(t *testing.T) {
	_, err := NewDefaultClient().Fetch(context.Background(), "https://jobs.example.com/a")
	if !isBrightDataNotConfigured(err) {
		t.Fatalf("expected ErrBrightDataNotConfigured, got %v", err)
	}
}

func isBrightDataNotConfigured(err error) bool {
	return err != nil && err.Error() == ErrBrightDataNotConfigured.Error()
}

// TestHTTPClientSmoke is the real-network smoke test against a live BrightData
// Web Unlocker account, mirroring the network-gated Ollama smoke tests in
// internal/generation and internal/inspiration. It is skipped unless
// NOMI_BRIGHTDATA_API_KEY is set, so the default test run does not depend on a
// BrightData account existing — but the fetch path stays independently
// verifiable against a real account once one exists (issue 003 acceptance
// criterion), rather than only with stubs.
//
// Run it against a real account with, e.g.:
//
//	NOMI_BRIGHTDATA_API_KEY=... NOMI_BRIGHTDATA_CUSTOMER=... \
//	go test ./internal/joboffer/ -run Smoke -count=1
func TestHTTPClientSmoke(t *testing.T) {
	key := os.Getenv("NOMI_BRIGHTDATA_API_KEY")
	if key == "" {
		t.Skip("NOMI_BRIGHTDATA_API_KEY not set; skipping real-network BrightData smoke test")
	}
	customer := os.Getenv("NOMI_BRIGHTDATA_CUSTOMER")
	if customer == "" {
		t.Skip("NOMI_BRIGHTDATA_CUSTOMER not set; skipping real-network BrightData smoke test")
	}
	zone := os.Getenv("NOMI_BRIGHTDATA_ZONE")
	if zone == "" {
		zone = "web_unlocker"
	}
	port := os.Getenv("NOMI_BRIGHTDATA_PORT")
	if port == "" {
		port = "22225"
	}
	// A stable, public URL unlikely to be a bot wall: example.com is reserved
	// for documentation and always serves a trivial page, so a successful fetch
	// proves the BrightData proxy path works without coupling to any one job
	// board's anti-bot behaviour.
	target := envOrDefault("NOMI_BRIGHTDATA_SMOKE_URL", "https://example.com")

	c := NewHTTPClient(customer, zone, key, port)
	got, err := c.Fetch(context.Background(), target)
	if err != nil {
		t.Fatalf("smoke Fetch %s: %v", target, err)
	}
	if got == "" {
		t.Fatalf("smoke: expected a non-empty body from %s, got empty", target)
	}
	t.Logf("smoke: fetched %d bytes from %s", len(got), target)
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
