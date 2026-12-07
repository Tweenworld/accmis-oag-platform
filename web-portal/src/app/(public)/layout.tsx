import type { ReactNode } from "react";
import { PublicShell } from "../../components/PublicShell";
import { AUTH_BFF_ENABLED, DEMO_MODE } from "../../lib/runtime-flags";

/*
 * Public zone: /intake, /verify, /kpis. Route groups do not change URLs.
 *
 * The staff entry point is shown only when there is something to sign in to (a BFF, or demo mode),
 * so production never offers a door that does not open.
 */

export default function PublicLayout({ children }: { children: ReactNode }) {
  return <PublicShell staffSignInVisible={DEMO_MODE || AUTH_BFF_ENABLED}>{children}</PublicShell>;
}
