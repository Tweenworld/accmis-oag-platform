package httptransport

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

// clientIPKey is the context key under which the trusted client address is stored
// by ClientIPResolver.Middleware. Handlers never read forwarding headers directly.
type clientIPKey struct{}

// unattributedKey is used when no verified client address is available. All such
// requests share one rate-limit bucket, so missing attribution can only make
// throttling stricter, never looser.
const unattributedKey = "unattributed"

// ClientIPResolver derives the client address from the TCP peer. A forwarding
// header is consulted only when the direct peer is listed in TRUSTED_PROXY_CIDRS,
// and then only for the rightmost address that is not itself a trusted proxy.
//
// That matches Kong 3.9's behaviour: the gateway appends the address it observed
// (realip_remote_addr) to any inbound X-Forwarded-For, so a client-supplied header
// can only add entries to the left of the true peer.
type ClientIPResolver struct {
	trusted []netip.Prefix
}

// NewClientIPResolver parses a comma-separated list of IPs or CIDRs. An empty
// list trusts nothing, which is the safe default.
func NewClientIPResolver(cidrs string) (*ClientIPResolver, error) {
	resolver := &ClientIPResolver{}
	for _, raw := range strings.Split(cidrs, ",") {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			prefix, err := netip.ParsePrefix(entry)
			if err != nil {
				return nil, fmt.Errorf("TRUSTED_PROXY_CIDRS entry %q: %w", entry, err)
			}
			resolver.trusted = append(resolver.trusted, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(entry)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXY_CIDRS entry %q: %w", entry, err)
		}
		resolver.trusted = append(resolver.trusted, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return resolver, nil
}

func clientIPResolverFromEnv() *ClientIPResolver {
	resolver, err := NewClientIPResolver(os.Getenv("TRUSTED_PROXY_CIDRS"))
	if err != nil {
		// Fail closed: with no trusted proxies every request is keyed on the direct
		// peer, so forwarding headers are ignored rather than half-trusted.
		logger.Error("invalid TRUSTED_PROXY_CIDRS; X-Forwarded-For will be ignored", "err", err)
		return &ClientIPResolver{}
	}
	return resolver
}

func (r *ClientIPResolver) isTrusted(addr netip.Addr) bool {
	if r == nil {
		return false
	}
	for _, prefix := range r.trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// Middleware resolves the client address once per request and stores it for the
// handler. Invalid or absent peer information becomes the shared bucket.
func (r *ClientIPResolver) Middleware(ctx huma.Context, next func(huma.Context)) {
	next(huma.WithValue(ctx, clientIPKey{}, r.Resolve(ctx.RemoteAddr(), ctx.Header("X-Forwarded-For"))))
}

// Resolve returns the client address as a string. peerAddr is a host or host:port
// (the value of the request's RemoteAddr). A malformed chain fails closed.
func (r *ClientIPResolver) Resolve(peerAddr, forwardedFor string) string {
	peer, err := parsePeerAddr(peerAddr)
	if err != nil {
		return unattributedKey
	}
	if !r.isTrusted(peer) || strings.TrimSpace(forwardedFor) == "" {
		return peer.String()
	}

	hops := strings.Split(forwardedFor, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		if hop == "" {
			continue
		}
		addr, err := netip.ParseAddr(hop)
		if err != nil {
			// Do not guess past a malformed hop.
			return unattributedKey
		}
		if r.isTrusted(addr) {
			continue
		}
		return addr.String()
	}
	// Every hop was a trusted proxy: the direct peer is the best available answer.
	return peer.String()
}

func parsePeerAddr(peerAddr string) (netip.Addr, error) {
	host, _, err := net.SplitHostPort(strings.TrimSpace(peerAddr))
	if err == nil {
		return netip.ParseAddr(host)
	}
	// RemoteAddr is documented as host:port, but accept a bare IP too.
	return netip.ParseAddr(strings.TrimSpace(peerAddr))
}

// clientKey returns the verified client address stored by the middleware. Callers
// are rate-limit and audit paths; without the middleware they share one bucket.
func clientKey(ctx context.Context) string {
	if ip, ok := ctx.Value(clientIPKey{}).(string); ok && ip != "" {
		return ip
	}
	return unattributedKey
}
