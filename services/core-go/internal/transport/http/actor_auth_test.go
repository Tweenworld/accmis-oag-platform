package httptransport

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	jose "github.com/go-jose/go-jose/v4"

	"accmis-oag-platform/core-go/internal/db"
	"accmis-oag-platform/core-go/internal/identity"
)

const (
	testIssuer   = "https://keycloak.example.test/realms/acc-staff"
	testAudience = "accmis-core-go-api"
)

func testActorAuth(t *testing.T) (ActorAuth, func(map[string]any, bool) string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "staff-key", Algorithm: "RS256", Use: "sig"},
		}})
	}))
	t.Cleanup(jwks.Close)

	return NewActorAuth(t.Context(), testIssuer, jwks.URL, testAudience), func(overrides map[string]any, otherSigner bool) string {
		t.Helper()
		claims := map[string]any{
			"iss": testIssuer, "aud": testAudience, "exp": time.Now().Add(time.Minute).Unix(),
			"sub": "staff-sub", "typ": "Bearer", "acr": "mfa",
			"realm_access": map[string][]string{"roles": {"SUPERVISOR", "offline_access"}},
		}
		for name, value := range overrides {
			claims[name] = value
		}
		signingKey := key
		if otherSigner {
			signingKey = otherKey
		}
		signer, err := jose.NewSigner(jose.SigningKey{
			Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: signingKey, KeyID: "staff-key"},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(claims)
		if err != nil {
			t.Fatal(err)
		}
		signed, err := signer.Sign(payload)
		if err != nil {
			t.Fatal(err)
		}
		token, err := signed.CompactSerialize()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
}

func TestActorAuthentication(t *testing.T) {
	auth, token := testActorAuth(t)
	router := chi.NewMux()
	router.Use(StripActorHeaders)
	api := humachi.New(router, huma.DefaultConfig("test", "1.0.0"))
	api.Adapter().Handle(&huma.Operation{Method: http.MethodGet, Path: "/actor"},
		huma.Middlewares{auth.requireActor(api, true)}.Handler(func(ctx huma.Context) {
			if ctx.Header("X-Actor-Sub") != "" || ctx.Header("X-Actor-Extra") != "" {
				t.Error("request retained client actor headers")
			}
			actor := actorFromContext(ctx.Context())
			if actor.Subject != "staff-sub" || actor.Role != "SUPERVISOR" || actor.ACR != "mfa" {
				t.Errorf("unexpected authenticated actor: %+v", actor)
			}
			ctx.SetStatus(http.StatusNoContent)
		}))

	for _, tc := range []struct {
		name       string
		overrides  map[string]any
		otherKey   bool
		noToken    bool
		wantStatus int
	}{
		{name: "valid access token", wantStatus: 204},
		{name: "no token", noToken: true, wantStatus: 401},
		{name: "untrusted signer", otherKey: true, wantStatus: 401},
		{name: "wrong issuer", overrides: map[string]any{"iss": "https://other.example.test"}, wantStatus: 401},
		{name: "wrong audience", overrides: map[string]any{"aud": "different-api"}, wantStatus: 401},
		{name: "expired", overrides: map[string]any{"exp": time.Now().Add(-time.Minute).Unix()}, wantStatus: 401},
		{name: "wrong token type", overrides: map[string]any{"typ": "ID"}, wantStatus: 401},
		{name: "missing subject", overrides: map[string]any{"sub": ""}, wantStatus: 401},
		{name: "missing app role", overrides: map[string]any{"realm_access": nil}, wantStatus: 403},
		{name: "ambiguous app role", overrides: map[string]any{
			"realm_access": map[string][]string{"roles": {"COUNSEL", "MEDIATOR"}},
		}, wantStatus: 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/actor", nil)
			req.Header.Set("X-Actor-Sub", "header-subject")
			req.Header.Set("X-Actor-Role", "MEDIATOR")
			req.Header.Set("X-Actor-ACR", "header-acr")
			req.Header.Set("X-Actor-Extra", "extra-header")
			if !tc.noToken {
				req.Header.Set("Authorization", "Bearer "+token(tc.overrides, tc.otherKey))
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.wantStatus {
				t.Errorf("got HTTP %d, want %d: %s", w.Code, tc.wantStatus, w.Body)
			}
		})
	}
}

func TestActorRoutesRequireAuthentication(t *testing.T) {
	auth, token := testActorAuth(t)
	router := chi.NewMux()
	router.Use(StripActorHeaders)
	api := humachi.New(router, huma.DefaultConfig("test", "1.0.0"))
	RegisterRoutes(api, nil, auth)
	RegisterVaultRoutes(api, nil, nil, nil, auth)

	for _, route := range []struct{ method, path string }{
		{"POST", "/api/v1/workbench/complaints/291e07fa-da15-4a54-8cf2-cad00dd9aa51/ihadr-notes"},
		{"POST", "/api/v1/evidence/seal"},
		{"GET", "/api/v1/workbench/complaints/291e07fa-da15-4a54-8cf2-cad00dd9aa51/tiles"},
		{"POST", "/api/v1/workbench/supervisor/batch-approve"},
		{"POST", "/api/v1/admin/ediscovery/export"},
	} {
		t.Run(route.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(route.method, route.path, nil))
			if w.Code != http.StatusUnauthorized {
				t.Errorf("got HTTP %d, want 401: %s", w.Code, w.Body)
			}
		})
	}

	for _, tc := range []struct {
		acr  string
		want int
	}{
		{"1", http.StatusForbidden},
		{"mfa", http.StatusServiceUnavailable}, // Auth passed; test router has no Temporal client.
	} {
		req := httptest.NewRequest("POST", "/api/v1/workbench/supervisor/batch-approve", strings.NewReader(`{"items":[]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token(map[string]any{"acr": tc.acr}, false))
		req.Header.Set("X-Actor-ACR", "mfa")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("for token ACR %q got HTTP %d, want %d: %s", tc.acr, w.Code, tc.want, w.Body)
		}
	}
}

func TestSubpoenaApprovalBinding(t *testing.T) {
	auth, token := testActorAuth(t)
	router := chi.NewMux()
	router.Use(StripActorHeaders)
	api := humachi.New(router, huma.DefaultConfig("test", "1"))
	RegisterVaultRoutes(api, nil, nil, nil, auth)
	for _, tc := range []struct {
		name, subject, acr, reference string
		refs                          []string
		wrongKey                      bool
		want                          int
	}{
		{"matching set", "checker", "mfa", "ref", []string{"b", "a"}, false, 503},
		{"extra complaint", "checker", "mfa", "ref", []string{"a"}, false, 403},
		{"different subpoena", "checker", "mfa", "other", []string{"a", "b"}, false, 403},
		{"same officer", "staff-sub", "mfa", "ref", []string{"a", "b"}, false, 403},
		{"no MFA", "checker", "1", "ref", []string{"a", "b"}, false, 403},
		{"invalid signature", "checker", "mfa", "ref", []string{"a", "b"}, true, 403},
	} {
		req := httptest.NewRequest("POST", "/api/v1/admin/ediscovery/export", strings.NewReader(`{"subpoena_reference":"ref","requesting_authority":"EACC","bates_prefix":"B","complaint_refs":["a","b"]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token(nil, false))
		req.Header.Set("X-Subpoena-Approval", token(map[string]any{"sub": tc.subject, "acr": tc.acr, "subpoena_export_approval": map[string]any{"requester_sub": "staff-sub", "subpoena_reference": tc.reference, "complaint_refs": tc.refs}}, tc.wrongKey))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%s: got %d, want %d: %s", tc.name, w.Code, tc.want, w.Body)
		}
	}
}

func TestIntakeRequiresIdempotencyKeyAndConfiguredDatabase(t *testing.T) {
	auth, _ := testActorAuth(t)
	router := chi.NewMux()
	api := humachi.New(router, huma.DefaultConfig("test", "1"))

	hasher, err := identity.NewComplainantHasher("a-test-pepper-value-1234", 1)
	if err != nil {
		t.Fatal(err)
	}
	tracker, err := identity.NewTrackingCodeDeriver(identity.DevTrackingCodeKey, 1)
	if err != nil {
		t.Fatal(err)
	}
	RegisterIntakeRoutes(api, nil, hasher, tracker, ActorAuth{})

	body := `{"intake_channel":"ECITIZEN","county_code":1,"narrative_text":"request advice"}`

	// No idempotency key: rejected by validation before any write.
	req := httptest.NewRequest("POST", "/api/v1/complaints/intake", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code < 400 || w.Code >= 500 {
		t.Fatalf("missing X-Idempotency-Key: got %d, want a 4xx: %s", w.Code, w.Body)
	}

	// Crisis is not an early-return path any more; with no database the handler fails closed.
	req = httptest.NewRequest("POST", "/api/v1/complaints/intake", strings.NewReader(`{"intake_channel":"ECITIZEN","county_code":1,"narrative_text":"I want to die"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Idempotency-Key", "crisis-0001")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("crisis without a database: got %d, want 503: %s", w.Code, w.Body)
	}

	// A forged role header must not become the actor the route sees.
	_ = auth
	router2 := chi.NewMux()
	router2.Use(StripActorHeaders)
	var seen db.ActorClaims
	router2.Get("/whoami", func(w http.ResponseWriter, r *http.Request) {
		seen = actorFromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	})
	req = httptest.NewRequest("GET", "/whoami", nil)
	req.Header.Set("X-Actor-Role", "SUPERVISOR")
	req.Header.Set("X-Actor-Sub", "attacker")
	w = httptest.NewRecorder()
	router2.ServeHTTP(w, req)
	if seen.Role != "" || seen.Subject != "" || req.Header.Get("X-Actor-Role") != "" {
		t.Fatalf("forged X-Actor-* header influenced actor: %+v", seen)
	}
}
