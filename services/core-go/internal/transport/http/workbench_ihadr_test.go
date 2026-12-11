package httptransport

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"accmis-oag-platform/core-go/internal/domain"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-jose/go-jose/v4"
)

func newTestWorkbenchAPI(t *testing.T) (http.Handler, func(sub, role string) string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	const issuer = "https://sso.example.invalid/realms/acc-test"
	const audience = "accmis-core-go-api"
	keyID := "test-kid-1"
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: priv}, (&jose.SignerOptions{}).WithHeader("kid", keyID))
	if err != nil {
		t.Fatalf("jose signer: %v", err)
	}
	staticKeys := &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&priv.PublicKey}}
	auth := ActorAuth{
		verifier: oidc.NewVerifier(issuer, staticKeys, &oidc.Config{
			ClientID:             audience,
			SupportedSigningAlgs: []string{oidc.RS256},
		}),
	}
	wrapper, err := domain.NewLocalFallbackWrapper("test-ihadr-wrap-key-non-production-only")
	if err != nil {
		t.Fatalf("wrapper: %v", err)
	}

	router := chi.NewMux()
	api := humachi.New(router, huma.DefaultConfig("test", "1.0.0"))
	RegisterWorkbenchIHADRRoutes(api, nil, wrapper, auth)

	mint := func(sub, role string) string {
		claims := map[string]any{
			"iss": issuer,
			"aud": audience,
			"sub": sub,
			"typ": "Bearer",
			"exp": time.Now().Add(5 * time.Minute).Unix(),
			"realm_access": map[string]any{
				"roles": func() []string {
					if role == "" {
						return []string{}
					}
					return []string{role}
				}(),
			},
		}
		raw, _ := json.Marshal(claims)
		jws, sErr := signer.Sign(raw)
		if sErr != nil {
			t.Fatalf("sign jwt: %v", sErr)
		}
		compact, cErr := jws.CompactSerialize()
		if cErr != nil {
			t.Fatalf("compact jwt: %v", cErr)
		}
		return compact
	}
	return router, mint
}

func TestIHADRNotesUniformRefusalByRole(t *testing.T) {
	handler, mint := newTestWorkbenchAPI(t)
	cid := "33333333-3333-7333-8333-000000000001"

	// Unauthenticated -> 401
	req := httptest.NewRequest(http.MethodGet, "/api/v1/workbench/complaints/"+cid+"/ihadr-notes", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated GET, got %d", rec.Code)
	}

	// Token with no role -> 403
	req = httptest.NewRequest(http.MethodGet, "/api/v1/workbench/complaints/"+cid+"/ihadr-notes", nil)
	req.Header.Set("Authorization", "Bearer "+mint("sub-norole", ""))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for no-role GET, got %d", rec.Code)
	}

	// COUNSEL, PROSECUTOR, CLERK, ADVOCATE, SUPERVISOR all get the exact same 403 refusal on GET and POST.
	var firstGetBody string
	var firstPostBody string
	for _, role := range []string{"COUNSEL", "PROSECUTOR", "CLERK", "ADVOCATE", "SUPERVISOR"} {
		tok := mint("sub-"+role, role)

		gReq := httptest.NewRequest(http.MethodGet, "/api/v1/workbench/complaints/"+cid+"/ihadr-notes", nil)
		gReq.Header.Set("Authorization", "Bearer "+tok)
		gRec := httptest.NewRecorder()
		handler.ServeHTTP(gRec, gReq)
		if gRec.Code != http.StatusForbidden {
			t.Fatalf("role %s GET ihadr-notes: expected 403, got %d", role, gRec.Code)
		}
		if firstGetBody == "" {
			firstGetBody = gRec.Body.String()
		} else if gRec.Body.String() != firstGetBody {
			t.Fatalf("role %s GET refusal differed from COUNSEL", role)
		}

		pReq := httptest.NewRequest(http.MethodPost, "/api/v1/workbench/complaints/"+cid+"/ihadr-notes",
			bytes.NewBufferString(`{"note_text":"secret","session_outcome":"IN_PROGRESS"}`))
		pReq.Header.Set("Authorization", "Bearer "+tok)
		pReq.Header.Set("Content-Type", "application/json")
		pReq.Header.Set("X-Idempotency-Key", "idem-key-12345678")
		pRec := httptest.NewRecorder()
		handler.ServeHTTP(pRec, pReq)
		if pRec.Code != http.StatusForbidden {
			t.Fatalf("role %s POST ihadr-notes: expected 403, got %d", role, pRec.Code)
		}
		if firstPostBody == "" {
			firstPostBody = pRec.Body.String()
		} else if pRec.Body.String() != firstPostBody {
			t.Fatalf("role %s POST refusal differed from COUNSEL", role)
		}
	}

	// AUDITOR is read-only: POST must be 403, GET passes role check (returns 503 because test pool is nil).
	audTok := mint("sub-auditor", "AUDITOR")
	pReq := httptest.NewRequest(http.MethodPost, "/api/v1/workbench/complaints/"+cid+"/ihadr-notes",
		bytes.NewBufferString(`{"note_text":"secret","session_outcome":"IN_PROGRESS"}`))
	pReq.Header.Set("Authorization", "Bearer "+audTok)
	pReq.Header.Set("Content-Type", "application/json")
	pReq.Header.Set("X-Idempotency-Key", "idem-key-12345678")
	pRec := httptest.NewRecorder()
	handler.ServeHTTP(pRec, pReq)
	if pRec.Code != http.StatusForbidden {
		t.Fatalf("AUDITOR POST ihadr-notes: expected 403, got %d", pRec.Code)
	}

	gReq := httptest.NewRequest(http.MethodGet, "/api/v1/workbench/complaints/"+cid+"/ihadr-notes", nil)
	gReq.Header.Set("Authorization", "Bearer "+audTok)
	gRec := httptest.NewRecorder()
	handler.ServeHTTP(gRec, gReq)
	if gRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("AUDITOR GET ihadr-notes should pass role gate (503 on nil pool), got %d", gRec.Code)
	}
	_ = context.Background()
}
