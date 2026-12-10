import crypto from "node:crypto";
import { NextResponse, type NextRequest } from "next/server";
import { internalApiOrigin } from "@/lib/server/bff-config";
import { verifyCsrf } from "@/lib/server/csrf";
import { clearSessionCookie } from "@/lib/server/http";
import { deleteSession, readSessionFromCookies } from "@/lib/server/session-store";

/*
 * The single API forwarder.
 *
 * The browser only ever calls same-origin `/api/v1/*`. This handler:
 *   - drops any client-supplied Authorization or X-Actor-* header,
 *   - attaches the access token held server-side for the caller's session,
 *   - forwards the request body, method and a small header allow-list to the internal API,
 *   - streams the upstream response back without buffering it,
 *   - forces `Cache-Control: no-store` on everything it returns.
 *
 * Public endpoints are listed explicitly. Everything else requires a session; a missing or expired
 * session is a 401 and the client is expected to send the user to /sign-in.
 */

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

const PUBLIC_PREFIXES = ["/api/v1/public/"] as const;
const PUBLIC_EXACT = new Set<string>([
  "/api/v1/complaints/intake",
  "/api/v1/executive/scorecard",
  "/api/v1/cogs/apply",
  "/api/v1/integrations/ussd/callback",
]);

const MUTATING_METHODS = new Set(["POST", "PUT", "PATCH", "DELETE"]);

const FORWARDED_REQUEST_HEADERS = [
  "accept",
  "accept-language",
  "content-type",
  "x-idempotency-key",
  "if-none-match",
] as const;

const FORWARDED_RESPONSE_HEADERS = [
  "content-type",
  "content-disposition",
  "www-authenticate",
  "retry-after",
  "etag",
] as const;

const REQUEST_ID_PATTERN = /^[A-Za-z0-9._:-]{8,128}$/;

function isPublicPath(pathname: string): boolean {
  if (PUBLIC_EXACT.has(pathname)) return true;
  return PUBLIC_PREFIXES.some((prefix) => pathname.startsWith(prefix));
}

function problemResponse(status: number, code: string, detail: string): NextResponse {
  return NextResponse.json(
    { type: "about:blank", title: status === 401 ? "Unauthorized" : "Error", status, code, detail },
    { status, headers: { "Content-Type": "application/problem+json", "Cache-Control": "no-store" } },
  );
}

async function forward(request: NextRequest): Promise<NextResponse> {
  const origin = internalApiOrigin();
  if (origin === null) {
    return problemResponse(503, "ERR_API_NOT_CONFIGURED", "The API backend is not configured.");
  }

  const pathname = request.nextUrl.pathname;
  const session = await readSessionFromCookies();
  const isPublic = isPublicPath(pathname);

  if (!isPublic && session === null) {
    return problemResponse(401, "ERR_AUTH_REQUIRED", "Sign in is required for this request.");
  }

  // CSRF applies to cookie-authenticated state changes only; public endpoints never act on a
  // cookie, and third-party gateways (USSD) cannot send a browser Origin.
  if (session !== null && MUTATING_METHODS.has(request.method)) {
    const csrfFailure = verifyCsrf(request);
    if (csrfFailure !== null) return csrfFailure;
  }

  const incomingId = request.headers.get("x-request-id");
  const requestId =
    incomingId !== null && REQUEST_ID_PATTERN.test(incomingId) ? incomingId : crypto.randomUUID();

  const headers = new Headers();
  for (const name of FORWARDED_REQUEST_HEADERS) {
    const value = request.headers.get(name);
    if (value !== null) headers.set(name, value);
  }
  headers.set("x-request-id", requestId);
  if (session !== null) headers.set("authorization", `Bearer ${session.accessToken}`);

  const target = new URL(`${pathname}${request.nextUrl.search}`, origin);

  const hasBody = request.method !== "GET" && request.method !== "HEAD";
  let upstream: Response;
  try {
    upstream = await fetch(target, {
      method: request.method,
      headers,
      body: hasBody ? request.body : undefined,
      // Streaming a request body requires half-duplex in Node's fetch.
      duplex: "half",
      redirect: "manual",
      cache: "no-store",
    } as RequestInit);
  } catch {
    return problemResponse(502, "ERR_UPSTREAM_UNAVAILABLE", "The Commission's API could not be reached.");
  }

  const responseHeaders = new Headers();
  for (const name of FORWARDED_RESPONSE_HEADERS) {
    const value = upstream.headers.get(name);
    if (value !== null) responseHeaders.set(name, value);
  }
  responseHeaders.set("Cache-Control", "no-store");
  responseHeaders.set("X-Request-ID", requestId);

  const response = new NextResponse(upstream.body, {
    status: upstream.status,
    statusText: upstream.statusText,
    headers: responseHeaders,
  });

  if (upstream.status === 401 && session !== null) {
    await deleteSession(session.sid);
    clearSessionCookie(response);
  }

  return response;
}

export async function GET(request: NextRequest): Promise<NextResponse> {
  return forward(request);
}

export async function POST(request: NextRequest): Promise<NextResponse> {
  return forward(request);
}

export async function PUT(request: NextRequest): Promise<NextResponse> {
  return forward(request);
}

export async function PATCH(request: NextRequest): Promise<NextResponse> {
  return forward(request);
}

export async function DELETE(request: NextRequest): Promise<NextResponse> {
  return forward(request);
}
