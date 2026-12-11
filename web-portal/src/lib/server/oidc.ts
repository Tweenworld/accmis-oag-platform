import crypto from "node:crypto";
import { singleAccmisRole, type AccmisRole } from "./roles";

/*
 * Minimal, dependency-free RS256 access-token verification against a Keycloak JWKS endpoint.
 *
 * Identity and role are taken only from a token whose signature, issuer, audience and lifetime
 * have been checked here. The browser never supplies claims we trust, and we do not fall back to
 * unverified base64 decoding when verification fails.
 */

export interface VerifiedTokenClaims {
  sub: string;
  roles: string[];
  role: AccmisRole;
  acr: string | null;
  p105RollNumber: string | null;
  displayName: string | null;
  expiresAtMs: number;
}

interface Jwk {
  kty?: string;
  kid?: string;
  alg?: string;
  use?: string;
  n?: string;
  e?: string;
  [name: string]: unknown;
}

interface KeyCacheEntry {
  fetchedAtMs: number;
  keys: Map<string, crypto.KeyObject>;
}

const JWKS_TTL_MS = 5 * 60 * 1000;
const keyCache = new Map<string, KeyCacheEntry>();

function normalizeIssuer(issuer: string): string {
  return issuer.replace(/\/+$/, "");
}

async function fetchJwks(jwksUrl: string, force: boolean): Promise<Map<string, crypto.KeyObject>> {
  const cached = keyCache.get(jwksUrl);
  if (!force && cached !== undefined && Date.now() - cached.fetchedAtMs < JWKS_TTL_MS) {
    return cached.keys;
  }

  const response = await fetch(jwksUrl, { cache: "no-store" });
  if (!response.ok) {
    throw new Error(`JWKS request failed with status ${response.status}`);
  }
  const body = (await response.json()) as { keys?: Jwk[] };
  if (!Array.isArray(body.keys)) {
    throw new Error("JWKS response has no keys array");
  }

  const keys = new Map<string, crypto.KeyObject>();
  for (const jwk of body.keys) {
    if (typeof jwk.kid !== "string" || jwk.kid.length === 0) continue;
    if (jwk.kty !== "RSA") continue;
    if (jwk.use !== undefined && jwk.use !== "sig") continue;
    try {
      keys.set(jwk.kid, crypto.createPublicKey({ key: jwk as crypto.JsonWebKey, format: "jwk" }));
    } catch {
      // Skip a key this runtime cannot import; another key in the set may still verify.
    }
  }
  keyCache.set(jwksUrl, { fetchedAtMs: Date.now(), keys });
  return keys;
}

async function signingKey(jwksUrl: string, kid: string): Promise<crypto.KeyObject> {
  let keys = await fetchJwks(jwksUrl, false);
  let key = keys.get(kid);
  if (key === undefined) {
    // Key rotation: refresh once before refusing the token.
    keys = await fetchJwks(jwksUrl, true);
    key = keys.get(kid);
  }
  if (key === undefined) {
    throw new Error("no matching signing key for token");
  }
  return key;
}

function audienceContains(audience: unknown, expected: readonly string[]): boolean {
  const values =
    typeof audience === "string"
      ? [audience]
      : Array.isArray(audience)
        ? audience.filter((item): item is string => typeof item === "string")
        : [];
  return expected.some((value) => values.includes(value));
}

export interface VerifyTokenOptions {
  issuer: string;
  jwksUrl: string;
  /** Accepted audiences. Keycloak access tokens normally also carry azp/client_id. */
  audiences: readonly string[];
  /** Clock skew allowance in seconds. */
  leewaySeconds?: number;
}

/**
 * Verifies an RS256 JWT and returns its ACCMIS claims. Throws on any failure; callers must treat a
 * thrown error as "not signed in" and never use partially decoded data.
 */
export async function verifyAccessToken(token: string, options: VerifyTokenOptions): Promise<VerifiedTokenClaims> {
  const parts = token.split(".");
  if (parts.length !== 3) throw new Error("token is not a JWT");

  const [encodedHeader, encodedPayload, encodedSignature] = parts;
  let header: { alg?: string; kid?: string; typ?: string };
  try {
    header = JSON.parse(Buffer.from(encodedHeader, "base64url").toString("utf8")) as typeof header;
  } catch {
    throw new Error("token header is not JSON");
  }
  if (header.alg !== "RS256") throw new Error("token algorithm is not RS256");
  if (typeof header.kid !== "string" || header.kid.length === 0) throw new Error("token has no key id");

  const key = await signingKey(options.jwksUrl, header.kid);
  const signed = Buffer.from(`${encodedHeader}.${encodedPayload}`, "utf8");
  const signature = Buffer.from(encodedSignature, "base64url");
  if (!crypto.verify("RSA-SHA256", signed, key, signature)) {
    throw new Error("token signature is invalid");
  }

  let payload: Record<string, unknown>;
  try {
    payload = JSON.parse(Buffer.from(encodedPayload, "base64url").toString("utf8")) as Record<string, unknown>;
  } catch {
    throw new Error("token payload is not JSON");
  }

  const nowSeconds = Math.floor(Date.now() / 1000);
  const leeway = options.leewaySeconds ?? 30;

  const issuer = typeof payload.iss === "string" ? normalizeIssuer(payload.iss) : "";
  if (issuer !== normalizeIssuer(options.issuer)) throw new Error("token issuer is not trusted");

  if (typeof payload.exp !== "number" || payload.exp + leeway < nowSeconds) {
    throw new Error("token has expired");
  }
  if (typeof payload.nbf === "number" && payload.nbf - leeway > nowSeconds) {
    throw new Error("token is not valid yet");
  }

  const acceptedAudiences = [...options.audiences];
  if (!audienceContains(payload.aud, acceptedAudiences)) {
    throw new Error("token audience is not accepted");
  }

  const sub = typeof payload.sub === "string" ? payload.sub.trim() : "";
  if (sub === "") throw new Error("token has no subject");

  const realmAccess = payload.realm_access as { roles?: unknown } | undefined;
  const rawRoles = Array.isArray(realmAccess?.roles)
    ? realmAccess.roles.filter((role): role is string => typeof role === "string")
    : [];
  const role = singleAccmisRole(rawRoles);
  if (role === null) throw new Error("token does not carry exactly one ACCMIS role");

  const expSeconds = payload.exp as number;
  return {
    sub,
    roles: rawRoles,
    role,
    acr: typeof payload.acr === "string" && payload.acr.length > 0 ? payload.acr : null,
    p105RollNumber:
      typeof payload.p105_roll_number === "string" && payload.p105_roll_number.length > 0
        ? payload.p105_roll_number
        : null,
    displayName:
      typeof payload.name === "string" && payload.name.length > 0
        ? payload.name
        : typeof payload.preferred_username === "string" && payload.preferred_username.length > 0
          ? payload.preferred_username
          : null,
    expiresAtMs: expSeconds * 1000,
  };
}
