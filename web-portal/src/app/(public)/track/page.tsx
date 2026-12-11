"use client";

import { useId, useRef, useState, type FormEvent } from "react";
import { AlertTriangle } from "lucide-react";
import {
  api,
  callApi,
  publicTrackerResponseSchema,
  type PublicTrackerResponse,
} from "../../../lib/api-client";
import { formatEat, translate, type StringKey } from "../../../lib/i18n";
import { useLanguageChoice } from "../../../lib/language-preference";
import { StatusBadge } from "../../../components/StatusBadge";

const NEXT_STEP_KEYS: Record<string, StringKey> = {
  "track.next.received": "track.next.received",
  "track.next.preliminaryInquiry": "track.next.preliminaryInquiry",
  "track.next.ihadrMediation": "track.next.ihadrMediation",
  "track.next.tribunalProsecution": "track.next.tribunalProsecution",
  "track.next.closed": "track.next.closed",
};

const STAGE_KEYS: Record<PublicTrackerResponse["stage"], StringKey> = {
  RECEIVED: "track.stage.RECEIVED",
  PRELIMINARY_INQUIRY: "track.stage.PRELIMINARY_INQUIRY",
  IHADR_MEDIATION: "track.stage.IHADR_MEDIATION",
  TRIBUNAL_PROSECUTION: "track.stage.TRIBUNAL_PROSECUTION",
  CLOSED: "track.stage.CLOSED",
};

export default function PublicTrackPage() {
  const lang = useLanguageChoice();
  const t = (key: StringKey, vars?: Record<string, string | number>) => translate(lang, key, vars);
  const ids = useId();

  const [refInput, setRefInput] = useState("");
  const [codeInput, setCodeInput] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [errorKey, setErrorKey] = useState<StringKey | null>(null);
  const [result, setResult] = useState<PublicTrackerResponse | null>(null);

  const errorRef = useRef<HTMLDivElement>(null);

  const onSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setErrorKey(null);
    setResult(null);

    const ref = refInput.trim();
    const code = codeInput.trim();
    if (ref === "") {
      setErrorKey("track.errors.missingRef");
      window.requestAnimationFrame(() => errorRef.current?.focus());
      return;
    }
    if (code === "") {
      setErrorKey("track.errors.missingCode");
      window.requestAnimationFrame(() => errorRef.current?.focus());
      return;
    }

    setSubmitting(true);
    try {
      const response = await callApi(
        () => api.POST("/api/v1/public/complaints/track", { body: { ref, code } }),
        publicTrackerResponseSchema,
      );
      if (!response.ok) {
        if (response.failure.kind === "http") {
          if (response.failure.status === 404) setErrorKey("track.errors.notFound");
          else if (response.failure.status === 429) setErrorKey("track.errors.rateLimit");
          else setErrorKey("track.errors.unavailable");
        } else {
          setErrorKey("track.errors.unavailable");
        }
        window.requestAnimationFrame(() => errorRef.current?.focus());
        return;
      }
      setResult(response.data);
    } finally {
      setSubmitting(false);
    }
  };

  const inputClass = "min-h-12 w-full rounded-lg border border-strong bg-surface px-3 py-2 font-mono text-base";

  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <header className="space-y-2 border-b border-hairline pb-4">
        <h1 className="text-3xl font-bold">{t("track.title")}</h1>
        <p className="text-base text-ink-2">{t("track.subtitle")}</p>
      </header>

      <form onSubmit={(event) => void onSubmit(event)} noValidate className="space-y-4 rounded-xl border border-hairline bg-surface p-6">
        <div className="space-y-1">
          <label htmlFor={`${ids}-ref`} className="block text-base font-semibold">
            {t("track.refLabel")}
          </label>
          <p id={`${ids}-ref-hint`} className="text-sm text-ink-2">
            {t("track.refHint")}
          </p>
          <input
            id={`${ids}-ref`}
            value={refInput}
            onChange={(event) => setRefInput(event.target.value)}
            aria-describedby={`${ids}-ref-hint`}
            autoComplete="off"
            spellCheck={false}
            className={inputClass}
          />
        </div>

        <div className="space-y-1">
          <label htmlFor={`${ids}-code`} className="block text-base font-semibold">
            {t("track.codeLabel")}
          </label>
          <p id={`${ids}-code-hint`} className="text-sm text-ink-2">
            {t("track.codeHint")}
          </p>
          <input
            id={`${ids}-code`}
            value={codeInput}
            onChange={(event) => setCodeInput(event.target.value)}
            aria-describedby={`${ids}-code-hint`}
            autoComplete="off"
            spellCheck={false}
            className={inputClass}
          />
        </div>

        <button
          type="submit"
          disabled={submitting}
          className="touch-target-aaa rounded-lg bg-navy px-5 text-base font-semibold text-white disabled:opacity-60"
        >
          {submitting ? t("track.checking") : t("track.submit")}
        </button>

        <div ref={errorRef} tabIndex={-1} aria-live="polite" className="outline-none">
          {errorKey !== null && (
            <p className="flex items-start gap-2 rounded-lg border-2 border-crimson bg-crimson-tint p-4 text-base font-semibold text-crimson">
              <AlertTriangle aria-hidden="true" className="mt-0.5 h-5 w-5 shrink-0" />
              <span>{t(errorKey)}</span>
            </p>
          )}
        </div>
      </form>

      {result !== null && (
        <section aria-live="polite" className="space-y-4 rounded-xl border border-hairline bg-surface p-6">
          <div className="flex flex-wrap items-center gap-3">
            <StatusBadge state="valid" label={t(STAGE_KEYS[result.stage])} />
            {result.is_demo && <StatusBadge state="pending" label={t("status.simulated")} />}
          </div>
          <dl className="space-y-3">
            <div>
              <dt className="text-sm font-semibold text-ink-2">{t("track.result.stage")}</dt>
              <dd className="text-xl font-bold">{t(STAGE_KEYS[result.stage])}</dd>
            </div>
            <div>
              <dt className="text-sm font-semibold text-ink-2">{t("track.result.enteredAt")}</dt>
              <dd className="text-base">{formatEat(result.stage_entered_at) ?? result.stage_entered_at} EAT</dd>
            </div>
            <div>
              <dt className="text-sm font-semibold text-ink-2">{t("track.result.nextStep")}</dt>
              <dd className="text-base">
                {NEXT_STEP_KEYS[result.next_step] !== undefined ? t(NEXT_STEP_KEYS[result.next_step]) : t("track.next.received")}
              </dd>
            </div>
          </dl>
        </section>
      )}
    </div>
  );
}
