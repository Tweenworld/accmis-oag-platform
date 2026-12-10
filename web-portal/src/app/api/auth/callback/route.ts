import { NextResponse, type NextRequest } from "next/server";
import {
  LOGIN_STATE_COOKIE,
  productionOidcConfig,
  isSecureCookieEnabled,
} from "@/lib/server/bff-config";
import { setSessionCookie } from "@/lib/server/http";
import { decodeLoginState, safeReturnTo } from "@/lib/server/login-state";
import { verifyAccessToken } from "@/lib/server/oidc";
import { createSession } from "@/lib/server/session-store";

/*
 * OIDC callback: validates the login-state cookie and `state`, then exchanges the authorization
 * code for tokens at the internal Keycloak address. The browser never receives a token; it gets a
 * new opaque session cookie and a redirect back into the portal.
 */

export const dynamic = "force-dynamic";

function signInError(request: NextRequest, reason: string): NextResponse {
  const url = new URL("/sign-in", request.nextUrl.origin);
  url.searchParams.set("error", reason);
  const response = NextResponse.redirect(url);
  response.cookies.set(LOGIN_STATE_COOKIE, "", { maxAge: 0, path: "/" });
  return response;
}

export async function GET(request: NextRequest): Promise<NextResponse> {
  if (request.nextUrl.searchParams.get("error") !== null) {
    return signInError(request, "cancelled");
  }

  const state = request.nextUrl.searchParams.get("state") ?? "";
  const code = request.nextUrl.searchParams.get("code") ?? "";
  const rawState = request.cookies.get(LOGIN_STATE_COOKIE)?.value ?? "";
  const loginState = rawState === "" ? null : decodeLoginState(rawState);

  if (loginState === null || state === "" || state !== loginState.state || code === "") {
    return signInError(request, "invalid_state");
  }

  const config = productionOidcConfig();
  let tokenResponse: Response;
  try {
    tokenResponse = await fetch(config.tokenEndpoint, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded", Accept: "application/json" },
      body: new URLSearchParams({
        grant_type: "authorization_code",
        code,
        redirect_uri: config.redirectUri,
        client_id: config.clientId,
        code_verifier: loginState.codeVerifier,
      }).toString(),
      cache: "no-store",
    });
  } catch {
    return signInError(request, "unavailable");
  }

  if (!tokenResponse.ok) {
    return signInError(request, "refused");
  }

  const tokens = (await tokenResponse.json().catch(() => null)) as
    | { access_token?: string; refresh_token?: string }
    | null;
  if (tokens === null || typeof tokens.access_token !== "string" || tokens.access_token === "") {
    return signInError(request, "refused");
  }

  let claims;
  try {
    claims = await verifyAccessToken(tokens.access_token, {
      issuer: config.issuer,
      jwksUrl: config.jwksEndpoint,
      audiences: [config.apiAudience],
    });
  } catch {
    return signInError(request, "refused");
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
    isDemo: false,
    issuer: config.issuer,
    jwksUrl: config.jwksEndpoint,
    apiAudience: config.apiAudience,
    tokenEndpoint: config.tokenEndpoint,
    revocationEndpoint: config.revocationEndpoint,
    clientId: config.clientId,
  });

  const response = NextResponse.redirect(new URL(safeReturnTo(loginState.returnTo), request.nextUrl.origin));
  setSessionCookie(response, session.sid);
  response.cookies.set(LOGIN_STATE_COOKIE, "", {
    httpOnly: true,
    secure: isSecureCookieEnabled(),
    sameSite: "lax",
    path: "/",
    maxAge: 0,
  });
  return response;
}
