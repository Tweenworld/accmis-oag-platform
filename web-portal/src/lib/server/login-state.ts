import crypto from "node:crypto";

/*
 * OIDC login-state carried in a short-lived, HttpOnly, SameSite=Lax cookie.
 *
 * The cookie holds the CSRF `state`, the PKCE code verifier and the OIDC nonce. It is never
 * logged, never sent to the browser as JSON and never trusted after its five-minute lifetime.
 * PKCE binds the authorization code to this browser: an intercepted code cannot be exchanged
 * without the verifier held here.
 */

export interface LoginState {
  state: string;
  codeVerifier: string;
  nonce: string;
  returnTo: string;
  createdAtMs: number;
}

function randomToken(): string {
  return crypto.randomBytes(32).toString("base64url");
}

export function newLoginState(returnTo: string): LoginState {
  return {
    state: randomToken(),
    codeVerifier: randomToken(),
    nonce: randomToken(),
    returnTo,
    createdAtMs: Date.now(),
  };
}

export function pkceChallenge(codeVerifier: string): string {
  return crypto.createHash("sha256").update(codeVerifier, "utf8").digest("base64url");
}

export function encodeLoginState(value: LoginState): string {
  return Buffer.from(JSON.stringify(value), "utf8").toString("base64url");
}

export function decodeLoginState(raw: string): LoginState | null {
  let parsed: unknown;
  try {
    parsed = JSON.parse(Buffer.from(raw, "base64url").toString("utf8"));
  } catch {
    return null;
  }
  if (typeof parsed !== "object" || parsed === null) return null;
  const record = parsed as Record<string, unknown>;
  const state = typeof record.state === "string" ? record.state : "";
  const codeVerifier = typeof record.codeVerifier === "string" ? record.codeVerifier : "";
  const nonce = typeof record.nonce === "string" ? record.nonce : "";
  const returnTo = typeof record.returnTo === "string" ? record.returnTo : "/sign-in";
  const createdAtMs = typeof record.createdAtMs === "number" ? record.createdAtMs : 0;
  if (state.length < 32 || codeVerifier.length < 32 || nonce.length < 16) return null;
  return { state, codeVerifier, nonce, returnTo, createdAtMs };
}

/**
 * Only same-origin, absolute-path destinations are allowed. Protocol-relative (`//evil`) and
 * absolute URLs are rejected so the callback cannot be used as an open redirect.
 */
export function safeReturnTo(raw: string | null): string {
  if (raw === null) return "/";
  if (!raw.startsWith("/") || raw.startsWith("//")) return "/";
  if (raw.includes("\\") || raw.includes("\n") || raw.includes("\r")) return "/";
  return raw;
}
