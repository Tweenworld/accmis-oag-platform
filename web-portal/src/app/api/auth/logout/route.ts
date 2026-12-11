import { NextResponse, type NextRequest } from "next/server";
import { LOGIN_STATE_COOKIE } from "@/lib/server/bff-config";
import { verifyCsrf } from "@/lib/server/csrf";
import { clearSessionCookie } from "@/lib/server/http";
import { deleteSession, readSessionFromCookies } from "@/lib/server/session-store";

/*
 * Sign-out. The refresh token is revoked at the identity provider first (best effort), then the
 * server-side session is deleted. Deleting the session is what actually ends access: even if
 * revocation fails, the opaque cookie no longer resolves to a stored session.
 */

export const dynamic = "force-dynamic";

export async function POST(request: NextRequest): Promise<NextResponse> {
  const csrfFailure = verifyCsrf(request);
  if (csrfFailure !== null) return csrfFailure;

  const session = await readSessionFromCookies();
  if (session !== null) {
    if (session.refreshToken !== "") {
      try {
        await fetch(session.revocationEndpoint, {
          method: "POST",
          headers: { "Content-Type": "application/x-www-form-urlencoded" },
          body: new URLSearchParams({
            client_id: session.clientId,
            token: session.refreshToken,
            token_type_hint: "refresh_token",
          }).toString(),
          cache: "no-store",
        });
      } catch {
        // The session is deleted below regardless.
      }
    }
    await deleteSession(session.sid);
  }

  const response = new NextResponse(null, { status: 204, headers: { "Cache-Control": "no-store" } });
  clearSessionCookie(response);
  response.cookies.set(LOGIN_STATE_COOKIE, "", {
    httpOnly: true,
    secure: process.env.COOKIE_SECURE !== "false",
    sameSite: "lax",
    path: "/",
    maxAge: 0,
  });
  // Defence in depth: an old cookie name may still be present from a previous deployment.
  response.cookies.set("accmis_sid", "", { httpOnly: true, path: "/", maxAge: 0 });
  return response;
}

export function GET(): NextResponse {
  // Sign-out must be a deliberate, CSRF-checked POST.
  return NextResponse.json(
    { type: "about:blank", title: "Method Not Allowed", status: 405, code: "ERR_METHOD_NOT_ALLOWED" },
    { status: 405, headers: { Allow: "POST", "Content-Type": "application/problem+json" } },
  );
}
