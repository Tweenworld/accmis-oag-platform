package main

import (
	"testing"

	"accmis-oag-platform/core-go/internal/vaultpb"
)

func envMap(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestDemoEnvironmentRefusesUnsafeRuns(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"missing DEMO_MODE", map[string]string{"ENV": "demo"}},
		{"DEMO_MODE false", map[string]string{"ENV": "demo", "DEMO_MODE": "false"}},
		{"production", map[string]string{"ENV": "production", "DEMO_MODE": "true"}},
	}
	for _, tc := range cases {
		if err := demoEnvironment(envMap(tc.env)); err == nil {
			t.Fatalf("%s: expected refusal, got nil", tc.name)
		}
	}
}

func TestDemoEnvironmentAllowsExplicitDemo(t *testing.T) {
	for _, env := range []string{"", "demo", "development", "staging"} {
		if err := demoEnvironment(envMap(map[string]string{"ENV": env, "DEMO_MODE": "true"})); err != nil {
			t.Fatalf("ENV=%q: expected demo run to be allowed, got %v", env, err)
		}
	}
}

func TestCheckSignedResponseRejectsIncompleteResponses(t *testing.T) {
	full := func() *vaultpb.SignCoGSCertificateResponse {
		return &vaultpb.SignCoGSCertificateResponse{
			QrCborBase45Token:  "TOKEN",
			QrCborSignatureHex: "SIG",
			SignedPdfWormKey:   "worm/cogs/COGS-2026-90001/x.pdf",
		}
	}
	if err := checkSignedResponse(full()); err != nil {
		t.Fatalf("complete response rejected: %v", err)
	}
	for _, mutate := range []func(*vaultpb.SignCoGSCertificateResponse){
		func(r *vaultpb.SignCoGSCertificateResponse) { r.QrCborBase45Token = "" },
		func(r *vaultpb.SignCoGSCertificateResponse) { r.QrCborSignatureHex = " " },
		func(r *vaultpb.SignCoGSCertificateResponse) { r.SignedPdfWormKey = "" },
	} {
		broken := full()
		mutate(broken)
		if err := checkSignedResponse(broken); err == nil {
			t.Fatal("incomplete signing response must be rejected")
		}
	}
	if err := checkSignedResponse(nil); err == nil {
		t.Fatal("nil signing response must be rejected")
	}
}
