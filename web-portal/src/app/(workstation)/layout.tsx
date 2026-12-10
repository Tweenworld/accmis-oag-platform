import type { ReactNode } from "react";
import { WorkstationShell } from "../../components/WorkstationShell";
import { requireSession } from "../../lib/session";

/*
 * Workstation zone: /triage, /reply, /cases.
 *
 * The layout requires a server-side session before any workstation page renders; a visitor with no
 * session is redirected to /sign-in. Individual pages then check the role they accept. The API
 * re-checks the bearer token and role on every call.
 */

export default async function WorkstationLayout({ children }: { children: ReactNode }) {
  const session = await requireSession();

  return (
    <WorkstationShell role={session.role} displayName={session.displayName} isDemo={session.isDemo}>
      {children}
    </WorkstationShell>
  );
}
