// Package config holds process-startup configuration rules that must be identical
// for every core-go binary (api, worker).
package config

import (
	"fmt"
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
