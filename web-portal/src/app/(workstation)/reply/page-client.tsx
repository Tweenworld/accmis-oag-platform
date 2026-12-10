"use client";

import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, Plus, Trash2 } from "lucide-react";
import {
  PLEA_POSTURES,
  api,
  callApi,
  computeSafeHarborCentsSchedule,
  describeFailure,
  formatCentsToKes,
  parseKesToCents,
  type PleaPosture,
} from "../../../lib/api-client";
import { en } from "../../../lib/i18n";
import { StatusBadge } from "../../../components/StatusBadge";
import { z } from "zod";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const MIN_MONTHS = 1;
const MAX_MONTHS = 12;

interface CountDraft {
  localId: string;
  /** Idempotency key for this count's request, reused on retry. */
  requestKey: string;
  allegationId: string;
  posture: PleaPosture;
  text: string;
  exhibits: string;
  sent: boolean;
}

type CountResult = { localId: string; ok: boolean; message: string };

function newCount(): CountDraft {
  return {
    localId: crypto.randomUUID(),
    requestKey: crypto.randomUUID(),
    allegationId: "",
    posture: "DENY_WITH_SUBSTANTIVE_DEFENCE",
    text: "",
    exhibits: "",
    sent: false,
  };
}

export default function AdvocateReplyPage() {
  const ids = useId();
  const [complaintId, setComplaintId] = useState("");
  const [counts, setCounts] = useState<CountDraft[]>(() => [newCount()]);
  const [errors, setErrors] = useState<{ fieldId: string; message: string }[]>([]);
  const [sending, setSending] = useState(false);
  const [results, setResults] = useState<CountResult[]>([]);
  const [totalRaw, setTotalRaw] = useState("");
  const [monthsRaw, setMonthsRaw] = useState("4");
  const headingRef = useRef<HTMLHeadingElement>(null);
  const summaryRef = useRef<HTMLDivElement>(null);

  const unsent = counts.some((count) => !count.sent && count.text.trim() !== "");

  useEffect(() => {
    headingRef.current?.focus();
  }, []);

  // Replies live in memory only: warn before leaving with unsent text.
  useEffect(() => {
    if (!unsent) return undefined;
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [unsent]);

  // Editing an already-sent count makes it a new reply, so it gets a new idempotency key.
  const update = (localId: string, patch: Partial<CountDraft>) =>
    setCounts((prev) =>
      prev.map((count) =>
        count.localId === localId
          ? { ...count, ...patch, sent: false, requestKey: count.sent ? crypto.randomUUID() : count.requestKey }
          : count,
      ),
    );

  const validate = (): { fieldId: string; message: string }[] => {
    const found: { fieldId: string; message: string }[] = [];
    if (!UUID.test(complaintId.trim())) found.push({ fieldId: `${ids}-complaint`, message: en("reply.errors.complaintId") });
    counts.forEach((count, index) => {
      if (count.sent) return;
      if (!UUID.test(count.allegationId.trim()))
        found.push({ fieldId: `${ids}-${count.localId}-allegation`, message: en("reply.errors.allegation", { n: index + 1 }) });
      if (count.text.trim() === "")
        found.push({ fieldId: `${ids}-${count.localId}-text`, message: en("reply.errors.text", { n: index + 1 }) });
    });
    return found;
  };

  const send = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const found = validate();
    setErrors(found);
    if (found.length > 0) {
      window.requestAnimationFrame(() => summaryRef.current?.focus());
      return;
    }
    setSending(true);
    const outcomes: CountResult[] = [];
    try {
      // One count per request, in order; stop at the first failure so nothing is sent out of order.
      for (const [index, count] of counts.entries()) {
        if (count.sent) continue;
        const result = await callApi(
          () =>
            api.POST("/api/v1/advocate/complaints/{complaintId}/reply", {
              params: { path: { complaintId: complaintId.trim() } },
              body: {
                allegation_id: count.allegationId.trim(),
                respondent_plea_posture: count.posture,
                respondent_reply_text: count.text.trim(),
                exhibit_evidence_ids: count.exhibits
                  .split(",")
                  .map((item) => item.trim())
                  .filter((item) => item !== ""),
              },
              headers: { "X-Idempotency-Key": count.requestKey },
            }),
          z.unknown(),
        );
        if (result.ok) {
          outcomes.push({ localId: count.localId, ok: true, message: en("reply.countResult.ok", { n: index + 1 }) });
          setCounts((prev) => prev.map((item) => (item.localId === count.localId ? { ...item, sent: true } : item)));
          continue;
        }
        const failure = result.failure;
        const notServed =
          failure.kind === "http" && (failure.status === 405 || (failure.status === 404 && !failure.isProblemJson));
        outcomes.push({
          localId: count.localId,
          ok: false,
          message: notServed
            ? en("reply.notServed", { status: failure.kind === "http" ? failure.status : 0 })
            : en("reply.countResult.failed", { n: index + 1, detail: describeFailure(failure) }),
        });
        break;
      }
    } finally {
      setResults(outcomes);
      setSending(false);
    }
  };

  // ---------------------------------------------------------------- repayment preview (BigInt cents)
  const totalCents = parseKesToCents(totalRaw);
  const months = /^\d{1,2}$/.test(monthsRaw) ? Number.parseInt(monthsRaw, 10) : null;
  const monthsValid = months !== null && months >= MIN_MONTHS && months <= MAX_MONTHS;
  const totalValid = totalCents !== null && totalCents > 0n;
  const schedule = totalValid && monthsValid && totalCents !== null && months !== null ? computeSafeHarborCentsSchedule(totalCents, months) : [];
  const scheduleSum = schedule.reduce((sum, cents) => sum + cents, 0n);

  const inputClass = "min-h-12 w-full rounded-lg border border-strong bg-surface px-3 text-base";
  const fieldError = (fieldId: string) => errors.find((error) => error.fieldId === fieldId)?.message;

  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <header className="space-y-1 border-b border-hairline pb-4">
        <h1 ref={headingRef} tabIndex={-1} data-focus-heading className="text-3xl font-bold">
          {en("reply.title")}
        </h1>
        <p className="text-base text-ink-2">{en("reply.subtitle")}</p>
      </header>

      <section aria-labelledby={`${ids}-clock`} className="space-y-2 rounded-xl border border-hairline bg-surface p-5">
        <h2 id={`${ids}-clock`} className="text-lg font-bold">
          {en("reply.clockTitle")}
        </h2>
        <StatusBadge state="unknown" label={en("common.notProvided")} />
        <p className="text-base">{en("reply.clockUnavailable")}</p>
        <p className="text-base text-ink-2">{en("reply.consequence")}</p>
      </section>

      {errors.length > 0 && (
        <div ref={summaryRef} tabIndex={-1} className="space-y-2 rounded-lg border-2 border-crimson bg-crimson-tint p-4">
          <h2 className="flex items-center gap-2 text-lg font-bold text-crimson">
            <AlertTriangle aria-hidden="true" className="h-5 w-5" />
            {en("common.errorSummary")}
          </h2>
          <ul className="list-disc space-y-1 pl-6">
            {errors.map((error) => (
              <li key={error.fieldId}>
                <a
                  href={`#${error.fieldId}`}
                  onClick={(event) => {
                    event.preventDefault();
                    document.getElementById(error.fieldId)?.focus();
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

      <form onSubmit={(event) => void send(event)} noValidate className="space-y-5 rounded-xl border border-hairline bg-surface p-5">
        <div className="space-y-1">
          <label htmlFor={`${ids}-complaint`} className="block text-base font-semibold">
            {en("reply.complaintId")}
          </label>
          <input
            id={`${ids}-complaint`}
            value={complaintId}
            onChange={(event) => setComplaintId(event.target.value)}
            autoComplete="off"
            spellCheck={false}
            aria-invalid={fieldError(`${ids}-complaint`) !== undefined}
            className={`${inputClass} font-mono`}
          />
        </div>

        <h2 className="text-lg font-bold">{en("reply.countsTitle")}</h2>
        <p className="text-base text-ink-2">{en("reply.countsNote")}</p>

        <ol className="space-y-4">
          {counts.map((count, index) => {
            const base = `${ids}-${count.localId}`;
            return (
              <li key={count.localId}>
                <fieldset className="space-y-3 rounded-lg border border-strong p-4">
                  <legend className="px-1 text-base font-bold">{en("reply.count", { n: index + 1 })}</legend>
                  {count.sent && <StatusBadge state="valid" label={en("reply.countResult.ok", { n: index + 1 })} />}
                  <div className="space-y-1">
                    <label htmlFor={`${base}-allegation`} className="block text-base font-semibold">
                      {en("reply.allegationId")}
                    </label>
                    <input
                      id={`${base}-allegation`}
                      value={count.allegationId}
                      onChange={(event) => update(count.localId, { allegationId: event.target.value })}
                      autoComplete="off"
                      spellCheck={false}
                      aria-invalid={fieldError(`${base}-allegation`) !== undefined}
                      className={`${inputClass} font-mono`}
                    />
                  </div>
                  <div className="space-y-1">
                    <label htmlFor={`${base}-posture`} className="block text-base font-semibold">
                      {en("reply.posture")}
                    </label>
                    <select
                      id={`${base}-posture`}
                      value={count.posture}
                      onChange={(event) =>
                        update(count.localId, {
                          posture: PLEA_POSTURES.find((item) => item === event.target.value) ?? count.posture,
                        })
                      }
                      className={inputClass}
                    >
                      {PLEA_POSTURES.map((posture) => (
                        <option key={posture} value={posture}>
                          {en(`reply.posture.${posture}`)}
                        </option>
                      ))}
                    </select>
                  </div>
                  <div className="space-y-1">
                    <label htmlFor={`${base}-text`} className="block text-base font-semibold">
                      {en("reply.text")}
                    </label>
                    <textarea
                      id={`${base}-text`}
                      rows={5}
                      value={count.text}
                      onChange={(event) => update(count.localId, { text: event.target.value })}
                      aria-invalid={fieldError(`${base}-text`) !== undefined}
                      className="w-full rounded-lg border border-strong bg-surface p-3 text-base"
                    />
                  </div>
                  <div className="space-y-1">
                    <label htmlFor={`${base}-exhibits`} className="block text-base font-semibold">
                      {en("reply.exhibits")}
                    </label>
                    <input
                      id={`${base}-exhibits`}
                      value={count.exhibits}
                      onChange={(event) => update(count.localId, { exhibits: event.target.value })}
                      autoComplete="off"
                      className={`${inputClass} font-mono`}
                    />
                  </div>
                  {counts.length > 1 && (
                    <button
                      type="button"
                      onClick={() => setCounts((prev) => prev.filter((item) => item.localId !== count.localId))}
                      className="touch-target-aaa inline-flex items-center gap-2 rounded-lg border border-strong bg-surface px-4 text-base font-semibold"
                    >
                      <Trash2 aria-hidden="true" className="h-5 w-5" />
                      {en("reply.removeCount", { n: index + 1 })}
                    </button>
                  )}
                </fieldset>
              </li>
            );
          })}
        </ol>

        <div className="flex flex-wrap gap-3">
          <button
            type="button"
            onClick={() => setCounts((prev) => [...prev, newCount()])}
            className="touch-target-aaa inline-flex items-center gap-2 rounded-lg border border-strong bg-surface px-4 text-base font-semibold"
          >
            <Plus aria-hidden="true" className="h-5 w-5" />
            {en("reply.addCount")}
          </button>
          <button
            type="submit"
            disabled={sending}
            className="touch-target-aaa rounded-lg bg-navy px-5 text-base font-semibold text-white disabled:opacity-60"
          >
            {sending ? en("reply.sending") : en("reply.submit")}
          </button>
        </div>

        <ul aria-live="polite" className="space-y-2">
          {results.map((result) => (
            <li key={result.localId}>
              <StatusBadge state={result.ok ? "valid" : "invalid"} label={result.message} />
            </li>
          ))}
        </ul>
      </form>

      <section aria-labelledby={`${ids}-plan`} className="space-y-4 rounded-xl border border-hairline bg-surface p-5">
        <h2 id={`${ids}-plan`} className="text-lg font-bold">
          {en("plan.title")}
        </h2>
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="space-y-1">
            <label htmlFor={`${ids}-total`} className="block text-base font-semibold">
              {en("plan.total")}
            </label>
            <input
              id={`${ids}-total`}
              inputMode="decimal"
              value={totalRaw}
              onChange={(event) => setTotalRaw(event.target.value)}
              aria-describedby={`${ids}-total-hint`}
              aria-invalid={totalRaw !== "" && !totalValid}
              className={`${inputClass} tabular-kes`}
            />
            <p id={`${ids}-total-hint`} className="text-sm text-ink-2">
              {totalRaw !== "" && !totalValid ? en("plan.totalError") : en("plan.totalHint")}
            </p>
          </div>
          <div className="space-y-1">
            <label htmlFor={`${ids}-months`} className="block text-base font-semibold">
              {en("plan.months")}
            </label>
            <input
              id={`${ids}-months`}
              type="number"
              min={MIN_MONTHS}
              max={MAX_MONTHS}
              step={1}
              value={monthsRaw}
              onChange={(event) => setMonthsRaw(event.target.value)}
              aria-invalid={!monthsValid}
              className={`${inputClass} tabular-kes`}
            />
          </div>
        </div>

        {schedule.length > 0 && totalCents !== null && (
          <>
            <ol className="grid gap-2 sm:grid-cols-3">
              {schedule.map((cents, index) => (
                <li key={index} className="rounded-lg bg-elevated p-3">
                  <span className="block text-sm text-ink-2">{en("plan.installment", { n: index + 1 })}</span>
                  <span className="tabular-kes block text-base font-bold">{formatCentsToKes(cents)}</span>
                </li>
              ))}
            </ol>
            <p className="text-base">{en("plan.remainder")}</p>
            {scheduleSum === totalCents && (
              <p className="text-base">
                {en("plan.sum", { sum: formatCentsToKes(scheduleSum), total: formatCentsToKes(totalCents) })}
              </p>
            )}
          </>
        )}
        <p className="text-base text-ink-2">{en("plan.proposal")}</p>
      </section>
    </div>
  );
}
