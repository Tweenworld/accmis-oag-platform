import { NextResponse, type NextRequest } from "next/server";

/*
 * Next.js 16 network boundary (replaces middleware.ts).
 *
 * - Every matched response is uncacheable and carries the security headers below.
 * - X-Request-ID is propagated when well-formed, otherwise created, on both request and response.
 * - Client-supplied X-Actor-* identity headers are dropped (core-go also strips them).
 * - A request to a workstation path with no session cookie is redirected to /sign-in. This is a
 *   convenience only: it never reads Valkey and never decides whether a session is valid. The
 *   workstation layout and each page perform the real server-side check.
 * - Demo deployments add `X-Robots-Tag: noindex`.
 *
 * `/api/v1/*` is not rewritten here: the BFF forwarder at src/app/api/v1/[...path]/route.ts owns
 * authentication and streaming, so the backend address still never reaches the browser.
 */

const SECURITY_HEADERS: Record<string, string> = {
  "Cache-Control": "no-store, no-cache, must-revalidate, private",
  Pragma: "no-cache",
  Expires: "0",
  "X-Content-Type-Options": "nosniff",
  "X-Frame-Options": "DENY",
  "Referrer-Policy": "strict-origin-when-cross-origin",
  "Permissions-Policy": "camera=(self), microphone=(self), geolocation=(), payment=()",
  // Script policy is left to Next.js; these directives cannot break hydration.
  "Content-Security-Policy": "frame-ancestors 'none'; object-src 'none'; base-uri 'self'; form-action 'self'",
};

const REQUEST_ID_PATTERN = /^[A-Za-z0-9._:-]{8,128}$/;
const WORKSTATION_PREFIXES = ["/triage", "/reply", "/cases"] as const;

function isWorkstationPath(pathname: string): boolean {
  return WORKSTATION_PREFIXES.some((prefix) => pathname === prefix || pathname.startsWith(`${prefix}/`));
}

export function proxy(request: NextRequest) {
  const incomingId = request.headers.get("x-request-id");
  const requestId = incomingId !== null && REQUEST_ID_PATTERN.test(incomingId) ? incomingId : crypto.randomUUID();

  const forwarded = new Headers(request.headers);
  for (const name of Array.from(forwarded.keys())) {
    if (name.toLowerCase().startsWith("x-actor-")) forwarded.delete(name);
  }
  forwarded.set("x-request-id", requestId);

  const hasSessionCookie =
    request.cookies.has("__Host-accmis_sid") || request.cookies.has("accmis_sid");

  let response: NextResponse;
  if (isWorkstationPath(request.nextUrl.pathname) && !hasSessionCookie) {
    const signIn = new URL("/sign-in", request.url);
    signIn.searchParams.set("returnTo", `${request.nextUrl.pathname}${request.nextUrl.search}`);
    response = NextResponse.redirect(signIn);
  } else {
    response = NextResponse.next({ request: { headers: forwarded } });
  }

  for (const [name, value] of Object.entries(SECURITY_HEADERS)) response.headers.set(name, value);
  if (process.env.DEMO_MODE === "true") {
    response.headers.set("X-Robots-Tag", "noindex, nofollow, noarchive");
  }
  response.headers.set("X-Request-ID", requestId);
  return response;
}

// Catch-all: every page, API path and unknown path (the 404 page) gets the headers above. A list of
// routes was tried before and silently missed new pages (/, /sign-in, then /track served
// `s-maxage=31536000`). Only immutable static assets are excluded; they may be cached long-term.
// scripts/check-headers.mjs discovers pages from src/app and fails if any route lacks a header.
export const config = {
  matcher: [
    "/((?!_next/static/|_next/image|favicon\\.ico$|robots\\.txt$|sitemap\\.xml$|.*\\.(?:svg|png|jpe?g|gif|webp|avif|ico|woff2?|ttf|otf|webmanifest|map)$).*)",
  ],
};
