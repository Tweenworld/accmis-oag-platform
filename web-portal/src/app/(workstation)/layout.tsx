import type { ReactNode } from "react";
import { WorkstationShell } from "../../components/WorkstationShell";
import { en } from "../../lib/i18n";
import { AUTH_BFF_ENABLED, DEMO_MODE } from "../../lib/runtime-flags";

/*
 * Workstation zone: /triage, /reply, /cases.
 *
 * There is no server-side session yet (no BFF, and the demo token lives in memory), so a real role
 * check cannot run here. When no sign-in method exists the zone renders a plain notice instead of
 * the working pages: that keeps unwired staff controls out of production builds and is honest about
 * what is open. The API still verifies the bearer token and role on every call.
 */

export default function WorkstationLayout({ children }: { children: ReactNode }) {
  const available = DEMO_MODE || AUTH_BFF_ENABLED;

  return (
    <WorkstationShell>
      {available ? (
        children
      ) : (
        <div className="mx-auto max-w-2xl space-y-3 py-8">
          <h1 className="text-3xl font-bold tracking-tight">{en("workstation.unavailable.title")}</h1>
          <p className="text-base text-ink-2">{en("workstation.unavailable.body")}</p>
          <p className="text-base text-ink-2">{en("shell.help")}</p>
        </div>
      )}
    </WorkstationShell>
  );
}
