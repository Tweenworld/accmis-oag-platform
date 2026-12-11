package db

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidSecurityRole = errors.New("ERR_INVALID_SECURITY_ROLE")
	ErrMissingActorSubject = errors.New("ERR_MISSING_ACTOR_SUBJECT")
)

// ActorClaims represents the authenticated Keycloak 26.8.2 OIDC/FIDO2 identity.
type ActorClaims struct {
	Subject        string
	Role           string // CLERK, COUNSEL, PROSECUTOR, MEDIATOR, SUPERVISOR, COMMISSIONER, AUDITOR, ADVOCATE, CITIZEN
	OfficeRegionID string
	ACR            string // e.g. "mfa" for FIDO2 step-up sessions
	// P105RollNumber is the verified `p105_roll_number` token claim. It is bound to
	// `app.p105_roll_number` only for the ADVOCATE role; every other role binds "".
	P105RollNumber string
}

var allowedRLSRoles = map[string]bool{
	"CLERK":        true,
	"COUNSEL":      true,
	"PROSECUTOR":   true,
	"MEDIATOR":     true,
	"SUPERVISOR":   true,
	"COMMISSIONER": true,
	"AUDITOR":      true,
	"ADMIN":        true,
	"ADVOCATE":     true,
	"CITIZEN":      true,
}

// IsRLSRole reports whether role is an ACCMIS role accepted by the database.
func IsRLSRole(role string) bool {
	return allowedRLSRoles[role]
}

// WithRLSContext executes fn inside an atomic PostgreSQL 18.7 transaction where
// `app.user_role` and `app.user_sub` are bound via `SET LOCAL`.
// Because `ihadr_mediation_notes` has `FORCE ROW LEVEL SECURITY`, any query executed
// with `PROSECUTOR` or `COUNSEL` automatically yields 0 rows at the kernel level (R06).
func WithRLSContext(ctx context.Context, pool *pgxpool.Pool, claims ActorClaims, fn func(tx pgx.Tx) error) error {
	normalizedRole := strings.ToUpper(strings.TrimSpace(claims.Role))
	if !allowedRLSRoles[normalizedRole] {
		return fmt.Errorf("%w: unrecognized role %q", ErrInvalidSecurityRole, claims.Role)
	}
	if strings.TrimSpace(claims.Subject) == "" {
		return ErrMissingActorSubject
	}

	tx, err := pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel: pgx.ReadCommitted,
	})
	if err != nil {
		return fmt.Errorf("begin rls tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	// set_config(..., true) is equivalent to SET LOCAL and parameterizes safely against SQL injection.
	// Both `app.current_role` (e2e contract) and `app.user_role` (001 policy) are bound to the same
	// verified value; `app.actor_sub` mirrors `app.user_sub` for the ai_jobs owner policy.
	// `app.p105_roll_number` scopes ADVOCATE callers to complaints served on their own roll.
	roll := ""
	if normalizedRole == "ADVOCATE" {
		roll = strings.TrimSpace(claims.P105RollNumber)
	}
	if _, err := tx.Exec(ctx,
		`SELECT set_config('app.user_role', $1, true),
		        set_config('app.current_role', $1, true),
		        set_config('app.user_sub', $2, true),
		        set_config('app.actor_sub', $2, true),
		        set_config('app.p105_roll_number', $3, true)`,
		normalizedRole, claims.Subject, roll); err != nil {
		return fmt.Errorf("bind local rls session variables: %w", err)
	}

	if err := fn(tx); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit rls tx: %w", err)
	}
	return nil
}
