/*
 * Access-token session store (memory only).
 *
 * This is session data, not demo tooling: the public intake reads the citizen identity claim from
 * it, and workstation pages read the staff role. It is deliberately separate from the demo UI
 * (StaffTokenBar, AgencySimulatorDrawer), which public routes must never load.
 *
 * - Held in this module's memory only: never localStorage, sessionStorage, cookies or URLs, and
 *   never logged. Closing or reloading the page drops it.
 * - Cleared automatically at the token's `exp`.
 * - Claims are decoded only for display and request shaping. They are NOT verified here; core-go
 *   verifies the signature, issuer and audience on every call.
 */
export interface TokenClaims {
  sub: string | null;
  roles: string[];
  acr: string | null;
  exp: number | null;
  complainantIdHash: string | null;
}

export interface StaffSession {
  token: string;
  claims: TokenClaims;
}

let session: StaffSession | null = null;
let expiryTimer: ReturnType<typeof setTimeout> | null = null;
const listeners = new Set<() => void>();

function emit(): void {
  for (const listener of listeners) listener();
}

function base64UrlToString(segment: string): string | null {
  try {
    const padded = segment.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(segment.length / 4) * 4, "=");
    const binary = atob(padded);
    const bytes = Uint8Array.from(binary, (ch) => ch.charCodeAt(0));
    return new TextDecoder().decode(bytes);
  } catch {
    return null;
  }
}

function asString(value: unknown): string | null {
  return typeof value === "string" && value.length > 0 ? value : null;
}

/** Reads (does not verify) the claims of a compact JWS. Returns null if it is not a JWT. */
export function readTokenClaims(token: string): TokenClaims | null {
  const parts = token.trim().split(".");
  if (parts.length !== 3) return null;
  const json = base64UrlToString(parts[1]);
  if (json === null) return null;
  let payload: unknown;
  try {
    payload = JSON.parse(json);
  } catch {
    return null;
  }
  if (typeof payload !== "object" || payload === null) return null;
  const record = payload as Record<string, unknown>;
  const realm = record.realm_access;
  const roles =
    typeof realm === "object" && realm !== null && Array.isArray((realm as Record<string, unknown>).roles)
      ? ((realm as Record<string, unknown>).roles as unknown[]).filter((role): role is string => typeof role === "string")
      : [];
  const hash = asString(record.complainant_id_hash);
  return {
    sub: asString(record.sub),
    roles,
    acr: asString(record.acr),
    exp: typeof record.exp === "number" && Number.isFinite(record.exp) ? record.exp : null,
    complainantIdHash: hash !== null && /^[0-9a-f]{64}$/i.test(hash) ? hash.toLowerCase() : null,
  };
}

export type SetTokenResult = "ok" | "malformed" | "expired";

export function setStaffToken(raw: string): SetTokenResult {
  const token = raw.trim().replace(/^Bearer\s+/i, "");
  const claims = readTokenClaims(token);
  if (claims === null) return "malformed";
  const nowSeconds = Date.now() / 1000;
  if (claims.exp !== null && claims.exp <= nowSeconds) return "expired";
  clearStaffToken();
  session = { token, claims };
  if (claims.exp !== null) {
    // setTimeout overflows above ~24.8 days; clamp and re-check on firing.
    const delayMs = Math.min((claims.exp - nowSeconds) * 1000, 2_147_000_000);
    expiryTimer = setTimeout(() => {
      if (session && session.claims.exp !== null && session.claims.exp <= Date.now() / 1000) clearStaffToken();
    }, delayMs);
  }
  emit();
  return "ok";
}

export function clearStaffToken(): void {
  if (expiryTimer !== null) clearTimeout(expiryTimer);
  expiryTimer = null;
  if (session === null) return;
  session = null;
  emit();
}

/** Current bearer token, or null. Expired tokens are never returned. */
export function getStaffToken(): string | null {
  if (session === null) return null;
  if (session.claims.exp !== null && session.claims.exp <= Date.now() / 1000) {
    clearStaffToken();
    return null;
  }
  return session.token;
}

/*
 * External-store API. This module imports no React hooks (it is reachable from Server Components
 * through api-client.ts); client components read it with
 *   useSyncExternalStore(subscribeStaffSession, getStaffSession, getServerStaffSession)
 */
export function subscribeStaffSession(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function getStaffSession(): StaffSession | null {
  return session;
}

export function getServerStaffSession(): StaffSession | null {
  return null;
}

// Mirrors core-go internal/db/rls_tx.go IsRLSRole.
const ACCMIS_ROLES = new Set([
  "CITIZEN",
  "CLERK",
  "COUNSEL",
  "PROSECUTOR",
  "MEDIATOR",
  "SUPERVISOR",
  "COMMISSIONER",
  "AUDITOR",
  "ADMIN",
  "ADVOCATE",
]);

/** The single ACCMIS role in the token, mirroring core-go's requireActor (one role only). */
export function accmisRole(claims: TokenClaims): string | null {
  const roles = claims.roles.filter((role) => ACCMIS_ROLES.has(role));
  return roles.length === 1 ? roles[0] : null;
}

