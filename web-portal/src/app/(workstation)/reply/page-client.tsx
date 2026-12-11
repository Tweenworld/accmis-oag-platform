"use client";

import { useCallback, useEffect, useId, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, ShieldAlert } from "lucide-react";
import {
  PLEA_POSTURES,
  advocateCaseDetailSchema,
  advocateCaseListSchema,
  advocateReplyResponseSchema,
  api,
  callApi,
  computeSafeHarborCentsSchedule,
  describeFailure,
  formatCentsToKes,
  formatCentsToPlainDecimal,
  formatKesExact,
  parseKesToCents,
  type AdvocateCaseDetail,
  type AdvocateCaseSummary,
  type AdvocateReplyResponse,
  type PleaPosture,
} from "../../../lib/api-client";
import { en, formatEat } from "../../../lib/i18n";
import { StatusBadge } from "../../../components/StatusBadge";

interface CountDraft {
  allegationId: string;
  countNumber: number;
  soppecCode: string;
  claimedCurrency: string;
  claimedAmount: string;
  posture: PleaPosture;
  text: string;
  exhibits: string;
}

export default function AdvocateReplyPage() {
  const ids = useId();
  const [cases, setCases] = useState<AdvocateCaseSummary[]>([]);
  const [loadingList, setLoadingList] = useState(true);
  const [listError, setListError] = useState<string | null>(null);

  const [selectedId, setSelectedId] = useState<string>("");
  const [detail, setDetail] = useState<AdvocateCaseDetail | null>(null);
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);

  const [counts, setCounts] = useState<CountDraft[]>([]);
  const [requestKey, setRequestKey] = useState<string>(() => crypto.randomUUID());
  const [includeSafeHarbor, setIncludeSafeHarbor] = useState(false);
  const [totalRaw, setTotalRaw] = useState("");
  const [monthsRaw, setMonthsRaw] = useState("4");

  const [errors, setErrors] = useState<{ fieldId: string; message: string }[]>([]);
  const [sending, setSending] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [submitted, setSubmitted] = useState<AdvocateReplyResponse | null>(null);

  const headingRef = useRef<HTMLHeadingElement>(null);
  const summaryRef = useRef<HTMLDivElement>(null);

  const unsent = counts.some((c) => c.text.trim() !== "") && submitted === null;

  useEffect(() => {
    headingRef.current?.focus();
  }, []);

  useEffect(() => {
    if (!unsent) return undefined;
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [unsent]);

  useEffect(() => {
    let active = true;
    void callApi(() => api.GET("/api/v1/advocate/cases", {}), advocateCaseListSchema).then((res) => {
      if (!active) return;
      setLoadingList(false);
      if (!res.ok) {
        setListError(describeFailure(res.failure));
        return;
      }
      setCases(res.data.cases);
      if (res.data.cases.length > 0) {
        setSelectedId((prev) =>
          prev && res.data.cases.some((c) => c.complaint_id === prev)
            ? prev
            : res.data.cases[0].complaint_id,
        );
      }
    });
    return () => {
      active = false;
    };
  }, []);

  const refreshDetail = useCallback(async (complaintId: string) => {
    if (!complaintId) return;
    setLoadingDetail(true);
    setDetailError(null);
    setSubmitted(null);
    setSubmitError(null);
    const res = await callApi(
      () =>
        api.GET("/api/v1/advocate/cases/{complaintId}", {
          params: { path: { complaintId } },
        }),
      advocateCaseDetailSchema,
    );
    setLoadingDetail(false);
    if (!res.ok) {
      setDetailError(describeFailure(res.failure));
      setDetail(null);
      setCounts([]);
      return;
    }
    setDetail(res.data);
    setCounts(
      res.data.counts.map((c) => ({
        allegationId: c.allegation_id,
        countNumber: c.count_number,
        soppecCode: c.soppec_code,
        claimedCurrency: c.claimed_currency,
        claimedAmount: c.claimed_amount,
        posture: "DENY_WITH_SUBSTANTIVE_DEFENCE",
        text: "",
        exhibits: "",
      })),
    );
    setMonthsRaw(
      String(
        Math.min(
          Math.max(4, res.data.safe_harbor_months.min_months),
          res.data.safe_harbor_months.max_months,
        ),
      ),
    );
    setRequestKey(crypto.randomUUID());
  }, []);

  useEffect(() => {
    if (!selectedId) return undefined;
    let active = true;
    void callApi(
      () =>
        api.GET("/api/v1/advocate/cases/{complaintId}", {
          params: { path: { complaintId: selectedId } },
        }),
      advocateCaseDetailSchema,
    ).then((res) => {
      if (!active) return;
      setLoadingDetail(false);
      if (!res.ok) {
        setDetailError(describeFailure(res.failure));
        setDetail(null);
        setCounts([]);
        return;
      }
      setDetailError(null);
      setSubmitted(null);
      setSubmitError(null);
      setDetail(res.data);
      setCounts(
        res.data.counts.map((c) => ({
          allegationId: c.allegation_id,
          countNumber: c.count_number,
          soppecCode: c.soppec_code,
          claimedCurrency: c.claimed_currency,
          claimedAmount: c.claimed_amount,
          posture: "DENY_WITH_SUBSTANTIVE_DEFENCE",
          text: "",
          exhibits: "",
        })),
      );
      setMonthsRaw(
        String(
          Math.min(
            Math.max(4, res.data.safe_harbor_months.min_months),
            res.data.safe_harbor_months.max_months,
          ),
        ),
      );
      setRequestKey(crypto.randomUUID());
    });
    return () => {
      active = false;
    };
  }, [selectedId]);

  const updateCount = (allegationId: string, patch: Partial<CountDraft>) => {
    setCounts((prev) =>
      prev.map((c) => (c.allegationId === allegationId ? { ...c, ...patch } : c)),
    );
    if (submitted !== null) {
      setSubmitted(null);
      setRequestKey(crypto.randomUUID());
    }
  };

  const minMonths = detail?.safe_harbor_months.min_months ?? 1;
  const maxMonths = detail?.safe_harbor_months.max_months ?? 12;
  const totalCents = parseKesToCents(totalRaw);
  const months = Number.parseInt(monthsRaw, 10);
  const monthsValid = Number.isInteger(months) && months >= minMonths && months <= maxMonths;
  const scheduleCents =
    includeSafeHarbor && totalCents !== null && monthsValid
      ? computeSafeHarborCentsSchedule(totalCents, months, maxMonths)
      : [];

  const onSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!detail) return;
    const found: { fieldId: string; message: string }[] = [];
    counts.forEach((c) => {
      if (c.text.trim() === "") {
        found.push({
          fieldId: `${ids}-text-${c.allegationId}`,
          message: en("reply.errors.text", { n: c.countNumber }),
        });
      }
    });
    if (includeSafeHarbor) {
      if (totalCents === null || totalCents <= 0n) {
        found.push({
          fieldId: `${ids}-total`,
          message: "Enter a positive Safe-Harbor settlement total (max 2 decimals).",
        });
      }
      if (!monthsValid) {
        found.push({
          fieldId: `${ids}-months`,
          message: `Installment months must be between ${minMonths} and ${maxMonths}.`,
        });
      }
    }
    setErrors(found);
    if (found.length > 0) {
      queueMicrotask(() => summaryRef.current?.focus());
      return;
    }

    setSending(true);
    setSubmitError(null);
    const bodyPayload = {
      counts: counts.map((c) => ({
        allegation_id: c.allegationId,
        respondent_plea_posture: c.posture,
        respondent_reply_text: c.text.trim(),
        exhibit_labels: c.exhibits
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
      })),
      ...(includeSafeHarbor && totalCents !== null && monthsValid
        ? {
            safe_harbor: {
              total_kes: formatCentsToPlainDecimal(totalCents),
              months,
              client_schedule_kes: scheduleCents.map(formatCentsToPlainDecimal),
            },
          }
        : {}),
    };

    const res = await callApi(
      () =>
        api.POST("/api/v1/advocate/cases/{complaintId}/reply", {
          params: {
            path: { complaintId: detail.complaint_id },
            header: { "X-Idempotency-Key": requestKey },
          },
          body: bodyPayload,
        }),
      advocateReplyResponseSchema,
    );
    setSending(false);
    if (!res.ok) {
      setSubmitError(en("reply.failed", { detail: describeFailure(res.failure) }));
      return;
    }
    setSubmitted(res.data);
    void refreshDetail(detail.complaint_id);
  };

  const dueEat = detail?.section53_due_at ? formatEat(detail.section53_due_at) : null;
  const servedEat = detail?.served_at ? formatEat(detail.served_at) : null;

  return (
    <div className="space-y-6">
      <div className="space-y-2">
        <h1 ref={headingRef} tabIndex={-1} className="text-3xl font-bold tracking-tight outline-none">
          {en("reply.title")}
        </h1>
        <p className="max-w-2xl text-base text-ink-2">{en("reply.subtitle")}</p>
      </div>

      {loadingList && (
        <p role="status" className="rounded-xl border border-hairline bg-surface p-4 text-base text-ink-2">
          Loading served cases…
        </p>
      )}

      {listError && (
        <div role="alert" className="rounded-xl border-2 border-crimson bg-surface p-4 text-base text-crimson">
          {listError}
        </div>
      )}

      {!loadingList && !listError && cases.length === 0 && (
        <div className="rounded-xl border border-hairline bg-surface p-6 text-base text-ink-2">
          No complaints with recorded Section 53 service are currently assigned to your P.105 roll.
        </div>
      )}

      {cases.length > 0 && (
        <section className="rounded-xl border border-hairline bg-surface p-5 space-y-3">
          <label htmlFor={`${ids}-case-select`} className="block text-sm font-bold text-ink">
            Served complaint
          </label>
          <select
            id={`${ids}-case-select`}
            value={selectedId}
            onChange={(e) => setSelectedId(e.target.value)}
            className="min-h-12 w-full max-w-xl rounded-lg border border-strong bg-surface px-3 text-base"
          >
            {cases.map((c) => (
              <option key={c.complaint_id} value={c.complaint_id}>
                {c.acc_ref_number} · {c.current_state}
                {c.is_demo ? " (Demo)" : ""}
              </option>
            ))}
          </select>
        </section>
      )}

      {loadingDetail && (
        <p role="status" className="rounded-xl border border-hairline bg-surface p-4 text-base text-ink-2">
          Loading case file…
        </p>
      )}

      {detailError && (
        <div role="alert" className="rounded-xl border-2 border-crimson bg-surface p-4 text-base text-crimson">
          {detailError}
        </div>
      )}

      {detail && (
        <>
          <section className="rounded-xl border border-hairline bg-surface p-5 space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-lg font-bold">
                {detail.acc_ref_number} · {en("reply.clockTitle")}
              </h2>
              <StatusBadge
                state={detail.is_past_due ? "invalid" : "pending"}
                label={detail.is_past_due ? "Past due (accepted as late)" : "Within Section 53 period"}
              />
            </div>
            <p className="text-sm text-ink-2">
              Served: <span className="font-mono">{servedEat ?? detail.served_at} EAT</span>
              {dueEat ? (
                <>
                  {" · "}Due: <span className="font-mono font-semibold">{dueEat} EAT</span>
                </>
              ) : null}
              {" · "}Latest reply version:{" "}
              <span className="font-mono font-semibold">{detail.latest_reply_version}</span>
            </p>
            <p className="text-sm text-ink-2">{en("reply.consequence")}</p>
            <p className="text-sm font-semibold">
              Alleged principal:{" "}
              <span className="font-mono">{formatKesExact(detail.alleged_principal_kes)}</span>
            </p>
          </section>

          <section className="rounded-xl border border-hairline bg-surface p-5 space-y-2">
            <div className="flex items-center justify-between gap-2">
              <h2 className="text-lg font-bold">Complaint narrative</h2>
              <StatusBadge
                state={detail.narrative.status === "WITHHELD" ? "pending" : "valid"}
                label={detail.narrative.status}
              />
            </div>
            {detail.narrative.status === "WITHHELD" ? (
              <p className="flex items-center gap-2 text-sm text-ink-2">
                <ShieldAlert aria-hidden="true" className="h-4 w-4 text-gold" />
                Narrative withheld ({detail.narrative.withheld_reason ?? "REDACTION_UNAVAILABLE"}) to protect whistleblower confidentiality. You can still answer every count below.
              </p>
            ) : (
              <p className="whitespace-pre-wrap text-base leading-relaxed text-ink">
                {detail.narrative.text ?? ""}
              </p>
            )}
          </section>

          {errors.length > 0 && (
            <div
              ref={summaryRef}
              tabIndex={-1}
              role="alert"
              aria-labelledby={`${ids}-err-h`}
              className="rounded-xl border-2 border-crimson bg-surface p-4 outline-none"
            >
              <h2 id={`${ids}-err-h`} className="flex items-center gap-2 text-base font-bold text-crimson">
                <AlertTriangle aria-hidden="true" className="h-5 w-5" />
                Please fix {errors.length} {errors.length === 1 ? "issue" : "issues"} before sending:
              </h2>
              <ul className="mt-2 list-disc space-y-1 pl-5 text-sm">
                {errors.map((e) => (
                  <li key={e.fieldId}>
                    <a href={`#${e.fieldId}`} className="font-semibold text-navy underline">
                      {e.message}
                    </a>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {submitError && (
            <div role="alert" className="rounded-xl border-2 border-crimson bg-surface p-4 text-base text-crimson">
              {submitError}
            </div>
          )}

          {submitted && (
            <div role="status" className="rounded-xl border-2 border-forest bg-surface p-4 space-y-1">
              <p className="font-bold text-forest">
                Reply version {submitted.version} recorded ({submitted.is_late ? "flagged late" : "on time"}) at{" "}
                {formatEat(submitted.submitted_at) ?? submitted.submitted_at} EAT.
              </p>
              {submitted.safe_harbor && (
                <p className="text-sm text-ink-2">
                  Safe-Harbor proposal {submitted.safe_harbor.status}:{" "}
                  {formatKesExact(submitted.safe_harbor.total_kes)} over {submitted.safe_harbor.months} months
                  (proposal pending approval by State Counsel).
                </p>
              )}
            </div>
          )}

          <form onSubmit={onSubmit} noValidate className="space-y-5">
            {counts.map((c) => (
              <fieldset key={c.allegationId} className="rounded-xl border border-hairline bg-surface p-5 space-y-4">
                <legend className="px-2 text-lg font-bold">
                  {en("reply.count", { n: c.countNumber })} · {c.soppecCode} ({c.claimedCurrency}{" "}
                  {c.claimedAmount})
                </legend>
                <div className="space-y-1">
                  <label htmlFor={`${ids}-posture-${c.allegationId}`} className="block text-sm font-bold">
                    {en("reply.posture")}
                  </label>
                  <select
                    id={`${ids}-posture-${c.allegationId}`}
                    value={c.posture}
                    onChange={(e) =>
                      updateCount(c.allegationId, { posture: e.target.value as PleaPosture })
                    }
                    className="min-h-12 w-full max-w-md rounded-lg border border-strong bg-surface px-3 text-base"
                  >
                    {PLEA_POSTURES.map((p) => (
                      <option key={p} value={p}>
                        {en(`reply.posture.${p}`)}
                      </option>
                    ))}
                  </select>
                </div>
                <div className="space-y-1">
                  <label htmlFor={`${ids}-text-${c.allegationId}`} className="block text-sm font-bold">
                    {en("reply.text")}
                  </label>
                  <textarea
                    id={`${ids}-text-${c.allegationId}`}
                    rows={4}
                    value={c.text}
                    onChange={(e) => updateCount(c.allegationId, { text: e.target.value })}
                    className="w-full rounded-lg border border-strong bg-surface p-3 text-base"
                  />
                </div>
                <div className="space-y-1">
                  <label htmlFor={`${ids}-exhibits-${c.allegationId}`} className="block text-sm font-bold">
                    Exhibit labels (comma separated, optional)
                  </label>
                  <input
                    id={`${ids}-exhibits-${c.allegationId}`}
                    type="text"
                    value={c.exhibits}
                    onChange={(e) => updateCount(c.allegationId, { exhibits: e.target.value })}
                    className="min-h-12 w-full max-w-lg rounded-lg border border-strong bg-surface px-3 text-base"
                  />
                </div>
              </fieldset>
            ))}

            <section className="rounded-xl border border-hairline bg-surface p-5 space-y-4">
              <label className="flex items-center gap-3 text-base font-bold">
                <input
                  type="checkbox"
                  checked={includeSafeHarbor}
                  onChange={(e) => setIncludeSafeHarbor(e.target.checked)}
                  className="h-5 w-5"
                />
                Include a Safe-Harbor installment proposal (proposal pending approval)
              </label>
              {includeSafeHarbor && (
                <div className="grid gap-4 sm:grid-cols-2">
                  <div className="space-y-1">
                    <label htmlFor={`${ids}-total`} className="block text-sm font-bold">
                      Settlement total (KES, max 2 decimal places)
                    </label>
                    <input
                      id={`${ids}-total`}
                      type="text"
                      value={totalRaw}
                      onChange={(e) => setTotalRaw(e.target.value)}
                      placeholder="150000.00"
                      className="min-h-12 w-full rounded-lg border border-strong bg-surface px-3 text-base font-mono"
                    />
                  </div>
                  <div className="space-y-1">
                    <label htmlFor={`${ids}-months`} className="block text-sm font-bold">
                      Months ({minMonths}–{maxMonths})
                    </label>
                    <input
                      id={`${ids}-months`}
                      type="number"
                      min={minMonths}
                      max={maxMonths}
                      value={monthsRaw}
                      onChange={(e) => setMonthsRaw(e.target.value)}
                      className="min-h-12 w-full rounded-lg border border-strong bg-surface px-3 text-base font-mono"
                    />
                  </div>
                  {scheduleCents.length > 0 && (
                    <div className="sm:col-span-2 rounded-lg border border-hairline bg-canvas p-3 text-sm space-y-1">
                      <p className="font-semibold">
                        Installment preview (proposal pending approval — server verifies exact cent schedule):
                      </p>
                      <p className="font-mono text-ink-2">
                        {scheduleCents.map((c, idx) => `#${idx + 1}: ${formatCentsToKes(c)}`).join(" · ")}
                      </p>
                    </div>
                  )}
                </div>
              )}
            </section>

            <button
              type="submit"
              disabled={sending || counts.length === 0}
              className="touch-target-aaa rounded-lg bg-navy px-6 text-base font-bold text-white disabled:opacity-60"
            >
              {sending ? en("reply.sending") : en("reply.submit")}
            </button>
          </form>
        </>
      )}
    </div>
  );
}
