"use client";

/*
 * Workstation shell: /triage, /reply, /cases.
 *
 * The role and display name arrive as props from the server layout, which read them from the
 * server-side session. Nothing here resolves identity, and hiding a link is not access control:
 * every workstation page gates itself on the server and core-go re-checks the bearer token and
 * role on every call.
 */

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState, type ReactNode } from "react";
import type { AccmisRole } from "../lib/server/roles";
import { useLanguageChoice } from "../lib/language-preference";
import { translate, type StringKey } from "../lib/i18n";
import { WorkstationUtilityStrip } from "./WorkstationUtilityStrip";

const ALL_CASES = { href: "/cases", key: "nav.cases" } as const;
const ALL_TRIAGE = { href: "/triage", key: "nav.triage" } as const;
const ALL_REPLY = { href: "/reply", key: "nav.reply" } as const;

const NAV_BY_ROLE: Record<AccmisRole, readonly { href: string; key: StringKey }[]> = {
  CITIZEN: [],
  CLERK: [ALL_TRIAGE],
  ADVOCATE: [ALL_REPLY],
  COUNSEL: [ALL_CASES],
  PROSECUTOR: [ALL_CASES],
  MEDIATOR: [ALL_CASES],
  SUPERVISOR: [ALL_CASES],
  COMMISSIONER: [ALL_CASES],
  AUDITOR: [ALL_CASES],
  ADMIN: [ALL_TRIAGE, ALL_REPLY, ALL_CASES],
};

const ROLE_LABEL: Record<AccmisRole, StringKey> = {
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

export function WorkstationShell({
  role,
  displayName,
  isDemo,
  children,
}: {
  role: AccmisRole;
  displayName: string | null;
  isDemo: boolean;
  children: ReactNode;
}) {
  const lang = useLanguageChoice();
  const router = useRouter();
  const [signingOut, setSigningOut] = useState(false);
  const [signOutError, setSignOutError] = useState(false);
  const t = (key: StringKey, vars?: Record<string, string | number>) => translate(lang, key, vars);

  const links = NAV_BY_ROLE[role] ?? [];

  const signOut = async () => {
    setSigningOut(true);
    setSignOutError(false);
    try {
      const response = await fetch("/api/auth/logout", {
        method: "POST",
        headers: { "X-Requested-With": "accmis-bff" },
        credentials: "same-origin",
      });
      if (!response.ok) {
        setSignOutError(true);
        setSigningOut(false);
        return;
      }
      // The server session has been destroyed; re-render from the server so no cached workstation
      // view survives sign-out.
      router.replace("/sign-in");
      router.refresh();
    } catch {
      setSignOutError(true);
      setSigningOut(false);
    }
  };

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
            <span>
              {t("shell.signedIn", { role: t(ROLE_LABEL[role]) })}
              {displayName !== null && (
                <>
                  <span aria-hidden="true"> · </span>
                  <span>{displayName}</span>
                </>
              )}
            </span>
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
            <button
              type="button"
              onClick={() => void signOut()}
              disabled={signingOut}
              className="touch-target-aaa inline-flex items-center rounded-lg border border-white/50 px-3 text-sm font-semibold text-white disabled:opacity-60"
            >
              {t("shell.signOut")}
            </button>
          </nav>
        </div>
        {signOutError && (
          <p role="alert" className="mx-auto max-w-7xl px-4 pb-2 text-sm font-semibold text-white sm:px-6">
            {t("shell.signOutFailed")}
          </p>
        )}
      </header>

      {isDemo && (
        <p role="note" data-print-hide className="border-b-2 border-dashed border-strong bg-elevated px-4 py-2 text-sm font-semibold text-ink sm:px-6">
          {t("shell.demoSession")}
        </p>
      )}

      <WorkstationUtilityStrip />

      <main id="main" tabIndex={-1} className="mx-auto w-full max-w-7xl flex-1 px-4 py-6 outline-none sm:px-6">
        {children}
      </main>
    </div>
  );
}
