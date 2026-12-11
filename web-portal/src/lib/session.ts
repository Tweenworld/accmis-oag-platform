import { redirect } from "next/navigation";
import type { AccmisRole } from "./server/roles";
import { readSessionFromCookies, type StoredSession } from "./server/session-store";

/*
 * Server-side access control for workstation routes.
 *
 * Identity and role come only from the session stored in Valkey, which was created from a verified
 * token. Nothing here trusts a header, a query string or a client-side store.
 *
 * - No session: redirect to /sign-in. `src/proxy.ts` also redirects when the cookie is absent, but
 *   that is a convenience only; this check is the one that counts (the cookie may be present and
 *   the session expired).
 * - Signed in but not permitted: return `forbidden` so the page can render an access-denied notice
 *   in place, without pretending the page does not exist.
 */

export type RoleGate =
  | { ok: true; session: StoredSession }
  | { ok: false; reason: "forbidden"; session: StoredSession };

export async function requireRole(allowed: readonly AccmisRole[]): Promise<RoleGate> {
  const session = await readSessionFromCookies();
  if (session === null) redirect("/sign-in");
  if (!allowed.includes(session.role)) {
    return { ok: false, reason: "forbidden", session };
  }
  return { ok: true, session };
}

/** Reads the session for a layout that only needs to know whether anyone is signed in. */
export async function requireSession(): Promise<StoredSession> {
  const session = await readSessionFromCookies();
  if (session === null) redirect("/sign-in");
  return session;
}
