"use client";

import { useId, useState } from "react";
import { en, type StringKey } from "../lib/i18n";

/*
 * Sign-in form.
 *
 * - `bff` mode: one button that starts the OIDC authorization-code flow.
 * - `demo` mode: the shared demonstration passphrase plus a persona button. The passphrase is sent
 *   once to /api/auth/demo-login, which compares it in constant time and sets an opaque session
 *   cookie. No token ever reaches this component.
 *
 * Both modes are decided on the server and passed in as props, so the browser cannot turn a
 * production page into a demo page.
 */

interface Persona {
  id: string;
  labelKey: StringKey;
  bodyKey: StringKey;
}

export function SignInForm({
  bff,
  demo,
  personas,
  returnTo,
  initialError,
}: {
  bff: boolean;
  demo: boolean;
  personas: readonly Persona[];
  returnTo: string;
  initialError: string | null;
}) {
  const ids = useId();
  const [passphrase, setPassphrase] = useState("");
  const [working, setWorking] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(initialError);

  const describeStatus = (status: number): string => {
    switch (status) {
      case 401:
        return en("signin.error.passphrase");
      case 429:
        return en("signin.error.rate");
      case 404:
      case 503:
        return en("signin.error.unavailable");
      default:
        return en("signin.error.generic");
    }
  };

  const signInAs = async (personaId: string) => {
    if (working !== null) return;
    setWorking(personaId);
    setError(null);
    try {
      const response = await fetch("/api/auth/demo-login", {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-Requested-With": "accmis-bff" },
        credentials: "same-origin",
        body: JSON.stringify({ persona: personaId, passphrase }),
      });
      if (!response.ok) {
        setError(describeStatus(response.status));
        setWorking(null);
        return;
      }
      const body = (await response.json().catch(() => null)) as { landing?: unknown } | null;
      const landing = body !== null && typeof body.landing === "string" ? body.landing : "";
      const destination = landing.startsWith("/") && !landing.startsWith("//") ? landing : returnTo;
      window.location.assign(destination);
    } catch {
      setError(en("signin.error.generic"));
      setWorking(null);
    }
  };

  return (
    <div className="space-y-6">
      {bff && (
        <p>
          <a
            href={`/api/auth/login?returnTo=${encodeURIComponent(returnTo)}`}
            className="inline-flex min-h-12 items-center rounded-lg bg-navy px-5 text-base font-bold text-white"
          >
            {en("signin.bff")}
          </a>
        </p>
      )}

      {demo && (
        <>
          {/* Fixed marker kept for the demo-isolation gate. */}
          <p className="text-base font-bold">DEMO ONLY</p>
          <p className="rounded-lg border border-strong bg-surface p-4 text-base">{en("signin.demoNote")}</p>

          <div className="space-y-2">
            <label htmlFor={`${ids}-passphrase`} className="block text-sm font-semibold">
              {en("signin.passphrase")}
            </label>
            <input
              id={`${ids}-passphrase`}
              type="password"
              autoComplete="off"
              spellCheck={false}
              value={passphrase}
              onChange={(event) => setPassphrase(event.target.value)}
              aria-invalid={error !== null}
              aria-describedby={error !== null ? `${ids}-error` : undefined}
              className="min-h-12 w-full max-w-md rounded-lg border border-strong bg-surface px-3 text-base"
            />
          </div>

          <ul className="grid gap-3 sm:grid-cols-2">
            {personas.map((persona) => (
              <li key={persona.id}>
                <button
                  type="button"
                  onClick={() => void signInAs(persona.id)}
                  disabled={working !== null || passphrase.length === 0}
                  className="flex h-full min-h-14 w-full flex-col gap-1 rounded-xl border border-strong bg-surface p-4 text-start hover:bg-elevated disabled:opacity-60"
                >
                  <span className="text-base font-bold text-navy">{en(persona.labelKey)}</span>
                  <span className="text-sm text-ink-2">{en(persona.bodyKey)}</span>
                  <span className="mt-auto text-sm font-semibold text-navy">
                    {working === persona.id ? en("signin.working") : en("signin.go")}
                  </span>
                </button>
              </li>
            ))}
          </ul>

          <p id={`${ids}-error`} role="alert" aria-live="polite" className="text-base font-semibold text-crimson">
            {error ?? ""}
          </p>
        </>
      )}
    </div>
  );
}
