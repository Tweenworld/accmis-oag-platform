"use client";

import { use, useCallback, useEffect, useId, useRef, useState, type FormEvent } from "react";
import dynamic from "next/dynamic";
import { api, callApi, cogsVerificationSchema, type CoGSVerification } from "../../../lib/api-client";
import { formatEat, isShengFallback, translate, type StringKey } from "../../../lib/i18n";
import { useLanguageChoice } from "../../../lib/language-preference";
import { StatusBadge, type StatusState } from "../../../components/StatusBadge";

// Browser-only and only needed after a check: keep it out of the initial bundle.
const QRCodeSVG = dynamic(() => import("qrcode.react").then((module) => module.QRCodeSVG), { ssr: false });

type Verdict = "valid" | "expired" | "sanctioned" | "invalid" | "notFound" | "unknown";

interface Outcome {
  verdict: Verdict;
  data: CoGSVerification | null;
  /** Server time from the HTTP Date header, or null (then the time of check is shown as unavailable). */
  serverNow: Date | null;
  checkedAt: Date;
  inconsistent: boolean;
}

const BADGE: Record<Verdict, { state: StatusState; label: StringKey }> = {
  valid: { state: "valid", label: "verify.state.validDefault" },
  expired: { state: "expired", label: "verify.state.expired" },
  sanctioned: { state: "sanctioned", label: "verify.state.sanctioned" },
  invalid: { state: "invalid", label: "verify.state.invalid" },
  notFound: { state: "notFound", label: "verify.state.notFound" },
  unknown: { state: "unknown", label: "verify.state.unknown" },
};

const SANCTIONED_LSK_STATUSES = new Set(["SUSPENDED", "STRUCK_OFF"]);

/** Decides the verdict from the server's fields only; time comparisons use the server clock. */
function classify(data: CoGSVerification, now: Date): { verdict: Verdict; inconsistent: boolean } {
  const expires = new Date(data.expires_at_utc);
  const pastExpiry = !Number.isNaN(expires.getTime()) && expires.getTime() <= now.getTime();
  if (data.valid) {
    // A "valid" answer for an expired certificate is contradictory: never show it as valid.
    return pastExpiry ? { verdict: "unknown", inconsistent: true } : { verdict: "valid", inconsistent: false };
  }
  if ((data.active_sanction_dtc ?? "") !== "" || SANCTIONED_LSK_STATUSES.has(data.lsk_practising_status)) {
    return { verdict: "sanctioned", inconsistent: false };
  }
  if (pastExpiry) return { verdict: "expired", inconsistent: false };
  return { verdict: "invalid", inconsistent: false };
}

/** Runs one verification request and classifies it. No React state is touched here. */
async function fetchOutcome(value: string, signal: AbortSignal): Promise<Outcome | null> {
  let result;
  try {
    result = await callApi(
      () => api.GET("/api/v1/public/verify-cogs/{token}", { params: { path: { token: value } }, signal }),
      cogsVerificationSchema,
    );
  } catch {
    return null; // aborted by a newer check or by unmount
  }
  const checkedAt = new Date();
  if (result.ok) {
    const dateHeader = result.response.headers.get("date");
    const parsed = dateHeader === null ? null : new Date(dateHeader);
    const serverNow = parsed !== null && !Number.isNaN(parsed.getTime()) ? parsed : null;
    const { verdict, inconsistent } = classify(result.data, serverNow ?? checkedAt);
    return { verdict, data: result.data, serverNow, checkedAt, inconsistent };
  }
  // "Not found" only when the API itself answered 404 with problem+json. A plain 404 means the
  // route is not served (core-go does not implement it yet): that is "could not check".
  const failure = result.failure;
  const notFound = failure.kind === "http" && failure.status === 404 && failure.isProblemJson;
  return { verdict: notFound ? "notFound" : "unknown", data: null, serverNow: null, checkedAt, inconsistent: false };
}

type SearchParams = Promise<Record<string, string | string[] | undefined>>;

export default function VerifyCertificatePage({ searchParams }: { searchParams: SearchParams }) {
  // A QR code printed on a certificate opens /verify?token=...
  const params = use(searchParams);
  const initialToken = typeof params.token === "string" ? params.token.trim() : "";
  const lang = useLanguageChoice();
  const t = (key: StringKey, vars?: Record<string, string | number>) => translate(lang, key, vars);
  const ids = useId();
  const [token, setToken] = useState(initialToken);
  const [fieldError, setFieldError] = useState(false);
  // Starts true when opened from a QR link, because the check begins on mount.
  const [checking, setChecking] = useState(initialToken !== "");
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const resultRef = useRef<HTMLHeadingElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const abortRef = useRef<AbortController | null>(null);

  /** Starts a check, superseding any in-flight one. Resolves to null when aborted. */
  const startCheck = (value: string): Promise<Outcome | null> => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    return fetchOutcome(value, controller.signal);
  };

  /** Applies a settled check (always from a promise callback, never synchronously in an effect). */
  const applyOutcome = useCallback((result: Outcome | null) => {
    if (result === null) return; // superseded by a newer check
    setOutcome(result);
    setChecking(false);
    window.requestAnimationFrame(() => resultRef.current?.focus());
  }, []);

  // Opened from a certificate's QR link: check straight away. Otherwise focus the page heading.
  useEffect(() => {
    if (initialToken === "") {
      headingRef.current?.focus();
      return undefined;
    }
    const controller = new AbortController();
    abortRef.current = controller;
    void fetchOutcome(initialToken, controller.signal).then(applyOutcome);
    return () => controller.abort();
  }, [applyOutcome, initialToken]);

  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const value = token.trim();
    setFieldError(value === "");
    if (value === "") {
      inputRef.current?.focus();
      return;
    }
    window.history.replaceState(null, "", `?token=${encodeURIComponent(value)}`);
    setChecking(true);
    void startCheck(value).then(applyOutcome);
  };

  const retry = () => {
    setChecking(true);
    void startCheck(token.trim()).then(applyOutcome);
  };

  const data = outcome?.data ?? null;
  const badge = outcome === null ? null : BADGE[outcome.verdict];
  const checkedLabel =
    outcome === null
      ? ""
      : outcome.serverNow !== null
        ? t("verify.checkedAt", { time: formatEat(outcome.serverNow) ?? "" })
        : t("verify.checkedAtUnavailable");
  const shareUrl = typeof window === "undefined" ? "" : `${window.location.origin}/verify?token=${encodeURIComponent(token.trim())}`;

  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <header className="space-y-3 border-b border-hairline pb-4">
        <h1 ref={headingRef} tabIndex={-1} data-focus-heading className="text-3xl font-bold">
          {t("verify.title")}
        </h1>
        <p className="text-base text-ink-2">{t("verify.subtitle")}</p>
        {lang === "sheng" && isShengFallback("verify.title") && <p className="text-base text-ink-2">{t("lang.shengFallback")}</p>}
      </header>

      {/* Result first: badge, name, roll number, serial, expiry, check time and signature note. */}
      {outcome !== null && badge !== null && (
        <article aria-labelledby={`${ids}-result`} className="space-y-4 rounded-xl border-2 border-strong bg-surface p-6">
          <h2 id={`${ids}-result`} ref={resultRef} tabIndex={-1} data-focus-heading className="sr-only">
            {t(badge.label)}
          </h2>
          <StatusBadge state={badge.state} label={t(badge.label)} size="lg" />
          {data !== null && (
            <dl className="grid gap-3 sm:grid-cols-2">
              <div className="sm:col-span-2">
                <dt className="text-base text-ink-2">{t("verify.name")}</dt>
                <dd className="text-2xl font-bold">{data.advocate_full_name ?? t("common.notProvided")}</dd>
              </div>
              <div>
                <dt className="text-base text-ink-2">{t("verify.roll")}</dt>
                <dd className="font-mono text-lg font-semibold">{data.p105_roll_number}</dd>
              </div>
              <div>
                <dt className="text-base text-ink-2">{t("verify.serial")}</dt>
                <dd className="font-mono text-lg font-semibold">{data.certificate_serial}</dd>
              </div>
              <div>
                <dt className="text-base text-ink-2">{t("verify.expires")}</dt>
                <dd className="text-lg font-semibold">{formatEat(data.expires_at_utc, false) ?? data.expires_at_utc}</dd>
              </div>
              <div>
                <dt className="text-base text-ink-2">{t("verify.issued")}</dt>
                <dd className="text-lg">{formatEat(data.issued_at_utc, false) ?? data.issued_at_utc}</dd>
              </div>
              <div>
                <dt className="text-base text-ink-2">{t("verify.lskStatus")}</dt>
                <dd className="text-lg">{data.lsk_practising_status}</dd>
              </div>
              {(data.active_sanction_dtc ?? "") !== "" && (
                <div>
                  <dt className="text-base text-ink-2">{t("verify.sanction")}</dt>
                  <dd className="font-mono text-lg">{data.active_sanction_dtc}</dd>
                </div>
              )}
            </dl>
          )}
          {outcome.inconsistent && <p className="text-base font-semibold">{t("verify.inconsistent")}</p>}
          {outcome.verdict === "unknown" && !outcome.inconsistent && <p className="text-base font-semibold">{t("verify.unknownExplain")}</p>}
          {outcome.verdict === "notFound" && <p className="text-base font-semibold">{t("verify.notFoundExplain")}</p>}
          <p className="text-base">{checkedLabel}</p>
          {data !== null && <p className="text-base text-ink-2">{t("verify.signatureNote")}</p>}
          {outcome.verdict === "unknown" && (
            <button
              type="button"
              onClick={retry}
              disabled={checking}
              className="touch-target-aaa rounded-lg bg-navy px-5 text-base font-semibold text-white disabled:opacity-60"
            >
              {t("common.retry")}
            </button>
          )}
          {data !== null && shareUrl !== "" && (
            <details className="rounded-lg border border-hairline p-3">
              <summary className="min-h-12 cursor-pointer content-center text-base font-semibold">{t("verify.shareTitle")}</summary>
              <div className="mt-3 inline-block rounded-lg bg-white p-3">
                <QRCodeSVG value={shareUrl} size={144} title={t("verify.shareTitle")} />
              </div>
            </details>
          )}
        </article>
      )}

      <form onSubmit={onSubmit} noValidate className="space-y-3 rounded-xl border border-hairline bg-surface p-6">
        <label htmlFor={`${ids}-token`} className="block text-base font-semibold">
          {t("verify.tokenLabel")}
        </label>
        <input
          id={`${ids}-token`}
          ref={inputRef}
          value={token}
          onChange={(event) => setToken(event.target.value)}
          autoComplete="off"
          spellCheck={false}
          aria-invalid={fieldError}
          aria-describedby={fieldError ? `${ids}-token-error` : undefined}
          className="min-h-12 w-full rounded-lg border border-strong bg-surface px-3 font-mono text-base"
        />
        {fieldError && (
          <p id={`${ids}-token-error`} className="text-base font-semibold text-crimson">
            {t("verify.tokenError")}
          </p>
        )}
        <button
          type="submit"
          disabled={checking}
          className="touch-target-aaa rounded-lg bg-navy px-5 text-base font-semibold text-white disabled:opacity-60"
        >
          {checking ? t("verify.checking") : t("verify.check")}
        </button>
        <p role="status" aria-live="polite" className="sr-only">
          {checking ? t("verify.checking") : outcome !== null && badge !== null ? t(badge.label) : ""}
        </p>
      </form>
    </div>
  );
}
