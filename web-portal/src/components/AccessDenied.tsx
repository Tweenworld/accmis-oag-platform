import { en } from "../lib/i18n";
import type { AccmisRole } from "../lib/server/roles";

/**
 * Rendered in place when a signed-in user opens a workstation their role cannot use.
 *
 * It is deliberately honest: the page exists, the session is valid, and the role is the reason.
 * Hiding the page or returning 404 would make a permissions mistake impossible to diagnose.
 */
export function AccessDenied({ role }: { role: AccmisRole }) {
  return (
    <div className="mx-auto max-w-2xl space-y-3 py-8">
      <h1 className="text-3xl font-bold tracking-tight">{en("workstation.denied.title")}</h1>
      <p className="text-base text-ink-2">{en("workstation.denied.body", { role })}</p>
    </div>
  );
}
