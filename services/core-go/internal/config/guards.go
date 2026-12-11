// Package config holds process-startup configuration rules that must be identical
// for every core-go binary (api, worker).
package config

import (
	"fmt"
	"net/url"
	"strings"
)

// demoFlagEnvVars are the flags that enable demo-only behaviour. They must never be
// set on a production deployment: a demo token route or a seeded "valid" certificate
// in a real register would let the system vouch for facts that are not true.
var demoFlagEnvVars = []string{
	"DEMO_MODE",
	"NEXT_PUBLIC_DEMO_MODE",
	"DEMO_PERSONAS",
	"DEMO_TOKEN_ROUTE",
}

// Truthy reports whether a configuration value means "enabled".
// Only the literal values true, 1, yes and on (case-insensitive) count; an empty
// value, "0" and any unparseable value are treated as disabled so that an
// operator typo cannot silently enable a demo surface.
func Truthy(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "on":
		return true
	default:
		return false
	}
}

// IsProduction reports whether ENV names the production deployment.
func IsProduction(env string) bool {
	return strings.EqualFold(strings.TrimSpace(env), "production")
}

// EnforceDemoGuards refuses to start a production process that has any demo flag set.
// It is called before any listener or database pool is opened so the failure is loud
// and immediate. The returned error names every offending variable but never echoes
// secret values.
func EnforceDemoGuards(env string, getenv func(string) string) error {
	if getenv == nil || !IsProduction(env) {
		return nil
	}
	offending := make([]string, 0, len(demoFlagEnvVars))
	for _, name := range demoFlagEnvVars {
		if Truthy(getenv(name)) {
			offending = append(offending, name)
		}
	}
	if len(offending) == 0 {
		return nil
	}
	return fmt.Errorf("refusing to start with ENV=production while demo flags are enabled: %s", strings.Join(offending, ", "))
}

// EnforceSecretGuards refuses to start a production process if COMPLAINANT_ID_PEPPER
// or TRACKING_CODE_KEY is missing, too short, or set to a known development value.
func EnforceSecretGuards(env string, getenv func(string) string) error {
	if getenv == nil || !IsProduction(env) {
		return nil
	}
	pepper := strings.TrimSpace(getenv("COMPLAINANT_ID_PEPPER"))
	if len(pepper) < 16 || pepper == "accmis-dev-only-pepper-not-for-production" {
		return fmt.Errorf("refusing to start with ENV=production: COMPLAINANT_ID_PEPPER is missing, too short, or a development default")
	}
	trackingKey := strings.TrimSpace(getenv("TRACKING_CODE_KEY"))
	if len(trackingKey) < 32 || trackingKey == "accmis-dev-only-tracking-code-key-not-for-prod-32b" {
		return fmt.Errorf("refusing to start with ENV=production: TRACKING_CODE_KEY is missing, shorter than 32 bytes, or a development default")
	}
	return nil
}

// EnforceIssuerGuards refuses to start a production process if KEYCLOAK_ISSUER_URL is
// missing or points at a demo realm (for example /realms/acc-demo).
func EnforceIssuerGuards(env, issuerURL, jwksURL string) error {
	if !IsProduction(env) {
		return nil
	}
	trimmedIssuer := strings.TrimSpace(issuerURL)
	if trimmedIssuer == "" {
		return fmt.Errorf("refusing to start with ENV=production: KEYCLOAK_ISSUER_URL must be explicitly configured")
	}
	for label, raw := range map[string]string{
		"KEYCLOAK_ISSUER_URL": trimmedIssuer,
		"KEYCLOAK_JWKS_URL":   strings.TrimSpace(jwksURL),
	} {
		if raw == "" {
			continue
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return fmt.Errorf("refusing to start with ENV=production: %s is not a valid URL", label)
		}
		segments := strings.Split(strings.ToLower(strings.Trim(parsed.Path, "/")), "/")
		for i := 0; i+1 < len(segments); i++ {
			if segments[i] == "realms" && strings.Contains(segments[i+1], "demo") {
				return fmt.Errorf("refusing to start with ENV=production: %s targets demo realm %q", label, segments[i+1])
			}
		}
	}
	return nil
}
