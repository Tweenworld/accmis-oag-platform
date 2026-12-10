import crypto from "node:crypto";
import { NextResponse, type NextRequest } from "next/server";
import {
  DEMO_PERSONAS,
  demoLoginPassphrase,
  demoOidcConfig,
  demoPersonaPassword,
  isDemoPersona,
  isDemoModeEnabled,
} from "@/lib/server/bff-config";
import { clientIpFromRequest, verifyCsrf } from "@/lib/server/csrf";
import { problem, setSessionCookie } from "@/lib/server/http";
import { verifyAccessToken } from "@/lib/server/oidc";
import { createSession, toPublicSession } from "@/lib/server/session-store";
import { valkeyDel, valkeyIncrWindow } from "@/lib/server/valkey";

/*
 * Demonstration sign-in.
 *
 * This endpoint exists only in the demo deployment, only for synthetic personas, and only behind a
 * shared passphrase held in `DEMO_LOGIN_PASSPHRASE` (>= 12 characters). If demo mode is off or the
 * passphrase is not configured the endpoint answers 404, exactly like a route that does not exist,
 * so a production deployment never advertises it.
 *
 * The persona's Keycloak password lives only in `DEMO_PERSONA_PASSWORD` on the server; the browser
 * never receives a token or a credential. The access token is verified like any other token before
 * a session is created.
 */

export const dynamic = "force-dynamic";

const MAX_ATTEMPTS = 10;
const WINDOW_SECONDS = 300;
const FAILURE_DELAY_MS = 400;

function notFound(): NextResponse {
  return problem(404, "ERR_NOT_FOUND", "Not found.");
}

function samePassphrase(supplied: string, expected: string): boolean {
  const a = Buffer.from(supplied, "utf8");
  const b = Buffer.from(expected, "utf8");
  // timingSafeEqual requires equal lengths; compare a fixed dummy pair first so length is not
  // revealed by a fast path.
  const length = Math.max(a.length, b.length, 1);
  const paddedA = Buffer.alloc(length);
  const paddedB = Buffer.alloc(length);
  a.copy(paddedA);
  b.copy(paddedB);
  return crypto.timingSafeEqual(paddedA, paddedB) && a.length === b.length;
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

interface DemoLoginBody {
  persona: string;
  passphrase: string;
}

export async function POST(request: NextRequest): Promise<NextResponse> {
  const passphrase = demoLoginPassphrase();
  const personaPassword = demoPersonaPassword();
  if (!isDemoModeEnabled() || passphrase === null || personaPassword === null) {
    return notFound();
  }

  const csrfFailure = verifyCsrf(request);
  if (csrfFailure !== null) return csrfFailure;

  const body = (await request.json().catch(() => null)) as Partial<DemoLoginBody> | null;
  if (
    body === null ||
    !isDemoPersona(body.persona) ||
    typeof body.passphrase !== "string"
  ) {
    return problem(400, "ERR_INVALID_REQUEST", "A demo persona and passphrase are required.");
  }

  const persona = DEMO_PERSONAS[body.persona];
  const rateKey = `accmis:bff:demo_login:${clientIpFromRequest(request)}:${persona.username}`;
  try {
    const attempts = await valkeyIncrWindow(rateKey, WINDOW_SECONDS);
    if (attempts > MAX_ATTEMPTS) {
      return problem(429, "ERR_RATE_LIMITED", "Too many demo sign-in attempts. Try again later.");
    }
  } catch {
    // Fail closed: without a rate limiter we do not accept passphrase attempts.
    return problem(503, "ERR_UNAVAILABLE", "Sign-in is temporarily unavailable.");
  }

  if (!samePassphrase(body.passphrase, passphrase)) {
    await delay(FAILURE_DELAY_MS);
    return problem(401, "ERR_INVALID_CREDENTIALS", "The demo passphrase was not accepted.");
  }

  // A correct passphrase is not a brute-force attempt: give the budget back so a shared demo
  // audience is not locked out after ten successful sign-ins. Failures still accumulate.
  await valkeyDel(rateKey).catch(() => undefined);

  const config = demoOidcConfig();
  let tokenResponse: Response;
  try {
    tokenResponse = await fetch(config.tokenEndpoint, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded", Accept: "application/json" },
      body: new URLSearchParams({
        grant_type: "password",
        client_id: config.clientId,
        username: persona.username,
        password: personaPassword,
        scope: config.scope,
      }).toString(),
      cache: "no-store",
    });
  } catch {
    return problem(503, "ERR_UNAVAILABLE", "Demo identity service is unavailable.");
  }

  if (!tokenResponse.ok) {
    // A disabled or unprovisioned persona is a deployment problem, not a caller error.
    return problem(503, "ERR_UNAVAILABLE", "Demo persona is not available.");
  }

  const tokens = (await tokenResponse.json().catch(() => null)) as
    | { access_token?: string; refresh_token?: string }
    | null;
  if (tokens === null || typeof tokens.access_token !== "string" || tokens.access_token === "") {
    return problem(503, "ERR_UNAVAILABLE", "Demo identity service returned no usable token.");
  }

  let claims;
  try {
    claims = await verifyAccessToken(tokens.access_token, {
      issuer: config.issuer,
      jwksUrl: config.jwksEndpoint,
      audiences: [config.apiAudience],
    });
  } catch {
    return problem(503, "ERR_UNAVAILABLE", "Demo identity service returned an unusable token.");
  }

  if (claims.role !== persona.role) {
    // The persona mapping and the realm role disagree; refuse rather than guess.
    return problem(403, "ERR_ROLE_MISMATCH", "Demo persona does not carry the expected role.");
  }

  const session = await createSession({
    sub: claims.sub,
    role: claims.role,
    roles: claims.roles,
    acr: claims.acr,
    p105RollNumber: claims.p105RollNumber,
    displayName: claims.displayName,
    accessToken: tokens.access_token,
    refreshToken: typeof tokens.refresh_token === "string" ? tokens.refresh_token : "",
    expiresAtMs: claims.expiresAtMs,
    isDemo: true,
    issuer: config.issuer,
    jwksUrl: config.jwksEndpoint,
    apiAudience: config.apiAudience,
    tokenEndpoint: config.tokenEndpoint,
    revocationEndpoint: config.revocationEndpoint,
    clientId: config.clientId,
  });

  const response = NextResponse.json({
    ...toPublicSession(session),
    landing: persona.landing,
  });
  setSessionCookie(response, session.sid);
  return response;
}
