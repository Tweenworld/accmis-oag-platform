import { NextResponse, type NextRequest } from "next/server";

/*
 * Next.js 16 network boundary (replaces middleware.ts).
 *
 * - Every matched response is uncacheable and carries the security headers below.
 * - X-Request-ID is propagated when well-formed, otherwise created, on both request and response.
 * - Client-supplied X-Actor-* identity headers are dropped (core-go also strips them).
 * - Same-origin /api/v1/* calls from the browser are rewritten to the backend named by the
 *   server-only INTERNAL_API_URL (compose: http://kong:8000), so the backend address and CORS never
 *   reach the browser. Without a configured backend the API answers 503 problem+json.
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

function backendOrigin(): string | null {
  const raw = (process.env.INTERNAL_API_URL ?? process.env.INTERNAL_API_BASE_URL ?? "").trim();
  if (raw === "") return null;
  try {
    return new URL(raw).origin;
  } catch {
    return null;
  }
}

export function proxy(request: NextRequest) {
  const incomingId = request.headers.get("x-request-id");
  const requestId = incomingId !== null && REQUEST_ID_PATTERN.test(incomingId) ? incomingId : crypto.randomUUID();

  const forwarded = new Headers(request.headers);
  for (const name of Array.from(forwarded.keys())) {
    if (name.toLowerCase().startsWith("x-actor-")) forwarded.delete(name);
  }
  forwarded.set("x-request-id", requestId);

  let response: NextResponse;
  if (request.nextUrl.pathname.startsWith("/api/v1/")) {
    const origin = backendOrigin();
    if (origin === null) {
      response = NextResponse.json(
        { title: "Service Unavailable", status: 503, detail: "API backend is not configured (INTERNAL_API_URL)." },
        { status: 503, headers: { "Content-Type": "application/problem+json" } },
      );
    } else {
      const target = new URL(`${request.nextUrl.pathname}${request.nextUrl.search}`, origin);
      response = NextResponse.rewrite(target, { request: { headers: forwarded } });
    }
  } else {
    response = NextResponse.next({ request: { headers: forwarded } });
  }

  for (const [name, value] of Object.entries(SECURITY_HEADERS)) response.headers.set(name, value);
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
