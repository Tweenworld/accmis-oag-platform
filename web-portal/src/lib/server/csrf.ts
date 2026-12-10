import { NextRequest, NextResponse } from "next/server";
import { allowedAppOrigins } from "./bff-config";

export function verifyCsrf(request: NextRequest, requireCustomHeader = true): NextResponse | null {
  const originHeader = request.headers.get("origin");
  if (!originHeader) {
    return NextResponse.json({ error: "Origin header required" }, { status: 403 });
  }
  let requestOrigin: string;
  try {
    requestOrigin = new URL(originHeader).origin;
  } catch {
    return NextResponse.json({ error: "Invalid Origin header" }, { status: 403 });
  }

  const allowlist = allowedAppOrigins();
  if (!allowlist.includes(requestOrigin)) {
    return NextResponse.json({ error: "Cross-origin request refused" }, { status: 403 });
  }

  if (requireCustomHeader) {
    const custom = request.headers.get("x-requested-with");
    if (!custom || custom.trim().length === 0) {
      return NextResponse.json({ error: "X-Requested-With header required" }, { status: 403 });
    }
  }

  return null;
}

export function clientIpFromRequest(request: NextRequest): string {
  /*
   * Only a header the proxy in front of us controls is trustworthy. A client can send
   * `X-Real-IP` itself, and accepting it unvalidated would let an attacker rotate the value on
   * every attempt and never reach the rate limit. `TRUSTED_IP_HEADER` names the header the
   * deployment's proxy overwrites (for example `x-real-ip` behind Kong); when it is unset every
   * caller shares the `direct` bucket, which cannot be sidestepped.
   */
  const headerName = (process.env.TRUSTED_IP_HEADER ?? "").trim().toLowerCase();
  if (headerName === "") {
    return "direct";
  }
  const raw = request.headers.get(headerName)?.trim();
  if (raw && /^[0-9a-fA-F.:]+$/.test(raw)) {
    return raw;
  }
  return "direct";
}
