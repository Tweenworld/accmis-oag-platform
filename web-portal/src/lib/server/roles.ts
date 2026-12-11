/*
 * The ACCMIS role vocabulary, mirroring db.IsRLSRole in
 * services/core-go/internal/db/rls_tx.go and the realm roles in infra/keycloak.
 *
 * Exactly one of these roles may be present on a token. A token with zero or more
 * than one is rejected rather than guessed at.
 */
export const ACCMIS_ROLES = [
  "CLERK",
  "COUNSEL",
  "PROSECUTOR",
  "MEDIATOR",
  "SUPERVISOR",
  "COMMISSIONER",
  "AUDITOR",
  "ADMIN",
  "ADVOCATE",
  "CITIZEN",
] as const;

export type AccmisRole = (typeof ACCMIS_ROLES)[number];

const ROLE_SET: ReadonlySet<string> = new Set(ACCMIS_ROLES);

export function isAccmisRole(value: string): value is AccmisRole {
  return ROLE_SET.has(value);
}

/** Returns the single ACCMIS role in a list, or null when there is not exactly one. */
export function singleAccmisRole(roles: readonly string[]): AccmisRole | null {
  const matched = roles.filter((role) => ROLE_SET.has(role));
  return matched.length === 1 ? (matched[0] as AccmisRole) : null;
}
