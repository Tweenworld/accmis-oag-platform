package httptransport

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

func TestClientIPResolverIgnoresUntrustedForwardingHeaders(t *testing.T) {
	resolver, err := NewClientIPResolver("")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name         string
		peer         string
		forwardedFor string
		want         string
	}{
		{"plain peer", "198.51.100.10:4000", "", "198.51.100.10"},
		{"spoofed header from untrusted peer", "198.51.100.10:4000", "203.0.113.9, 10.0.0.1", "198.51.100.10"},
		{"bare peer", "198.51.100.11", "1.2.3.4", "198.51.100.11"},
		{"missing peer", "", "1.2.3.4", unattributedKey},
		{"malformed peer", "not-an-address", "1.2.3.4", unattributedKey},
	}
	for _, tc := range cases {
		if got := resolver.Resolve(tc.peer, tc.forwardedFor); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestClientIPResolverUsesRightmostUntrustedHop(t *testing.T) {
	resolver, err := NewClientIPResolver("203.0.113.0/24, 10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name         string
		peer         string
		forwardedFor string
		want         string
	}{
		// Kong appends the address it observed, so the rightmost entry is the client
		// and anything the client invented sits to its left.
		{"client spoof on the left", "203.0.113.9:4000", "1.2.3.4, 9.9.9.9, 198.51.100.7", "198.51.100.7"},
		// Two proxies deep: skip the trusted hop instead of returning it.
		{"trusted hop in the chain", "203.0.113.9:4000", "1.2.3.4, 10.1.2.3", "1.2.3.4"},
		{"all hops trusted", "203.0.113.9:4000", "10.1.2.3", "203.0.113.9"},
		{"malformed left of the trusted hop", "203.0.113.9:4000", "garbage, 10.1.2.3", unattributedKey},
		{"header absent", "203.0.113.9:4000", "", "203.0.113.9"},
	}
	for _, tc := range cases {
		if got := resolver.Resolve(tc.peer, tc.forwardedFor); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestClientIPResolverRejectsInvalidConfiguration(t *testing.T) {
	for _, bad := range []string{"not-an-ip", "10.0.0.0/99", "10.0.0.0/8, nope"} {
		if _, err := NewClientIPResolver(bad); err == nil {
			t.Errorf("TRUSTED_PROXY_CIDRS=%q was accepted, want an error", bad)
		}
	}
}

// TestVerifyRateLimitIgnoresSpoofedForwardingHeader proves the bucket is keyed on
// the real peer: a different spoofed X-Forwarded-For on every request does not
// reset the limit. It uses a nil database on purpose: the client limiter runs
// before any storage access, so the 61st request must be a 429, not a 503.
func TestVerifyRateLimitIgnoresSpoofedForwardingHeader(t *testing.T) {
	t.Setenv("TRUSTED_PROXY_CIDRS", "203.0.113.0/24")

	router := chi.NewMux()
	RegisterPublicVerifyRoutes(humachi.New(router, huma.DefaultConfig("test", "1")), nil, nil)

	send := func(i int) int {
		serial := fmt.Sprintf("COGS-2026-%05d", 10000+i) // unique, so only the client bucket accumulates
		req := httptest.NewRequest(http.MethodGet, "/api/v1/public/cogs/verify?serial="+serial, nil)
		req.RemoteAddr = "203.0.113.9:4000" // the trusted gateway (Kong) peer
		// A different spoofed value each time, followed by the address Kong observed.
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.18.%d.%d, 192.0.2.77", i/256, i%256))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}

	for i := 0; i < 60; i++ {
		if code := send(i); code != http.StatusServiceUnavailable {
			t.Fatalf("request %d: got %d, want 503 (allowed, then no database)", i+1, code)
		}
	}
	if code := send(60); code != http.StatusTooManyRequests {
		t.Fatalf("61st request with a fresh spoofed header: got %d, want 429", code)
	}
}
