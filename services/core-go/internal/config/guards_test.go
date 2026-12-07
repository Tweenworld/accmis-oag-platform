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
