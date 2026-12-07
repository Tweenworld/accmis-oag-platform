"use client";

/*
 * Workstation shell: /triage, /reply, /cases.
 *
 * It is a client component because the signed-in identity is an in-memory token (there is no
 * server session or BFF yet), so role, name and sign-out can only be resolved in the browser.
 * It renders `children` passed from the server layout, so page bodies stay Server Components where
 * they already were.
 *
 * Hiding a link is not access control: the API verifies the bearer token and role on every call,
 * and the workstation layout renders the sign-in notice when no sign-in method is available.
 */

import Link from "next/link";
import { useSyncExternalStore, type ReactNode } from "react";
import {
  accmisRole,
  clearStaffToken,
  getServerStaffSession,
  getStaffSession,
  subscribeStaffSession,
  type TokenClaims,
} from "../lib/access-token";
import { useLanguageChoice } from "../lib/language-preference";
import { translate, type StringKey } from "../lib/i18n";
import { WorkstationUtilityStrip } from "./WorkstationUtilityStrip";

const NAV_BY_ROLE: Record<string, readonly { href: string; key: StringKey }[]> = {
  CLERK: [{ href: "/triage", key: "nav.triage" }],
  ADVOCATE: [{ href: "/reply", key: "nav.reply" }],
  COUNSEL: [{ href: "/cases", key: "nav.cases" }],
  PROSECUTOR: [{ href: "/cases", key: "nav.cases" }],
  MEDIATOR: [{ href: "/cases", key: "nav.cases" }],
  SUPERVISOR: [{ href: "/cases", key: "nav.cases" }],
  COMMISSIONER: [{ href: "/cases", key: "nav.cases" }],
  AUDITOR: [{ href: "/cases", key: "nav.cases" }],
  ADMIN: [{ href: "/cases", key: "nav.cases" }],
};

const ROLE_LABEL: Record<string, StringKey> = {
  CITIZEN: "shell.role.citizen",
  CLERK: "shell.role.clerk",
  COUNSEL: "shell.role.counsel",
  PROSECUTOR: "shell.role.prosecutor",
  MEDIATOR: "shell.role.mediator",
  SUPERVISOR: "shell.role.supervisor",
  COMMISSIONER: "shell.role.commissioner",
  AUDITOR: "shell.role.auditor",
  ADMIN: "shell.role.admin",
  ADVOCATE: "shell.role.advocate",
};

function roleOf(claims: TokenClaims | null): string | null {
  return claims === null ? null : accmisRole(claims);
}

export function WorkstationShell({ children }: { children: ReactNode }) {
  const lang = useLanguageChoice();
  const session = useSyncExternalStore(subscribeStaffSession, getStaffSession, getServerStaffSession);
  const t = (key: StringKey, vars?: Record<string, string | number>) => translate(lang, key, vars);

  const role = roleOf(session?.claims ?? null);
  const links = role === null ? [] : (NAV_BY_ROLE[role] ?? []);
  const roleKey = role === null ? null : (ROLE_LABEL[role] ?? null);

  return (
    <div className="flex min-h-screen flex-col bg-canvas">
      <header className="border-b border-hairline bg-navy text-white" data-print-hide>
        <div className="mx-auto flex min-h-14 max-w-7xl flex-wrap items-center gap-x-4 gap-y-1 px-4 py-1 sm:px-6">
          <Link href="/" className="flex min-h-12 items-center gap-2 rounded-lg">
            <span
              aria-hidden="true"
              className="flex h-8 w-8 items-center justify-center rounded-md border-2 border-gold text-xs font-extrabold text-white"
            >
              ACC
            </span>
            <span className="text-sm font-bold">{t("app.name")}</span>
          </Link>

          <p className="text-sm">
            <span className="font-semibold">{t("shell.workstation")}</span>
            <span aria-hidden="true"> · </span>
            <span>{role === null ? t("shell.noSession") : t("shell.signedIn", { role: roleKey === null ? role : t(roleKey) })}</span>
          </p>

          <nav aria-label={t("shell.workstation")} className="ms-auto flex items-center gap-1">
            {links.map((link) => (
              <Link
                key={link.href}
                href={link.href}
                className="touch-target-aaa inline-flex items-center rounded-lg px-3 text-sm font-semibold text-white hover:bg-white/10 focus-visible:outline-white"
              >
                {t(link.key)}
              </Link>
            ))}
            {session === null ? (
              <Link
                href="/sign-in"
                className="touch-target-aaa inline-flex items-center rounded-lg border border-white/50 px-3 text-sm font-semibold text-white"
              >
                {t("shell.signIn")}
              </Link>
            ) : (
              <button
                type="button"
                onClick={() => clearStaffToken()}
                className="touch-target-aaa inline-flex items-center rounded-lg border border-white/50 px-3 text-sm font-semibold text-white"
              >
                {t("shell.signOut")}
              </button>
            )}
          </nav>
        </div>
      </header>

      <WorkstationUtilityStrip />

      <main id="main" tabIndex={-1} className="mx-auto w-full max-w-7xl flex-1 px-4 py-6 outline-none sm:px-6">
        {children}
      </main>
    </div>
  );
}
