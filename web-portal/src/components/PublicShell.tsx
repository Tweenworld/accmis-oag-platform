"use client";

/*
 * Public shell: the frame for /intake, /verify and /kpis.
 *
 * It is a client component because the copy it renders is translated in the browser by the same
 * store that translates the page (see src/lib/language-preference.ts). It imports no staff, demo,
 * offline or IndexedDB code — that boundary is enforced by the ESLint override in eslint.config.mjs.
 *
 * Layout at 360 px: crest, the primary action, a native <details> menu holding the two secondary
 * links, and the language control. Nothing here needs JavaScript except the language control; the
 * menu is a native disclosure.
 */

import Link from "next/link";
import type { ReactNode } from "react";
import { useLanguageChoice } from "../lib/language-preference";
import { translate, type StringKey } from "../lib/i18n";
import { DEMO_MODE } from "../lib/runtime-flags";
import { LanguageSwitcher } from "./LanguageSwitcher";

const SECONDARY_LINKS = [
  { href: "/verify", key: "shell.verify" },
  { href: "/track", key: "shell.track" },
  { href: "/kpis", key: "shell.scorecard" },
] as const;

export function PublicShell({ children, staffSignInVisible }: { children: ReactNode; staffSignInVisible: boolean }) {
  const lang = useLanguageChoice();
  const t = (key: StringKey) => translate(lang, key);

  return (
    <div className="flex min-h-screen flex-col">
      <header className="border-b border-hairline bg-surface" data-print-hide>
        <div className="mx-auto flex min-h-16 max-w-7xl items-center gap-2 px-4 py-2 sm:px-6">
          <Link href="/" className="flex min-h-12 items-center gap-2 rounded-lg">
            <span
              aria-hidden="true"
              className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg border-2 border-gold bg-navy text-sm font-extrabold text-white"
            >
              ACC
            </span>
            <span className="hidden text-base font-bold leading-tight sm:block">{t("app.name")}</span>
          </Link>

          <Link
            href="/intake"
            className="touch-target-aaa ml-1 inline-flex items-center rounded-lg bg-navy px-3 text-sm font-bold text-white"
          >
            {t("shell.file")}
          </Link>

          <div className="ms-auto flex items-center gap-2">
            <nav aria-label={t("shell.nav")} className="hidden items-center gap-1 sm:flex">
              {SECONDARY_LINKS.map((link) => (
                <Link
                  key={link.href}
                  href={link.href}
                  className="touch-target-aaa inline-flex items-center rounded-lg px-3 text-sm font-semibold text-navy hover:bg-elevated"
                >
                  {t(link.key)}
                </Link>
              ))}
            </nav>

            <details className="relative sm:hidden">
              <summary className="touch-target-aaa flex cursor-pointer list-none items-center rounded-lg border border-strong px-3 text-sm font-semibold">
                {t("shell.menu")}
              </summary>
              <ul className="absolute right-0 z-30 mt-2 w-60 space-y-1 rounded-xl border border-strong bg-surface p-2 shadow-lg">
                {SECONDARY_LINKS.map((link) => (
                  <li key={link.href}>
                    <Link
                      href={link.href}
                      className="touch-target-aaa flex items-center rounded-lg px-3 text-base font-semibold text-navy hover:bg-elevated"
                    >
                      {t(link.key)}
                    </Link>
                  </li>
                ))}
              </ul>
            </details>

            <LanguageSwitcher />
          </div>
        </div>
        {DEMO_MODE && (
          <p className="border-t border-hairline bg-elevated px-4 py-1 text-sm text-ink-2 sm:px-6">{t("shell.demo")}</p>
        )}
      </header>

      <main id="main" tabIndex={-1} className="mx-auto w-full max-w-7xl flex-1 px-4 py-6 outline-none sm:px-6">
        {children}
      </main>

      <footer className="mt-6 border-t border-hairline bg-surface" data-print-hide>
        <div className="mx-auto flex max-w-7xl flex-col gap-2 px-4 py-4 text-sm sm:px-6">
          <p className="text-base font-bold">{t("shell.help")}</p>
          <p className="text-ink-2">{t("app.org")}</p>
          {staffSignInVisible && (
            <p>
              <Link href="/sign-in" className="inline-flex min-h-12 items-center font-semibold text-navy underline">
                {t("shell.staffSignIn")}
              </Link>
            </p>
          )}
        </div>
      </footer>
    </div>
  );
}
