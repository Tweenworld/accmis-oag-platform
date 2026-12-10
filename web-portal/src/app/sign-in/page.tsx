import Link from "next/link";
import { SignInForm } from "../../components/SignInForm";
import { en, type StringKey } from "../../lib/i18n";
import { AUTH_BFF_ENABLED } from "../../lib/runtime-flags";
import { isDemoModeEnabled } from "../../lib/server/bff-config";
import { safeReturnTo } from "../../lib/server/login-state";

/*
 * Single entry for staff and advocates.
 *
 * - No BFF and no demo mode (production without sign-in): a plain statement, no dead link.
 * - BFF enabled: one button starts the OIDC authorization-code flow at /api/auth/login.
 * - Demo mode: the shared demonstration passphrase and synthetic personas, handled by
 *   /api/auth/demo-login. The server decides this; the browser cannot switch it on.
 */

const DEMO_PERSONAS: readonly { id: string; labelKey: StringKey; bodyKey: StringKey }[] = [
  { id: "clerk", labelKey: "signin.clerk", bodyKey: "signin.clerk.body" },
  { id: "advocate", labelKey: "signin.advocate", bodyKey: "signin.advocate.body" },
  { id: "counsel", labelKey: "signin.counsel", bodyKey: "signin.counsel.body" },
  { id: "mediator", labelKey: "signin.mediator", bodyKey: "signin.mediator.body" },
  { id: "supervisor", labelKey: "signin.supervisor", bodyKey: "signin.supervisor.body" },
];

export default async function SignInPage({
  searchParams,
}: {
  searchParams: Promise<{ returnTo?: string; error?: string }>;
}) {
  const params = await searchParams;
  const demo = isDemoModeEnabled();
  const bff = AUTH_BFF_ENABLED;
  const returnTo = safeReturnTo(params.returnTo ?? null);
  const errorCode = typeof params.error === "string" ? params.error : null;
  const initialError = errorCode !== null && errorCode !== "cancelled" ? en("signin.error.generic") : null;

  return (
    <div className="flex min-h-screen flex-col">
      <header className="border-b border-hairline bg-surface" data-print-hide>
        <div className="mx-auto flex min-h-16 max-w-3xl items-center gap-3 px-4 sm:px-6">
          <Link href="/" className="flex min-h-12 items-center gap-3 rounded-lg">
            <span
              aria-hidden="true"
              className="flex h-10 w-10 items-center justify-center rounded-lg border-2 border-gold bg-navy text-sm font-extrabold text-white"
            >
              ACC
            </span>
            <span className="text-base font-bold leading-tight">{en("app.name")}</span>
          </Link>
        </div>
      </header>

      <main id="main" tabIndex={-1} className="mx-auto w-full max-w-3xl flex-1 space-y-6 px-4 py-8 outline-none sm:px-6">
        <div className="space-y-2">
          <h1 className="text-3xl font-bold tracking-tight">{en("signin.title")}</h1>
          {bff ? (
            <p className="text-base text-ink-2">{en("signin.bff")}</p>
          ) : demo ? (
            <p className="text-base text-ink-2">{en("signin.demoLead")}</p>
          ) : (
            <p className="text-base text-ink-2">{en("signin.unavailable")}</p>
          )}
        </div>

        {!bff && !demo && (
          <p className="rounded-lg border border-strong bg-surface p-4 text-base">{en("workstation.unavailable.body")}</p>
        )}

        {(bff || demo) && (
          <SignInForm
            bff={bff}
            demo={demo}
            personas={DEMO_PERSONAS}
            returnTo={returnTo}
            initialError={initialError}
          />
        )}
      </main>
    </div>
  );
}
