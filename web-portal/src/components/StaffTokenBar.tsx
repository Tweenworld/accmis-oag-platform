"use client";

import { useId, useState, useSyncExternalStore, type FormEvent } from "react";
import { KeyRound } from "lucide-react";
import { en, formatEat } from "../lib/i18n";
import {
  accmisRole,
  clearStaffToken,
  getServerStaffSession,
  getStaffSession,
  setStaffToken,
  subscribeStaffSession,
} from "../lib/access-token";
import { DEMO_MODE } from "../lib/runtime-flags";
import { StatusBadge } from "./StatusBadge";

/** Demo-only staff token entry. Renders nothing unless NEXT_PUBLIC_DEMO_MODE === "true". */
export function StaffTokenBar() {
  const session = useSyncExternalStore(subscribeStaffSession, getStaffSession, getServerStaffSession);
  const [draft, setDraft] = useState("");
  const [error, setError] = useState<string | null>(null);
  const inputId = useId();
  const errorId = useId();

  if (!DEMO_MODE) return null;

  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const result = setStaffToken(draft);
    setDraft(""); // never keep the raw token in component state longer than needed
    setError(result === "ok" ? null : en(result === "expired" ? "token.expired" : "token.malformed"));
  };

  const claims = session?.claims ?? null;
  const summary =
    claims === null
      ? en("token.none")
      : en("token.active", {
          role: accmisRole(claims) ?? "none",
          acr: claims.acr ?? "none",
          expires: claims.exp === null ? "unknown" : (formatEat(claims.exp * 1000) ?? "unknown"),
        });

  return (
    <section
      aria-labelledby={`${inputId}-title`}
      data-print-hide
      className="border-b-2 border-dashed border-strong bg-elevated"
    >
      <div className="mx-auto flex max-w-7xl flex-wrap items-center gap-x-4 gap-y-2 px-4 py-2 sm:px-6">
        {/* Fixed demo marker, deliberately not in the i18n catalogue: the isolation check in the
            refactor gate searches client chunks for this exact string, and it must only appear on
            staff routes. */}
        <StatusBadge state="pending" label="DEMO ONLY" />
        <h2 id={`${inputId}-title`} className="inline-flex items-center gap-2 text-sm font-bold">
          <KeyRound aria-hidden="true" className="h-4 w-4" />
          {en("token.title")}
        </h2>
        <p className="text-sm text-ink-2">{summary}</p>
        <form onSubmit={onSubmit} className="flex flex-wrap items-center gap-2">
          <label htmlFor={inputId} className="sr-only">
            {en("token.label")}
          </label>
          <input
            id={inputId}
            type="password"
            autoComplete="off"
            spellCheck={false}
            value={draft}
            onChange={(event) => setDraft(event.target.value)}
            aria-invalid={error !== null}
            aria-describedby={error !== null ? errorId : undefined}
            placeholder={en("token.label")}
            className="min-h-12 w-64 rounded-lg border border-strong bg-surface px-3 text-sm"
          />
          <button
            type="submit"
            disabled={draft.trim() === ""}
            className="touch-target-aaa rounded-lg bg-navy px-4 text-sm font-semibold text-white disabled:opacity-60"
          >
            {en("token.use")}
          </button>
          {session !== null && (
            <button
              type="button"
              onClick={clearStaffToken}
              className="touch-target-aaa rounded-lg border border-strong bg-surface px-4 text-sm font-semibold text-ink"
            >
              {en("token.clear")}
            </button>
          )}
        </form>
        {error !== null && (
          <p id={errorId} className="w-full text-sm font-semibold text-crimson">
            {error}
          </p>
        )}
        <p className="w-full text-sm text-ink-2">
          {en("token.explain")} {en("token.unverified")}
        </p>
      </div>
    </section>
  );
}
