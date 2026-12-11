import { NextResponse, type NextRequest } from "next/server";
import {
  LOGIN_STATE_COOKIE,
  LOGIN_STATE_TTL_SECONDS,
  productionOidcConfig,
  isSecureCookieEnabled,
} from "@/lib/server/bff-config";
import { encodeLoginState, newLoginState, pkceChallenge, safeReturnTo } from "@/lib/server/login-state";

/*
 * Starts the production OIDC authorization-code + PKCE flow.
 *
 * The browser is redirected to Keycloak's public authorization endpoint. The state, PKCE verifier
 * and nonce are kept server-side in a five-minute, HttpOnly, SameSite=Lax cookie; the callback
 * checks all three before exchanging the code. No wildcard redirect URIs are accepted.
 */

export const dynamic = "force-dynamic";

export function GET(request: NextRequest): NextResponse {
  const config = productionOidcConfig();
  const returnTo = safeReturnTo(request.nextUrl.searchParams.get("returnTo"));
  const loginState = newLoginState(returnTo);

  const authorization = new URL(config.authorizationEndpoint);
  authorization.searchParams.set("client_id", config.clientId);
  authorization.searchParams.set("response_type", "code");
  authorization.searchParams.set("scope", config.scope);
  authorization.searchParams.set("redirect_uri", config.redirectUri);
  authorization.searchParams.set("state", loginState.state);
  authorization.searchParams.set("nonce", loginState.nonce);
  authorization.searchParams.set("code_challenge", pkceChallenge(loginState.codeVerifier));
  authorization.searchParams.set("code_challenge_method", "S256");

  const response = NextResponse.redirect(authorization);
  response.cookies.set(LOGIN_STATE_COOKIE, encodeLoginState(loginState), {
    httpOnly: true,
    secure: isSecureCookieEnabled(),
    sameSite: "lax",
    path: "/",
    maxAge: LOGIN_STATE_TTL_SECONDS,
  });
  return response;
}
