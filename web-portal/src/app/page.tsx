import Link from "next/link";
import { en } from "../lib/i18n";
import { AUTH_BFF_ENABLED, DEMO_MODE } from "../lib/runtime-flags";

/*
 * Civic gateway. Two public services, one secondary link, no figures (the scorecard owns the
 * numbers, and only when they come from the API with an "as of" note). Server Component: no state,
 * no client JavaScript of its own, no staff tools.
 */

export default function GatewayPage() {
  return (
    <div className="flex min-h-screen flex-col">
      <header className="border-b border-hairline bg-surface" data-print-hide>
        <div className="mx-auto flex min-h-16 max-w-5xl items-center gap-3 px-4 sm:px-6">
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

      <main id="main" tabIndex={-1} className="mx-auto w-full max-w-5xl flex-1 px-4 py-8 outline-none sm:px-6">
        <div className="space-y-8">
          <div className="max-w-3xl space-y-3">
            <h1 className="text-3xl font-bold tracking-tight sm:text-4xl">{en("gateway.org")}</h1>
            <p className="text-lg text-ink-2">{en("gateway.lead")}</p>
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <Link
              href="/intake"
              className="flex min-h-14 flex-col gap-2 rounded-xl border-2 border-navy bg-surface p-6 hover:bg-elevated"
            >
              <span className="text-xl font-bold text-navy">{en("gateway.file.title")}</span>
              <span className="text-base text-ink-2">{en("gateway.file.body")}</span>
              <span className="text-base font-semibold text-navy">{en("gateway.file.action")} →</span>
            </Link>

            <Link
              href="/verify"
              className="flex min-h-14 flex-col gap-2 rounded-xl border border-strong bg-surface p-6 hover:bg-elevated"
            >
              <span className="text-xl font-bold text-navy">{en("gateway.verify.title")}</span>
              <span className="text-base text-ink-2">{en("gateway.verify.body")}</span>
              <span className="text-base font-semibold text-navy">{en("gateway.verify.action")} →</span>
            </Link>
          </div>

          <section aria-labelledby="gateway-track" className="rounded-xl border border-hairline bg-surface p-5">
            <h2 id="gateway-track" className="text-lg font-bold">
              {en("gateway.track.title")}
            </h2>
            <p className="mt-1 text-base text-ink-2">{en("gateway.track.body")}</p>
            <Link href="/track" className="mt-3 inline-flex min-h-12 items-center font-semibold text-navy underline">
              {en("gateway.track.action")} →
            </Link>
          </section>

          <section aria-labelledby="gateway-scorecard" className="rounded-xl border border-hairline bg-elevated p-5">
            <h2 id="gateway-scorecard" className="text-lg font-bold">
              {en("gateway.scorecard.title")}
            </h2>
            <p className="mt-1 text-base text-ink-2">{en("gateway.scorecard.body")}</p>
            <Link href="/kpis" className="mt-3 inline-flex min-h-12 items-center font-semibold text-navy underline">
              {en("gateway.scorecard.action")}
            </Link>
          </section>

          <p className="max-w-3xl rounded-lg border border-strong bg-surface p-4 text-base">{en("gateway.jsc")}</p>
        </div>
      </main>

      <footer className="border-t border-hairline bg-surface" data-print-hide>
        <div className="mx-auto flex max-w-5xl flex-col gap-2 px-4 py-4 text-sm sm:px-6">
          <p className="text-base font-bold">{en("shell.help")}</p>
          <p className="text-ink-2">{en("app.org")}</p>
          {(DEMO_MODE || AUTH_BFF_ENABLED) && (
            <p>
              <Link href="/sign-in" className="inline-flex min-h-12 items-center font-semibold text-navy underline">
                {en("shell.staffSignIn")}
              </Link>
            </p>
          )}
        </div>
      </footer>
    </div>
  );
}
