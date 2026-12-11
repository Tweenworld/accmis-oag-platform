import { NextResponse } from "next/server";
import {
  SESSION_ABSOLUTE_TTL_SECONDS,
  sessionCookieName,
  isSecureCookieEnabled,
} from "./bff-config";

/** Standard RFC 9457 problem body; never includes upstream internals. */
export function problem(status: number, code: string, detail: string): NextResponse {
  return NextResponse.json(
    { type: "about:blank", title: httpTitle(status), status, code, detail },
    { status, headers: { "Content-Type": "application/problem+json" } },
  );
}

function httpTitle(status: number): string {
  switch (status) {
    case 400:
      return "Bad Request";
    case 401:
      return "Unauthorized";
    case 403:
      return "Forbidden";
    case 404:
      return "Not Found";
    case 405:
      return "Method Not Allowed";
    case 409:
      return "Conflict";
    case 429:
      return "Too Many Requests";
    case 503:
      return "Service Unavailable";
    default:
      return "Error";
  }
}

/**
 * Session cookie: opaque id only. `__Host-` requires Secure, Path=/ and no Domain, which the
 * defaults below satisfy when COOKIE_SECURE is not "false".
 */
export function setSessionCookie(response: NextResponse, sid: string): void {
  response.cookies.set(sessionCookieName(), sid, {
    httpOnly: true,
    secure: isSecureCookieEnabled(),
    sameSite: "strict",
    path: "/",
    maxAge: SESSION_ABSOLUTE_TTL_SECONDS,
  });
}

export function clearSessionCookie(response: NextResponse): void {
  response.cookies.set(sessionCookieName(), "", {
    httpOnly: true,
    secure: isSecureCookieEnabled(),
    sameSite: "strict",
    path: "/",
    maxAge: 0,
  });
}
