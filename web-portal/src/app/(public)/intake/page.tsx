"use client";

import { useCallback, useEffect, useId, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, Phone, Printer, Search, Volume2 } from "lucide-react";
import {
  SERVER_MAX_BODY_BYTES,
  advocateSearchResponseSchema,
  api,
  callApi,
  intakeResponseSchema,
  jsonBodyBytes,
  type AdvocateSearchRow,
  type ApiFailure,
} from "../../../lib/api-client";
import { detectCrisis } from "../../../lib/crisis-safeguard";
import {
  KENYA_COUNTIES,
  formatEat,
  isShengFallback,
  translate,
  type StringKey,
} from "../../../lib/i18n";
import { useLanguageChoice } from "../../../lib/language-preference";
import { useIdleClear } from "../../../lib/idle-clear";
import { KSLSignLanguagePiP } from "../../../components/KSLSignLanguagePiP";
import { MobileDocStitcher } from "../../../components/MobileDocStitcher";
import { StatusBadge } from "../../../components/StatusBadge";
import { VoiceIntakeRecorder } from "../../../components/VoiceIntakeRecorder";

const TOTAL_STEPS = 4;
const SEARCH_DEBOUNCE_MS = 250;
const MIN_QUERY = 2;

type Step = 1 | 2 | 3 | 4;
type SearchState =
  | { status: "idle" }
  | { status: "searching" }
  | { status: "results"; rows: AdvocateSearchRow[] }
  | { status: "error" };
type Respondent = { kind: "listed"; row: AdvocateSearchRow } | { kind: "typed"; name: string };
interface FieldError {
  fieldId: string;
  message: string;
}
interface Receipt {
  helpFormId: string;
  accRefNumber: string;
  trackingCode: string | null;
  /** True until the s.53 notice is served; no deadline is shown before then. */
  pendingDeadline: boolean;
  crisis: boolean;
  receivedAt: string | null;
}

function respondentLabel(respondent: Respondent): string {
  return respondent.kind === "listed" ? `${respondent.row.full_name} (${respondent.row.p105_roll_number})` : respondent.name;
}

function failureKey(failure: ApiFailure): StringKey {
  if (failure.kind === "network") return "intake.error.network";
  if (failure.kind === "schema") return "intake.error.server";
  switch (failure.status) {
    case 401:
      return "intake.error.unauthorized";
    case 403:
      return "intake.error.forbidden";
    case 429:
      return "intake.error.limit";
    case 400:
    case 413:
    case 422:
      return "intake.error.invalid";
    default:
      return "intake.error.server";
  }
}

export default function CitizenIntakePage() {
  const lang = useLanguageChoice();
  const t = (key: StringKey, vars?: Record<string, string | number>) => translate(lang, key, vars);
  const ids = useId();

  // ---------------------------------------------------------------- state (memory only)
  const [step, setStep] = useState<Step>(1);
  const [confirmed, setConfirmed] = useState(false);
  const [query, setQuery] = useState("");
  const [search, setSearch] = useState<SearchState>({ status: "idle" });
  const [respondent, setRespondent] = useState<Respondent | null>(null);
  const [countyCode, setCountyCode] = useState("");
  const [narrative, setNarrative] = useState("");
  const [errors, setErrors] = useState<FieldError[]>([]);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<StringKey | null>(null);
  const [serverCrisis, setServerCrisis] = useState<{ helpline: string; message: string } | null>(null);
  const [receipt, setReceipt] = useState<Receipt | null>(null);
  const [sessionKey, setSessionKey] = useState(0);
  const [readBack, setReadBack] = useState<"idle" | "speaking" | "unavailable">("idle");

  const pageHeadingRef = useRef<HTMLHeadingElement>(null);
  const stepHeadingRef = useRef<HTMLHeadingElement>(null);
  const summaryRef = useRef<HTMLDivElement>(null);
  const submitErrorRef = useRef<HTMLDivElement>(null);
  const debounceRef = useRef<number | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const searchSeqRef = useRef(0);
  const idempotencyKeyRef = useRef<string | null>(null);
  const firstRenderRef = useRef(true);

  const liveCrisis = detectCrisis(narrative);
  const hasEntries = confirmed || query !== "" || respondent !== null || countyCode !== "" || narrative !== "" || receipt !== null;

  // ---------------------------------------------------------------- reset (new complaint / idle clear)
  const resetAll = useCallback(() => {
    if (debounceRef.current !== null) window.clearTimeout(debounceRef.current);
    abortRef.current?.abort();
    if (typeof window !== "undefined" && "speechSynthesis" in window) window.speechSynthesis.cancel();
    setStep(1);
    setConfirmed(false);
    setQuery("");
    setSearch({ status: "idle" });
    setRespondent(null);
    setCountyCode("");
    setNarrative("");
    setErrors([]);
    setSubmitError(null);
    setServerCrisis(null);
    setReceipt(null);
    setReadBack("idle");
    idempotencyKeyRef.current = null;
    setSessionKey((value) => value + 1); // remounts the recorder and stitcher, revoking their URLs
  }, []);

  const idle = useIdleClear(resetAll, hasEntries);

  // ---------------------------------------------------------------- focus management
  useEffect(() => {
    pageHeadingRef.current?.focus();
  }, []);

  useEffect(() => {
    if (firstRenderRef.current) {
      firstRenderRef.current = false;
      return;
    }
    stepHeadingRef.current?.focus();
  }, [step, receipt]);

  useEffect(
    () => () => {
      if (debounceRef.current !== null) window.clearTimeout(debounceRef.current);
      abortRef.current?.abort();
      if ("speechSynthesis" in window) window.speechSynthesis.cancel();
    },
    [],
  );

  // ---------------------------------------------------------------- advocate search
  const runSearch = (value: string) => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    searchSeqRef.current += 1;
    const seq = searchSeqRef.current;
    setSearch({ status: "searching" });
    void callApi(
      () => api.GET("/api/v1/public/advocates/search", { params: { query: { q: value } }, signal: controller.signal }),
      advocateSearchResponseSchema,
    )
      .then((result) => {
        if (seq !== searchSeqRef.current) return; // stale response
        // No fallback results on failure: show an error instead.
        setSearch(result.ok ? { status: "results", rows: result.data } : { status: "error" });
      })
      .catch(() => {
        // Aborted: a newer search has superseded this one.
      });
  };

  const onQueryChange = (value: string) => {
    setQuery(value);
    setRespondent(null);
    if (debounceRef.current !== null) window.clearTimeout(debounceRef.current);
    if (value.trim().length < MIN_QUERY) {
      abortRef.current?.abort();
      searchSeqRef.current += 1;
      setSearch({ status: "idle" });
      return;
    }
    debounceRef.current = window.setTimeout(() => runSearch(value.trim()), SEARCH_DEBOUNCE_MS);
  };

  // ---------------------------------------------------------------- validation + navigation
  const validate = (target: Step): FieldError[] => {
    if (target === 1 && !confirmed) return [{ fieldId: `${ids}-confirm`, message: t("intake.step1.confirmError") }];
    if (target === 2 && respondent === null) return [{ fieldId: `${ids}-query`, message: t("intake.step2.chooseError") }];
    if (target === 3) {
      const found: FieldError[] = [];
      if (countyCode === "") found.push({ fieldId: `${ids}-county`, message: t("intake.step3.countyError") });
      if (narrative.trim() === "") found.push({ fieldId: `${ids}-narrative`, message: t("intake.step3.narrativeError") });
      return found;
    }
    return [];
  };

  const goNext = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const found = validate(step);
    setErrors(found);
    if (found.length > 0) {
      window.requestAnimationFrame(() => summaryRef.current?.focus());
      return;
    }
    if (step < TOTAL_STEPS) setStep((step + 1) as Step);
  };

  const goTo = (target: Step) => {
    setErrors([]);
    setSubmitError(null);
    setStep(target);
  };

  const focusField = (fieldId: string) => document.getElementById(fieldId)?.focus();

  // ---------------------------------------------------------------- read-back (on-device voices only)
  const speak = () => {
    if (!("speechSynthesis" in window)) {
      setReadBack("unavailable");
      return;
    }
    const wanted = lang === "en" ? "en" : "sw";
    // Only voices that run on this device: network voices would send the statement off-device.
    const voice = window.speechSynthesis
      .getVoices()
      .find((item) => item.localService && item.lang.toLowerCase().startsWith(wanted));
    if (voice === undefined) {
      setReadBack("unavailable");
      return;
    }
    window.speechSynthesis.cancel();
    const utterance = new SpeechSynthesisUtterance(narrative);
    utterance.voice = voice;
    utterance.lang = voice.lang;
    utterance.onend = () => setReadBack("idle");
    utterance.onerror = () => setReadBack("idle");
    setReadBack("speaking");
    window.speechSynthesis.speak(utterance);
  };

  const stopSpeaking = () => {
    window.speechSynthesis.cancel();
    setReadBack("idle");
  };

  // ---------------------------------------------------------------- submission
  const statementToSend = (): string =>
    respondent === null ? narrative.trim() : `${t("intake.step4.respondentLine", { name: respondentLabel(respondent) })}\n\n${narrative.trim()}`;

  const submit = async () => {
    setSubmitError(null);
    setServerCrisis(null);
    const fail = (key: StringKey) => {
      setSubmitError(key);
      window.requestAnimationFrame(() => submitErrorRef.current?.focus());
    };

    // No sign-in is required (Art. 48 access to justice); the server stores no identity here.
    const body = {
      intake_channel: "ECITIZEN",
      county_code: Number.parseInt(countyCode, 10),
      narrative_text: statementToSend(),
      narrative_language: lang,
      ...(respondent?.kind === "listed" ? { respondent_advocate_id: respondent.row.advocate_id } : {}),
    };
    if (jsonBodyBytes(body) > SERVER_MAX_BODY_BYTES) return fail("intake.error.invalid");

    // One key per complaint, reused on retry so a double submit cannot create two forms.
    idempotencyKeyRef.current ??= crypto.randomUUID();
    setSubmitting(true);
    try {
      const result = await callApi(
        () => api.POST("/api/v1/complaints/intake", { body, params: { header: { "X-Idempotency-Key": idempotencyKeyRef.current ?? "" } } }),
        intakeResponseSchema,
      );
      if (!result.ok) return fail(failureKey(result.failure));
      const data = result.data;
      // A crisis submission is stored like any other; the helpline guidance is shown alongside it.
      if (data.crisis !== undefined) {
        setServerCrisis({ helpline: data.crisis.helpline, message: data.crisis.message ?? data.emergency_message ?? "" });
      }
      const serverDate = result.response.headers.get("date");
      setReceipt({
        helpFormId: data.help_form_id,
        accRefNumber: data.acc_ref_number,
        trackingCode: data.tracking_code ?? null,
        pendingDeadline: data.registration_state === "PENDING_DEADLINE_WORKFLOW" || (data.section53_due_at ?? "") === "",
        crisis: data.crisis !== undefined,
        receivedAt: serverDate === null ? null : formatEat(serverDate),
      });
      idempotencyKeyRef.current = null;
    } finally {
      setSubmitting(false);
    }
  };

  // ---------------------------------------------------------------- rendering helpers
  const fieldError = (fieldId: string) => errors.find((error) => error.fieldId === fieldId)?.message ?? null;
  const inputClass = "min-h-12 w-full rounded-lg border border-strong bg-surface px-3 py-2 text-base";
  const primaryButton = "touch-target-aaa rounded-lg bg-navy px-5 text-base font-semibold text-white disabled:opacity-60";
  const secondaryButton = "touch-target-aaa rounded-lg border border-strong bg-surface px-5 text-base font-semibold text-ink";
  const shengNote = lang === "sheng" && isShengFallback("intake.title");
  const searchAnnouncement =
    search.status === "searching"
      ? t("intake.step2.searching")
      : search.status === "error"
        ? t("intake.step2.searchFailed")
        : search.status === "results"
          ? search.rows.length === 0
            ? t("intake.step2.noResults")
            : search.rows.length === 1
              ? t("intake.step2.oneResult")
              : t("intake.step2.results", { count: search.rows.length })
          : "";

  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <header className="space-y-3 border-b border-hairline pb-4" data-print-hide>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h1 ref={pageHeadingRef} tabIndex={-1} data-focus-heading className="text-3xl font-bold">
              {t("intake.title")}
            </h1>
            <p className="text-base text-ink-2">{t("intake.subtitle")}</p>
          </div>
          <KSLSignLanguagePiP currentStep={receipt !== null ? 4 : step} />
        </div>
        {shengNote && <p className="text-base text-ink-2">{t("lang.shengFallback")}</p>}
      </header>

      {/* Crisis help: always visible on every step, never blocks anything, never takes focus. */}
      <div className="space-y-2" data-print-hide>
        <p className="flex items-start gap-2 rounded-lg border border-strong bg-surface p-3 text-base">
          <Phone aria-hidden="true" className="mt-0.5 h-5 w-5 shrink-0" />
          <span>{t("crisis.always")}</span>
        </p>
        <div role="alert" className="empty:hidden">
          {(liveCrisis !== null || serverCrisis !== null) && (
            <div className="space-y-2 rounded-lg border-2 border-crimson bg-crimson-tint p-4 text-base">
              <p className="flex items-start gap-2 font-bold text-crimson">
                <AlertTriangle aria-hidden="true" className="mt-0.5 h-5 w-5 shrink-0" />
                <span>{t(liveCrisis === "VIOLENCE" ? "crisis.detectedViolence" : "crisis.detectedSelfHarm")}</span>
              </p>
              {serverCrisis !== null && (
                <p>
                  <strong>{t("intake.serverEmergency")}:</strong> {serverCrisis.message}
                  {serverCrisis.helpline !== "" && ` (${serverCrisis.helpline})`}
                </p>
              )}
            </div>
          )}
        </div>
      </div>

      {(idle.secondsLeft !== null || idle.cleared) && (
        <div className="space-y-2 rounded-lg border-2 border-navy bg-surface p-4" data-print-hide>
          {idle.secondsLeft !== null ? (
            <>
              <p role="alert" className="sr-only">
                {t("idle.warning", { seconds: 60 })}
              </p>
              <p aria-hidden="true" className="text-base font-semibold">
                {t("idle.warning", { seconds: idle.secondsLeft })}
              </p>
            </>
          ) : (
            <p role="status" className="text-base font-semibold">
              {t("idle.cleared")}
            </p>
          )}
          <button type="button" onClick={idle.stayActive} className={secondaryButton}>
            {t("idle.stay")}
          </button>
        </div>
      )}

      {receipt === null ? (
        <>
          <p className="text-base font-semibold" data-print-hide>
            {t("common.step", { n: step, total: TOTAL_STEPS })}
          </p>
          <p className="text-base text-ink-2">{t("common.reloadWarning")}</p>

          {errors.length > 0 && (
            <div ref={summaryRef} tabIndex={-1} className="space-y-2 rounded-lg border-2 border-crimson bg-crimson-tint p-4">
              <h2 className="flex items-center gap-2 text-lg font-bold text-crimson">
                <AlertTriangle aria-hidden="true" className="h-5 w-5" />
                {t("common.errorSummary")}
              </h2>
              <ul className="list-disc space-y-1 pl-6">
                {errors.map((error) => (
                  <li key={error.fieldId}>
                    <a
                      href={`#${error.fieldId}`}
                      onClick={(event) => {
                        event.preventDefault();
                        focusField(error.fieldId);
                      }}
                      className="text-base font-semibold text-crimson underline"
                    >
                      {error.message}
                    </a>
                  </li>
                ))}
              </ul>
            </div>
          )}

          <form onSubmit={goNext} noValidate className="space-y-5 rounded-xl border border-hairline bg-surface p-6">
            {step === 1 && (
              <>
                <h2 ref={stepHeadingRef} tabIndex={-1} data-focus-heading className="text-2xl font-bold">
                  {t("intake.step1.title")}
                </h2>
                <ul className="list-disc space-y-2 pl-6 text-base">
                  <li>{t("intake.step1.free")}</li>
                  <li>{t("intake.step1.mandate")}</li>
                  <li>{t("intake.step1.privacy")}</li>
                  <li>{t("intake.step1.signIn")}</li>
                </ul>
                <div>
                  <label htmlFor={`${ids}-confirm`} className="flex min-h-12 items-start gap-3 text-base font-semibold">
                    <input
                      id={`${ids}-confirm`}
                      type="checkbox"
                      checked={confirmed}
                      onChange={(event) => setConfirmed(event.target.checked)}
                      aria-invalid={fieldError(`${ids}-confirm`) !== null}
                      aria-describedby={fieldError(`${ids}-confirm`) !== null ? `${ids}-confirm-error` : undefined}
                      className="mt-1 h-6 w-6 shrink-0 accent-navy"
                    />
                    <span>{t("intake.step1.confirm")}</span>
                  </label>
                  {fieldError(`${ids}-confirm`) !== null && (
                    <p id={`${ids}-confirm-error`} className="mt-1 text-base font-semibold text-crimson">
                      {fieldError(`${ids}-confirm`)}
                    </p>
                  )}
                </div>
              </>
            )}

            {step === 2 && (
              <>
                <h2 ref={stepHeadingRef} tabIndex={-1} data-focus-heading className="text-2xl font-bold">
                  {t("intake.step2.title")}
                </h2>
                <div className="rounded-lg bg-elevated p-3 text-base">
                  <strong>{t("intake.step2.p105Term")}:</strong> {t("intake.step2.p105Explain")}
                </div>
                <div className="space-y-1">
                  <label htmlFor={`${ids}-query`} className="block text-base font-semibold">
                    {t("intake.step2.searchLabel")}
                  </label>
                  <p id={`${ids}-query-hint`} className="text-base text-ink-2">
                    {t("intake.step2.searchHint")}
                  </p>
                  <div className="relative">
                    <Search aria-hidden="true" className="pointer-events-none absolute left-3 top-3.5 h-5 w-5 text-ink-2" />
                    <input
                      id={`${ids}-query`}
                      type="search"
                      autoComplete="off"
                      value={query}
                      onChange={(event) => onQueryChange(event.target.value)}
                      aria-describedby={`${ids}-query-hint ${ids}-results-status`}
                      aria-invalid={fieldError(`${ids}-query`) !== null}
                      className={`${inputClass} pl-10`}
                    />
                  </div>
                </div>
                {/* Polite: announces the count without moving focus away from the search box. */}
                <p id={`${ids}-results-status`} role="status" aria-live="polite" className="text-base text-ink-2">
                  {searchAnnouncement}
                </p>
                {search.status === "error" && (
                  <button type="button" onClick={() => runSearch(query.trim())} className={secondaryButton}>
                    {t("common.retry")}
                  </button>
                )}
                {search.status === "results" && search.rows.length > 0 && (
                  <ul className="space-y-2">
                    {search.rows.map((row) => {
                      const selected = respondent?.kind === "listed" && respondent.row.advocate_id === row.advocate_id;
                      return (
                        <li key={row.advocate_id}>
                          <button
                            type="button"
                            aria-pressed={selected}
                            onClick={() => setRespondent({ kind: "listed", row })}
                            className={`w-full rounded-lg border p-3 text-left text-base ${
                              selected ? "border-navy bg-elevated outline-2 outline-navy" : "border-strong bg-surface"
                            }`}
                          >
                            <span className="block font-bold">
                              {selected ? `\u2713 ${row.full_name}` : t("intake.step2.choose", { name: row.full_name })}
                            </span>
                            <span className="block font-mono text-ink-2">{row.p105_roll_number}</span>
                            <span className="block text-ink-2">
                              {[row.law_firm_name, row.office_building, row.office_town].filter(Boolean).join(" · ")}
                            </span>
                            <span className="block text-ink-2">
                              {t("intake.step2.practising", { status: row.lsk_practising_status })}
                            </span>
                          </button>
                        </li>
                      );
                    })}
                  </ul>
                )}
                {query.trim().length >= MIN_QUERY && (
                  <button
                    type="button"
                    onClick={() => setRespondent({ kind: "typed", name: query.trim() })}
                    aria-pressed={respondent?.kind === "typed"}
                    className={secondaryButton}
                  >
                    {t("intake.step2.useTyped", { name: query.trim() })}
                  </button>
                )}
                {respondent !== null && (
                  <p className="rounded-lg border border-strong bg-elevated p-3 text-base">
                    <strong>{t("intake.step2.selected")}:</strong> {respondentLabel(respondent)}
                  </p>
                )}
              </>
            )}

            {step === 3 && (
              <>
                <h2 ref={stepHeadingRef} tabIndex={-1} data-focus-heading className="text-2xl font-bold">
                  {t("intake.step3.title")}
                </h2>
                <section aria-labelledby={`${ids}-examples`} className="rounded-lg bg-elevated p-4">
                  <h3 id={`${ids}-examples`} className="text-base font-bold">
                    {t("intake.step3.examplesTitle")}
                  </h3>
                  <ul className="mt-2 list-disc space-y-1 pl-6 text-base">
                    <li>{t("intake.step3.example.money")}</li>
                    <li>{t("intake.step3.example.account")}</li>
                    <li>{t("intake.step3.example.service")}</li>
                    <li>{t("intake.step3.example.documents")}</li>
                  </ul>
                  <p className="mt-2 text-base text-ink-2">{t("intake.step3.examplesNote")}</p>
                </section>
                <div className="space-y-1">
                  <label htmlFor={`${ids}-county`} className="block text-base font-semibold">
                    {t("intake.step3.county")} ({t("common.required")})
                  </label>
                  <select
                    id={`${ids}-county`}
                    value={countyCode}
                    onChange={(event) => setCountyCode(event.target.value)}
                    aria-invalid={fieldError(`${ids}-county`) !== null}
                    className={inputClass}
                  >
                    <option value="">{t("intake.step3.countyPlaceholder")}</option>
                    {KENYA_COUNTIES.map((county) => (
                      <option key={county.code} value={String(county.code)}>
                        {county.name}
                      </option>
                    ))}
                  </select>
                  {fieldError(`${ids}-county`) !== null && (
                    <p className="text-base font-semibold text-crimson">{fieldError(`${ids}-county`)}</p>
                  )}
                </div>
                <VoiceIntakeRecorder key={`voice-${sessionKey}`} />
                <div className="space-y-1">
                  <label htmlFor={`${ids}-narrative`} className="block text-base font-semibold">
                    {t("intake.step3.narrative")} ({t("common.required")})
                  </label>
                  <p id={`${ids}-narrative-hint`} className="text-base text-ink-2">
                    {t("intake.step3.narrativeHint")}
                  </p>
                  <textarea
                    id={`${ids}-narrative`}
                    rows={7}
                    value={narrative}
                    onChange={(event) => setNarrative(event.target.value)}
                    aria-describedby={`${ids}-narrative-hint`}
                    aria-invalid={fieldError(`${ids}-narrative`) !== null}
                    className={`${inputClass} py-3`}
                  />
                  {fieldError(`${ids}-narrative`) !== null && (
                    <p className="text-base font-semibold text-crimson">{fieldError(`${ids}-narrative`)}</p>
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-3">
                  {readBack === "speaking" ? (
                    <button type="button" onClick={stopSpeaking} className={secondaryButton}>
                      {t("intake.step3.readBackStop")}
                    </button>
                  ) : (
                    <button
                      type="button"
                      onClick={speak}
                      disabled={narrative.trim() === ""}
                      className={`${secondaryButton} inline-flex items-center gap-2 disabled:opacity-60`}
                    >
                      <Volume2 aria-hidden="true" className="h-5 w-5" />
                      {t("intake.step3.readBack")}
                    </button>
                  )}
                  {readBack === "unavailable" && <p className="text-base text-ink-2">{t("intake.step3.readBackUnavailable")}</p>}
                </div>
              </>
            )}

            {step === 4 && (
              <>
                <h2 ref={stepHeadingRef} tabIndex={-1} data-focus-heading className="text-2xl font-bold">
                  {t("intake.step4.title")}
                </h2>
                <p className="text-base">{t("intake.step4.intro")}</p>
                <dl className="divide-y divide-hairline rounded-lg border border-hairline">
                  {(
                    [
                      { label: "intake.step4.advocate", value: respondent === null ? "" : respondentLabel(respondent), edit: 2 },
                      {
                        label: "intake.step4.county",
                        value: KENYA_COUNTIES.find((county) => String(county.code) === countyCode)?.name ?? "",
                        edit: 3,
                      },
                      { label: "intake.step4.language", value: t(`lang.${lang}`), edit: null },
                      { label: "intake.step4.statement", value: statementToSend(), edit: 3 },
                    ] as const satisfies readonly { label: StringKey; value: string; edit: Step | null }[]
                  ).map((row) => (
                    <div key={row.label} className="grid gap-2 p-4 sm:grid-cols-[12rem_1fr_auto]">
                      <dt className="text-base font-semibold">{t(row.label)}</dt>
                      <dd className="whitespace-pre-wrap break-words text-base">{row.value}</dd>
                      {row.edit !== null && (
                        <dd>
                          <button
                            type="button"
                            onClick={() => goTo(row.edit)}
                            className="touch-target-aaa rounded-lg px-3 text-base font-semibold text-navy underline"
                          >
                            {t("common.edit")}
                            <span className="sr-only"> {t(row.label)}</span>
                          </button>
                        </dd>
                      )}
                    </div>
                  ))}
                </dl>
                <p className="text-base text-ink-2">{t("intake.step4.advocateNote")}</p>
                <div ref={submitErrorRef} tabIndex={-1} className="outline-none">
                  {submitError !== null && (
                    <p className="flex items-start gap-2 rounded-lg border-2 border-crimson bg-crimson-tint p-4 text-base font-semibold text-crimson">
                      <AlertTriangle aria-hidden="true" className="mt-0.5 h-5 w-5 shrink-0" />
                      <span>{t(submitError)}</span>
                    </p>
                  )}
                </div>
              </>
            )}

            <div className="flex flex-wrap gap-3 pt-2">
              {step > 1 && (
                <button type="button" onClick={() => goTo((step - 1) as Step)} className={secondaryButton}>
                  {t("common.back")}
                </button>
              )}
              {step < TOTAL_STEPS ? (
                <button type="submit" className={primaryButton}>
                  {t("common.next")}
                </button>
              ) : (
                <button type="button" onClick={() => void submit()} disabled={submitting} className={primaryButton}>
                  {submitting ? t("intake.step4.submitting") : submitError !== null ? t("common.retry") : t("intake.step4.submit")}
                </button>
              )}
            </div>
          </form>
        </>
      ) : (
        <div className="space-y-6">
          <section data-print-region className="space-y-4 rounded-xl border border-hairline bg-surface p-6">
            <h2 ref={stepHeadingRef} tabIndex={-1} data-focus-heading className="text-2xl font-bold">
              {t("intake.done.title")}
            </h2>
            <StatusBadge state="valid" label={t("intake.done.title")} />
            <dl className="space-y-3">
              <div>
                <dt className="text-base font-semibold">{t("intake.done.reference")}</dt>
                <dd className="break-all font-mono text-2xl font-bold">{receipt.accRefNumber}</dd>
              </div>
              {receipt.trackingCode !== null && receipt.trackingCode !== "" && (
                <div className="rounded-lg border border-strong bg-elevated p-4">
                  <dt className="text-base font-semibold">{t("intake.done.trackingCode")}</dt>
                  <dd className="mt-1 break-all font-mono text-2xl font-bold">{receipt.trackingCode}</dd>
                  <p className="mt-2 text-sm text-ink-2">{t("intake.done.trackingKeepSafe")}</p>
                </div>
              )}
              {receipt.receivedAt !== null && (
                <div>
                  <dt className="text-base font-semibold">{t("intake.done.receivedAt")}</dt>
                  <dd className="text-base">{receipt.receivedAt} EAT</dd>
                </div>
              )}
            </dl>
            {receipt.crisis && <p className="text-base font-semibold">{t("intake.done.crisisStored")}</p>}
            {receipt.pendingDeadline && <p className="text-base">{t("intake.done.pending")}</p>}
            <p className="text-base">{t("intake.done.next")}</p>
            <p className="text-base">{t("intake.done.track")}</p>
          </section>
          <div className="flex flex-wrap gap-3" data-print-hide>
            <button type="button" onClick={() => window.print()} className={`${secondaryButton} inline-flex items-center gap-2`}>
              <Printer aria-hidden="true" className="h-5 w-5" />
              {t("common.print")}
            </button>
            <button type="button" onClick={resetAll} className={secondaryButton}>
              {t("intake.done.newComplaint")}
            </button>
          </div>
          <div data-print-hide>
            <h2 className="mb-3 text-xl font-bold">{t("intake.done.evidence")}</h2>
            <MobileDocStitcher key={`evidence-${sessionKey}`} complaintRef={receipt.helpFormId} intakeChannel="ECITIZEN" />
          </div>
        </div>
      )}
    </div>
  );
}
