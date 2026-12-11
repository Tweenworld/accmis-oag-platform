"use client";

import { use, useCallback, useEffect, useId, useRef, useState, type FormEvent } from "react";
import dynamic from "next/dynamic";
import {
  api,
  callApi,
  cogsVerificationSchema,
  type CoGSVerdict,
  type CoGSVerification,
} from "../../../lib/api-client";
import { formatEat, isShengFallback, translate, type StringKey } from "../../../lib/i18n";
import { useLanguageChoice } from "../../../lib/language-preference";
import { StatusBadge, type StatusState } from "../../../components/StatusBadge";

// Browser-only and only needed after a check: keep it out of the initial bundle.
const QRCodeSVG = dynamic(() => import("qrcode.react").then((module) => module.QRCodeSVG), { ssr: false });

interface Outcome {
  verdict: CoGSVerdict;
  data: CoGSVerification | null;
}

/** The server decides the verdict (public_verify.go); the page only maps it to a badge. */
const BADGE: Record<CoGSVerdict, { state: StatusState; label: StringKey }> = {
  valid: { state: "valid", label: "verify.state.validDefault" },
  expired: { state: "expired", label: "verify.state.expired" },
  sanctioned: { state: "sanctioned", label: "verify.state.sanctioned" },
  not_valid: { state: "invalid", label: "verify.state.invalid" },
  not_found: { state: "notFound", label: "verify.state.notFound" },
  unavailable: { state: "unknown", label: "verify.state.unknown" },
};

const SIGNATURE_LABEL: Record<CoGSVerification["ed25519"], StringKey> = {
  verified: "verify.sig.verified",
  failed: "verify.sig.failed",
  unknown: "verify.sig.unknown",
  not_checked: "verify.sig.not_checked",
};

/** Signature states reuse the portal's single status vocabulary (icon + label + colour). */
const SIGNATURE_BADGE: Record<CoGSVerification["ed25519"], StatusState> = {
  verified: "valid",
  failed: "invalid",
  unknown: "unknown",
  not_checked: "notChecked",
};

const SERIAL_PATTERN = /^COGS-(?:\d{4}-\d{5}|DEMO-[A-Z0-9-]+)$/i;

/** Runs one verification request. Any failure to get a verdict is "could not check", never "not valid". */
async function fetchOutcome(value: string, signal: AbortSignal): Promise<Outcome | null> {
  const query = SERIAL_PATTERN.test(value) ? { serial: value.toUpperCase() } : { token: value };
  let result;
  try {
    result = await callApi(
      () => api.GET("/api/v1/public/cogs/verify", { params: { query }, signal }),
      cogsVerificationSchema,
    );
  } catch {
    return null; // aborted by a newer check or by unmount
  }
  if (result.ok) return { verdict: result.data.verdict, data: result.data };
  return { verdict: "unavailable", data: null };
}

type SearchParams = Promise<Record<string, string | string[] | undefined>>;

export default function VerifyCertificatePage({ searchParams }: { searchParams: SearchParams }) {
  // A QR code printed on a certificate opens /verify?token=...; a typed serial uses ?serial=...
  const params = use(searchParams);
  const fromUrl =
    typeof params.token === "string" ? params.token.trim() : typeof params.serial === "string" ? params.serial.trim() : "";
  const lang = useLanguageChoice();
  const t = (key: StringKey, vars?: Record<string, string | number>) => translate(lang, key, vars);
  const ids = useId();
  const [value, setValue] = useState(fromUrl);
  const [fieldError, setFieldError] = useState(false);
  // Starts true when opened from a link, because the check begins on mount.
  const [checking, setChecking] = useState(fromUrl !== "");
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const resultRef = useRef<HTMLHeadingElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const abortRef = useRef<AbortController | null>(null);

  /** Starts a check, superseding any in-flight one. Resolves to null when aborted. */
  const startCheck = (input: string): Promise<Outcome | null> => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    return fetchOutcome(input, controller.signal);
  };

  /** Applies a settled check (always from a promise callback, never synchronously in an effect). */
  const applyOutcome = useCallback((result: Outcome | null) => {
    if (result === null) return; // superseded by a newer check
    setOutcome(result);
    setChecking(false);
    window.requestAnimationFrame(() => resultRef.current?.focus());
  }, []);

  // Opened from a certificate link: check straight away. Otherwise focus the page heading.
  useEffect(() => {
    if (fromUrl === "") {
      headingRef.current?.focus();
      return undefined;
    }
    const controller = new AbortController();
    abortRef.current = controller;
    void fetchOutcome(fromUrl, controller.signal).then(applyOutcome);
    return () => controller.abort();
  }, [applyOutcome, fromUrl]);

  const linkQuery = (input: string) =>
    SERIAL_PATTERN.test(input) ? `serial=${encodeURIComponent(input.toUpperCase())}` : `token=${encodeURIComponent(input)}`;

  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const trimmed = value.trim();
    setFieldError(trimmed === "");
    if (trimmed === "") {
      inputRef.current?.focus();
      return;
    }
    window.history.replaceState(null, "", `?${linkQuery(trimmed)}`);
    setChecking(true);
    void startCheck(trimmed).then(applyOutcome);
  };

  const retry = () => {
    setChecking(true);
    void startCheck(value.trim()).then(applyOutcome);
  };

  const data = outcome?.data ?? null;
  const badge = outcome === null ? null : BADGE[outcome.verdict];
  const checkedTime = data === null ? null : formatEat(data.checked_at);
  const checkedLabel = checkedTime === null ? t("verify.checkedAtUnavailable") : t("verify.checkedAt", { time: checkedTime });
  const showDetails = data !== null && data.verdict !== "not_found" && data.verdict !== "unavailable";
  const shareUrl = typeof window === "undefined" ? "" : `${window.location.origin}/verify?${linkQuery(value.trim())}`;

  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <header className="space-y-3 border-b border-hairline pb-4">
        <h1 ref={headingRef} tabIndex={-1} data-focus-heading className="text-3xl font-bold">
          {t("verify.title")}
        </h1>
        <p className="text-base text-ink-2">{t("verify.subtitle")}</p>
        {lang === "sheng" && isShengFallback("verify.title") && <p className="text-base text-ink-2">{t("lang.shengFallback")}</p>}
      </header>

      {/* Result first: badge, name, roll number, serial, expiry, check time and signatures. */}
      {outcome !== null && badge !== null && (
        <article aria-labelledby={`${ids}-result`} className="space-y-4 rounded-xl border-2 border-strong bg-surface p-6">
          <h2 id={`${ids}-result`} ref={resultRef} tabIndex={-1} data-focus-heading className="sr-only">
            {t(badge.label)}
          </h2>
          {data?.is_demo === true && (
            <p className="rounded-lg border-2 border-strong bg-elevated p-3 text-base font-bold">{t("verify.demoBanner")}</p>
          )}
          <StatusBadge state={badge.state} label={t(badge.label)} size="lg" />
          {showDetails && (
            <dl className="grid gap-3 sm:grid-cols-2">
              <div className="sm:col-span-2">
                <dt className="text-base text-ink-2">{t("verify.name")}</dt>
                <dd className="text-2xl font-bold">{data.advocate_name ?? t("common.notProvided")}</dd>
              </div>
              <div>
                <dt className="text-base text-ink-2">{t("verify.roll")}</dt>
                <dd className="font-mono text-lg font-semibold">{data.roll_number ?? t("common.notProvided")}</dd>
              </div>
              <div>
                <dt className="text-base text-ink-2">{t("verify.serial")}</dt>
                <dd className="font-mono text-lg font-semibold">{data.serial ?? t("common.notProvided")}</dd>
              </div>
              {data.expires_at !== undefined && (
                <div>
                  <dt className="text-base text-ink-2">{t("verify.expires")}</dt>
                  <dd className="text-lg font-semibold">{formatEat(data.expires_at, false) ?? data.expires_at}</dd>
                </div>
              )}
              <div className="sm:col-span-2">
                <dt className="text-base text-ink-2">{t("verify.serverStatus")}</dt>
                <dd className="text-lg">{data.status_text}</dd>
              </div>
            </dl>
          )}
          {outcome.verdict === "unavailable" && <p className="text-base font-semibold">{t("verify.unknownExplain")}</p>}
          {outcome.verdict === "not_found" && <p className="text-base font-semibold">{t("verify.notFoundExplain")}</p>}
          {data !== null && <p className="text-base">{checkedLabel}</p>}
          {showDetails && (
            <section aria-labelledby={`${ids}-sig`} className="space-y-1">
              <h3 id={`${ids}-sig`} className="text-base font-semibold">
                {t("verify.sig.title")}
              </h3>
              <ul className="space-y-2 text-base">
                <li className="flex flex-wrap items-center gap-2">
                  <span>{t("verify.sig.ed25519")}</span>
                  <StatusBadge
                    state={SIGNATURE_BADGE[data.ed25519]}
                    label={t(SIGNATURE_LABEL[data.ed25519])}
                  />
                </li>
                <li className="flex flex-wrap items-center gap-2">
                  <span>{t("verify.sig.mldsa65")}</span>
                  <StatusBadge
                    state={SIGNATURE_BADGE[data.mldsa65]}
                    label={t(SIGNATURE_LABEL[data.mldsa65])}
                  />
                </li>
              </ul>
            </section>
          )}
          {outcome.verdict === "unavailable" && data?.retryable !== false && (
            <button
              type="button"
              onClick={retry}
              disabled={checking}
              className="touch-target-aaa rounded-lg bg-navy px-5 text-base font-semibold text-white disabled:opacity-60"
            >
              {t("common.retry")}
            </button>
          )}
          {showDetails && shareUrl !== "" && (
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
          value={value}
          onChange={(event) => setValue(event.target.value)}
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
