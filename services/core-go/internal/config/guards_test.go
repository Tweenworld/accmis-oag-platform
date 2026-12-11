package config

import "testing"

func envMap(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestEnforceDemoGuardsAllowsDevelopment(t *testing.T) {
	for _, env := range []string{"", "demo", "development", "staging"} {
		if err := EnforceDemoGuards(env, envMap(map[string]string{"DEMO_MODE": "true"})); err != nil {
			t.Fatalf("env %q: expected demo flags to be allowed outside production, got %v", env, err)
		}
	}
}

func TestEnforceDemoGuardsAllowsCleanProduction(t *testing.T) {
	if err := EnforceDemoGuards("production", envMap(map[string]string{"DEMO_MODE": "false"})); err != nil {
		t.Fatalf("expected clean production to start, got %v", err)
	}
}

func TestEnforceDemoGuardsRejectsEveryDemoFlagInProduction(t *testing.T) {
	for _, name := range demoFlagEnvVars {
		for _, value := range []string{"true", "TRUE", "1", "yes", "on"} {
			err := EnforceDemoGuards("Production", envMap(map[string]string{name: value}))
			if err == nil {
				t.Fatalf("%s=%s in production must be rejected", name, value)
			}
		}
	}
}

func TestTruthyRejectsUnparseableValues(t *testing.T) {
	for _, value := range []string{"", "0", "false", "no", "off", "production", " "} {
		if Truthy(value) {
			t.Fatalf("value %q must not enable demo mode", value)
		}
	}
}

func TestEnforceSecretGuards(t *testing.T) {
	valid := map[string]string{
		"COMPLAINANT_ID_PEPPER": "a-real-production-pepper-over-16-chars",
		"TRACKING_CODE_KEY":     "a-real-production-tracking-key-over-32-bytes-long",
	}
	if err := EnforceSecretGuards("production", envMap(valid)); err != nil {
		t.Fatalf("valid production secrets rejected: %v", err)
	}
	for _, bad := range []map[string]string{
		{"COMPLAINANT_ID_PEPPER": "", "TRACKING_CODE_KEY": valid["TRACKING_CODE_KEY"]},
		{"COMPLAINANT_ID_PEPPER": "short", "TRACKING_CODE_KEY": valid["TRACKING_CODE_KEY"]},
		{"COMPLAINANT_ID_PEPPER": "accmis-dev-only-pepper-not-for-production", "TRACKING_CODE_KEY": valid["TRACKING_CODE_KEY"]},
		{"COMPLAINANT_ID_PEPPER": valid["COMPLAINANT_ID_PEPPER"], "TRACKING_CODE_KEY": ""},
		{"COMPLAINANT_ID_PEPPER": valid["COMPLAINANT_ID_PEPPER"], "TRACKING_CODE_KEY": "too-short"},
		{"COMPLAINANT_ID_PEPPER": valid["COMPLAINANT_ID_PEPPER"], "TRACKING_CODE_KEY": "accmis-dev-only-tracking-code-key-not-for-prod-32b"},
	} {
		if err := EnforceSecretGuards("production", envMap(bad)); err == nil {
			t.Fatalf("expected EnforceSecretGuards to reject %v", bad)
		}
	}
}

func TestEnforceIssuerGuards(t *testing.T) {
	if err := EnforceIssuerGuards("demo", "http://localhost:8080/realms/acc-demo", ""); err != nil {
		t.Fatalf("expected demo env to allow acc-demo issuer, got %v", err)
	}
	if err := EnforceIssuerGuards("production", "https://sso.oag.go.ke/realms/acc-staff", "https://keycloak:8080/realms/acc-staff/protocol/openid-connect/certs"); err != nil {
		t.Fatalf("expected production acc-staff issuer to pass, got %v", err)
	}
	for _, tc := range []struct {
		issuer string
		jwks   string
	}{
		{"", ""},
		{"http://localhost:8080/realms/acc-demo", ""},
		{"https://sso.oag.go.ke/realms/acc-staff", "http://keycloak:8080/realms/acc-demo/protocol/openid-connect/certs"},
		{"not-a-url", ""},
	} {
		if err := EnforceIssuerGuards("production", tc.issuer, tc.jwks); err == nil {
			t.Fatalf("expected EnforceIssuerGuards(production, %q, %q) to fail", tc.issuer, tc.jwks)
		}
	}
}
