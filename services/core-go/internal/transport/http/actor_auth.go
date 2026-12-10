package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"accmis-oag-platform/core-go/internal/db"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/danielgtaylor/huma/v2"
)

type actorContextKey struct{}

func actorFromContext(ctx context.Context) db.ActorClaims {
	actor, _ := ctx.Value(actorContextKey{}).(db.ActorClaims)
	return actor
}

// StripActorHeaders discards client-supplied identity headers at the HTTP boundary.
func StripActorHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name := range r.Header {
			if strings.HasPrefix(strings.ToLower(name), "x-actor-") {
				delete(r.Header, name)
			}
		}
		next.ServeHTTP(w, r)
	})
}

type ActorAuth struct {
	verifier *oidc.IDTokenVerifier
}

// NewActorAuth uses the configured Keycloak signing keys, issuer and API audience.
// The JWKS URL can use an internal address even when the issuer is public.
func NewActorAuth(ctx context.Context, issuer, jwksURL, audience string) ActorAuth {
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(ctx, &http.Client{Timeout: 5 * time.Second}), jwksURL)
	return ActorAuth{verifier: oidc.NewVerifier(issuer, keys, &oidc.Config{
		ClientID:             audience,
		SupportedSigningAlgs: []string{oidc.RS256},
	})}
}

func (auth ActorAuth) requireActor(api huma.API, requireRole bool) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		token, ok := bearerToken(ctx.Header("Authorization"))
		if !ok {
			writeActorUnauthorized(api, ctx)
			return
		}
		verified, err := auth.verifier.Verify(ctx.Context(), token)
		if err != nil || strings.TrimSpace(verified.Subject) == "" {
			writeActorUnauthorized(api, ctx)
			return
		}
		var claims struct {
			Type        string          `json:"typ"`
			ACR         string          `json:"acr"`
			P105Roll    json.RawMessage `json:"p105_roll_number"`
			RealmAccess struct {
				Roles []string `json:"roles"`
			} `json:"realm_access"`
		}
		if err := verified.Claims(&claims); err != nil || claims.Type != "Bearer" {
			writeActorUnauthorized(api, ctx)
			return
		}

		actor := db.ActorClaims{Subject: verified.Subject, ACR: claims.ACR, P105RollNumber: p105FromClaim(claims.P105Roll)}
		if requireRole {
			for _, role := range claims.RealmAccess.Roles {
				if !db.IsRLSRole(role) {
					continue
				}
				if actor.Role != "" && actor.Role != role {
					_ = huma.WriteErr(api, ctx, http.StatusForbidden, "bearer token has multiple ACCMIS roles")
					return
				}
				actor.Role = role
			}
			if actor.Role == "" {
				_ = huma.WriteErr(api, ctx, http.StatusForbidden, "bearer token has no ACCMIS role")
				return
			}
		}
		next(huma.WithValue(ctx, actorContextKey{}, actor))
	}
}

// optionalActor validates a Bearer token when Authorization is present (failing closed on
// invalid tokens) and allows unauthenticated requests to proceed without an actor.
func (auth ActorAuth) optionalActor(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		rawAuth := strings.TrimSpace(ctx.Header("Authorization"))
		if rawAuth == "" {
			next(ctx)
			return
		}
		token, ok := bearerToken(rawAuth)
		if !ok {
			writeActorUnauthorized(api, ctx)
			return
		}
		verified, err := auth.verifier.Verify(ctx.Context(), token)
		if err != nil || strings.TrimSpace(verified.Subject) == "" {
			writeActorUnauthorized(api, ctx)
			return
		}
		var claims struct {
			Type        string          `json:"typ"`
			ACR         string          `json:"acr"`
			P105Roll    json.RawMessage `json:"p105_roll_number"`
			RealmAccess struct {
				Roles []string `json:"roles"`
			} `json:"realm_access"`
		}
		if err := verified.Claims(&claims); err != nil || claims.Type != "Bearer" {
			writeActorUnauthorized(api, ctx)
			return
		}
		actor := db.ActorClaims{Subject: verified.Subject, ACR: claims.ACR, P105RollNumber: p105FromClaim(claims.P105Roll)}
		for _, role := range claims.RealmAccess.Roles {
			if !db.IsRLSRole(role) {
				continue
			}
			if actor.Role != "" && actor.Role != role {
				_ = huma.WriteErr(api, ctx, http.StatusForbidden, "bearer token has multiple ACCMIS roles")
				return
			}
			actor.Role = role
		}
		next(huma.WithValue(ctx, actorContextKey{}, actor))
	}
}

var p105RollPattern = regexp.MustCompile(`^P\.105/\d{4,6}/\d{2}$`)

// p105FromClaim accepts the roll number as a string or a single-element array (Keycloak user
// attributes may serialise either way). Anything else, including several different values,
// yields "" so the caller is treated as having no roll.
func p105FromClaim(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		single = strings.TrimSpace(single)
		if p105RollPattern.MatchString(single) {
			return single
		}
		return ""
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err != nil || len(many) != 1 {
		return ""
	}
	value := strings.TrimSpace(many[0])
	if p105RollPattern.MatchString(value) {
		return value
	}
	return ""
}

func bearerToken(value string) (string, bool) {
	fields := strings.Fields(value)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return "", false
	}
	return fields[1], true
}

func writeActorUnauthorized(api huma.API, ctx huma.Context) {
	ctx.SetHeader("WWW-Authenticate", "Bearer")
	_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "valid Keycloak access token required")
}

func actorSecurity() []map[string][]string {
	return []map[string][]string{{"KeycloakBearer": {}}}
}
