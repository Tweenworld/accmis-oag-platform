import Link from "next/link";
import { StaffTokenBar } from "../../components/StaffTokenBar";
import { en } from "../../lib/i18n";
import { AUTH_BFF_ENABLED, DEMO_MODE } from "../../lib/runtime-flags";

/*
 * Single entry for staff and advocates.
 *
 * - No BFF and no demo mode (production): plain statement that sign-in is not available yet. No
 *   link to a login URL that does not exist.
 * - Demo mode: a persona selector, then the demo token bar (memory-only token) so calls can be
 *   attempted. Each persona opens its own role's start page.
 * - BFF enabled: the button starts the BFF login flow at /api/auth/login, the route the BFF owns.
 */

const PERSONAS = [
  { href: "/triage", title: "signin.clerk", body: "signin.clerk.body" },
  { href: "/reply", title: "signin.advocate", body: "signin.advocate.body" },
  { href: "/cases", title: "signin.counsel", body: "signin.counsel.body" },
] as const;

export default function SignInPage() {
  const demo = DEMO_MODE;
  const bff = AUTH_BFF_ENABLED;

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

        {bff && (
          <p>
            <a
              href="/api/auth/login"
              className="inline-flex min-h-12 items-center rounded-lg bg-navy px-5 text-base font-bold text-white"
            >
              {en("signin.bff")}
            </a>
          </p>
        )}

        {!bff && demo && (
          <>
            {/* Same fixed marker as the token bar: not translated, because the isolation gate
                searches for it. */}
            <p className="text-base font-bold">DEMO ONLY</p>
            <ul className="grid gap-3 sm:grid-cols-3">
              {PERSONAS.map((persona) => (
                <li key={persona.href}>
                  <Link
                    href={persona.href}
                    className="flex h-full min-h-14 flex-col gap-1 rounded-xl border border-strong bg-surface p-4 hover:bg-elevated"
                  >
                    <span className="text-base font-bold text-navy">{en(persona.title)}</span>
                    <span className="text-sm text-ink-2">{en(persona.body)}</span>
                    <span className="mt-auto text-sm font-semibold text-navy">{en("signin.go")} →</span>
                  </Link>
                </li>
              ))}
            </ul>
            <StaffTokenBar />
          </>
        )}
      </main>
    </div>
  );
}
