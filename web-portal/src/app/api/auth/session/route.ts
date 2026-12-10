import { NextResponse } from "next/server";
import { readSessionFromCookies, toPublicSession } from "@/lib/server/session-store";

/*
 * Returns the caller's session, or `{ authenticated: false }` when there is none.
 *
 * This is a rendering aid for the shell, not an authorisation check: every workstation page and
 * layout gates itself on the server, and every API call is authorised again by the forwarder and
 * by core-go. A 200 with `authenticated: false` lets the client show "not signed in" without
 * treating an anonymous visitor as an error.
 */

export const dynamic = "force-dynamic";

export async function GET(): Promise<NextResponse> {
  const session = await readSessionFromCookies();
  const response = NextResponse.json(
    session === null ? { authenticated: false } : toPublicSession(session),
    { headers: { "Cache-Control": "no-store" } },
  );
  return response;
}
