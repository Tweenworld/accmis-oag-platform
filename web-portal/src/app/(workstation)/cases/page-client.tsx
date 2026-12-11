"use client";

import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, Lock } from "lucide-react";
import {
  api,
  batchApproveResponseSchema,
  callApi,
  describeFailure,
  ihadrNoteItemSchema,
  ihadrNoteListSchema,
  recordServiceResponseSchema,
  workbenchCaseListSchema,
  type IHADRNoteItem,
  type WorkbenchCaseItem,
} from "../../../lib/api-client";
import type { AccmisRole } from "../../../lib/server/roles";
import { en, formatEat } from "../../../lib/i18n";
import { StatusBadge } from "../../../components/StatusBadge";
import { TiledDLPViewer } from "../../../components/TiledDLPViewer";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const APPROVER_ROLES = new Set(["SUPERVISOR", "COMMISSIONER"]);
const SERVICE_RECORDER_ROLES = new Set(["COUNSEL", "SUPERVISOR"]);
const WORKBENCH_CASE_ROLES = new Set(["COUNSEL", "MEDIATOR", "SUPERVISOR"]);
const IHADR_READ_ROLES = new Set(["MEDIATOR", "AUDITOR"]);
const IHADR_WRITE_ROLES = new Set(["MEDIATOR"]);

type Room = "case" | "privileged";
type BatchResult = { ok: true; dispatched: number; failed: number; items: { id: string; ok: boolean; error: string }[] } | { ok: false; message: string };

export default function CounselWorkbenchPage({
  role,
  acr,
  subject,
}: {
  role: AccmisRole;
  acr: string | null;
  subject: string;
}) {
  const ids = useId();

  // Evidence loader (no case-list endpoint exists yet).
  const [complaintId, setComplaintId] = useState("");
  const [wormKey, setWormKey] = useState("");
  const [loaderErrors, setLoaderErrors] = useState<{ complaint?: string; worm?: string }>({});
  const [loaded, setLoaded] = useState<{ complaintId: string; wormKey: string } | null>(null);

  // Workbench case selector + IHADR notes (role-gated).
  const canListCases = WORKBENCH_CASE_ROLES.has(role);
  const canReadIHADR = IHADR_READ_ROLES.has(role);
  const canWriteIHADR = IHADR_WRITE_ROLES.has(role);

  const [workbenchCases, setWorkbenchCases] = useState<WorkbenchCaseItem[]>([]);
  const [casesError, setCasesError] = useState<string | null>(null);
  const [ihadrNotes, setIhadrNotes] = useState<IHADRNoteItem[]>([]);
  const [ihadrError, setIhadrError] = useState<string | null>(null);
  const [ihadrOutcome, setIhadrOutcome] = useState<"IN_PROGRESS" | "SETTLED" | "IMPASSE">("IN_PROGRESS");
  const [ihadrOfferKes, setIhadrOfferKes] = useState("");
  const [ihadrIdemKey, setIhadrIdemKey] = useState(() => crypto.randomUUID());
  const [savingIhadr, setSavingIhadr] = useState(false);

  // Two rooms, two separate text boxes: one note can never be written to both.
  const [room, setRoom] = useState<Room>("case");
  const [caseNote, setCaseNote] = useState("");
  const [mediationNote, setMediationNote] = useState("");
  const [announcement, setAnnouncement] = useState("");

  // Maker-checker.
  const [recommendationId, setRecommendationId] = useState("");
  const [approved, setApproved] = useState(true);
  const [reviewNotes, setReviewNotes] = useState("");
  const [sendingDecision, setSendingDecision] = useState(false);
  const [decisionError, setDecisionError] = useState<string | null>(null);
  const [batchResult, setBatchResult] = useState<BatchResult | null>(null);

  // Record Section 53 service of notice.
  const [servedAtLocal, setServedAtLocal] = useState("");
  const [serviceMethod, setServiceMethod] = useState<"EMAIL" | "REGISTERED_POST" | "PERSONAL_SERVICE">("EMAIL");
  const [proofRef, setProofRef] = useState("");
  const [serviceConfirmed, setServiceConfirmed] = useState(false);
  const [recordingService, setRecordingService] = useState(false);
  const [serviceError, setServiceError] = useState<string | null>(null);
  const [serviceRecordedDue, setServiceRecordedDue] = useState<string | null>(null);

  const headingRef = useRef<HTMLHeadingElement>(null);
  const roomHeadingRef = useRef<HTMLHeadingElement>(null);
  const firstRoomRender = useRef(true);

  useEffect(() => {
    headingRef.current?.focus();
  }, []);

  useEffect(() => {
    if (firstRoomRender.current) {
      firstRoomRender.current = false;
      return;
    }
    roomHeadingRef.current?.focus();
  }, [room]);

  useEffect(() => {
    if (!canListCases) return undefined;
    let active = true;
    void callApi(() => api.GET("/api/v1/workbench/cases", {}), workbenchCaseListSchema).then((res) => {
      if (!active) return;
      if (!res.ok) {
        setCasesError(describeFailure(res.failure));
        return;
      }
      setCasesError(null);
      setWorkbenchCases(res.data.cases);
    });
    return () => {
      active = false;
    };
  }, [canListCases]);

  useEffect(() => {
    if (!canReadIHADR || room !== "privileged") return undefined;
    const trimmed = complaintId.trim();
    if (!UUID.test(trimmed)) return undefined;
    let active = true;
    void callApi(
      () => api.GET("/api/v1/workbench/complaints/{complaintId}/ihadr-notes", { params: { path: { complaintId: trimmed } } }),
      ihadrNoteListSchema,
    ).then((res) => {
      if (!active) return;
      if (!res.ok) {
        setIhadrError(describeFailure(res.failure));
        return;
      }
      setIhadrError(null);
      setIhadrNotes(res.data.notes);
    });
    return () => {
      active = false;
    };
  }, [canReadIHADR, room, complaintId]);

  const submitIHADRNote = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!canWriteIHADR) return;
    setIhadrError(null);
    const trimmedCid = complaintId.trim();
    if (!UUID.test(trimmedCid)) {
      setIhadrError(en("cases.errors.complaintId"));
      return;
    }
    const text = mediationNote.trim();
    if (text === "") {
      setIhadrError("Write a mediation note before saving.");
      return;
    }
    setSavingIhadr(true);
    try {
      const res = await callApi(
        () =>
          api.POST("/api/v1/workbench/complaints/{complaintId}/ihadr-notes", {
            params: {
              path: { complaintId: trimmedCid },
              header: { "X-Idempotency-Key": ihadrIdemKey },
            },
            body: {
              note_text: text,
              session_outcome: ihadrOutcome,
              ...(ihadrOfferKes.trim() !== "" ? { settlement_offer_kes: ihadrOfferKes.trim() } : {}),
            },
          }),
        ihadrNoteItemSchema,
      );
      if (!res.ok) {
        setIhadrError(describeFailure(res.failure));
        return;
      }
      setIhadrNotes((prev) => [res.data, ...prev.filter((n) => n.note_id !== res.data.note_id)]);
      setMediationNote("");
      setIhadrOfferKes("");
      setIhadrIdemKey(crypto.randomUUID());
    } finally {
      setSavingIhadr(false);
    }
  };

  const loadEvidence = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const errors: { complaint?: string; worm?: string } = {};
    if (!UUID.test(complaintId.trim())) errors.complaint = en("cases.errors.complaintId");
    if (wormKey.trim() === "") errors.worm = en("cases.errors.wormKey");
    setLoaderErrors(errors);
    if (errors.complaint === undefined && errors.worm === undefined) {
      setLoaded({ complaintId: complaintId.trim(), wormKey: wormKey.trim() });
    }
  };

  const switchRoom = (next: Room) => {
    const unsaved = room === "case" ? caseNote.trim() !== "" : mediationNote.trim() !== "";
    if (unsaved && !window.confirm(en("cases.room.unsaved"))) return;
    setRoom(next);
    setAnnouncement(en(next === "privileged" ? "cases.room.announceEnter" : "cases.room.announceLeave"));
  };

  const sendDecision = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setDecisionError(null);
    setBatchResult(null);
    if (!UUID.test(complaintId.trim())) return setDecisionError(en("cases.errors.complaintId"));
    if (recommendationId.trim() === "") return setDecisionError(en("cases.supervisor.errors.recommendation"));
    setSendingDecision(true);
    try {
      const result = await callApi(
        () =>
          api.POST("/api/v1/workbench/supervisor/batch-approve", {
            body: {
              items: [
                {
                  complaint_id: complaintId.trim(),
                  recommendation_id: recommendationId.trim(),
                  approved,
                  review_notes: reviewNotes.trim(),
                },
              ],
            },
          }),
        batchApproveResponseSchema,
      );
      setBatchResult(
        result.ok
          ? {
              ok: true,
              dispatched: result.data.dispatched,
              failed: result.data.failed,
              items: (result.data.items ?? []).map((item) => ({ id: item.complaint_id, ok: item.accepted, error: item.error ?? "" })),
            }
          : { ok: false, message: en("cases.supervisor.failed", { detail: describeFailure(result.failure) }) },
      );
    } finally {
      setSendingDecision(false);
    }
  };

  const submitService = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setServiceError(null);
    setServiceRecordedDue(null);
    if (!UUID.test(complaintId.trim())) return setServiceError(en("cases.service.errors.complaintId"));
    if (servedAtLocal.trim() === "") return setServiceError(en("cases.service.errors.servedAt"));
    const parsedDate = new Date(servedAtLocal);
    if (Number.isNaN(parsedDate.getTime())) return setServiceError(en("cases.service.errors.servedAt"));
    if (proofRef.trim() === "" || proofRef.trim().length > 256) return setServiceError(en("cases.service.errors.proofRef"));
    if (!serviceConfirmed) return setServiceError(en("cases.service.errors.confirm"));

    setRecordingService(true);
    try {
      const result = await callApi(
        () =>
          api.POST("/api/v1/workbench/complaints/{complaintId}/record-service", {
            params: { path: { complaintId: complaintId.trim() } },
            body: {
              served_at: parsedDate.toISOString(),
              service_method: serviceMethod,
              proof_reference: proofRef.trim(),
            },
          }),
        recordServiceResponseSchema,
      );
      if (!result.ok) {
        if (result.failure.kind === "http" && result.failure.status === 409) {
          setServiceError(en("cases.service.conflict"));
        } else {
          setServiceError(describeFailure(result.failure));
        }
        return;
      }
      setServiceRecordedDue(formatEat(result.data.section53_due_at) ?? result.data.section53_due_at);
    } finally {
      setRecordingService(false);
    }
  };

  const inputClass = "min-h-12 w-full rounded-lg border border-strong bg-surface px-3 text-sm";
  const secondaryButton = "touch-target-aaa rounded-lg border border-strong bg-surface px-4 text-sm font-semibold text-ink";
  const disabledSave = "touch-target-aaa rounded-lg bg-navy px-4 text-sm font-semibold text-white disabled:opacity-60";

  return (
    <div className="space-y-6">
      <header className="space-y-1 border-b border-hairline pb-4">
        <h1 ref={headingRef} tabIndex={-1} data-focus-heading className="text-3xl font-bold">
          {en("cases.title")}
        </h1>
        <p className="text-base text-ink-2">{en("cases.subtitle")}</p>
      </header>

      {canListCases && (
        <section className="space-y-2 rounded-xl border border-hairline bg-surface p-4">
          <label htmlFor={`${ids}-case-select`} className="block text-sm font-semibold">
            Workbench cases
          </label>
          {casesError && <p className="text-sm font-semibold text-crimson">{casesError}</p>}
          <select
            id={`${ids}-case-select`}
            value={UUID.test(complaintId.trim()) ? complaintId.trim() : ""}
            onChange={(event) => setComplaintId(event.target.value)}
            className={inputClass}
          >
            <option value="">Select a case…</option>
            {workbenchCases.map((c) => (
              <option key={c.complaint_id} value={c.complaint_id}>
                {c.acc_ref_number} · {c.current_state} · {c.security_tier}
              </option>
            ))}
          </select>
        </section>
      )}

      <form onSubmit={loadEvidence} noValidate className="grid gap-3 rounded-xl border border-hairline bg-surface p-4 md:grid-cols-[1fr_1fr_auto] md:items-end">
        <div className="space-y-1">
          <label htmlFor={`${ids}-complaint`} className="block text-sm font-semibold">
            {en("cases.complaintId")}
          </label>
          <input
            id={`${ids}-complaint`}
            value={complaintId}
            onChange={(event) => setComplaintId(event.target.value)}
            autoComplete="off"
            spellCheck={false}
            aria-invalid={loaderErrors.complaint !== undefined}
            className={`${inputClass} font-mono`}
          />
          {loaderErrors.complaint !== undefined && <p className="text-sm font-semibold text-crimson">{loaderErrors.complaint}</p>}
        </div>
        <div className="space-y-1">
          <label htmlFor={`${ids}-worm`} className="block text-sm font-semibold">
            {en("cases.wormKey")}
          </label>
          <input
            id={`${ids}-worm`}
            value={wormKey}
            onChange={(event) => setWormKey(event.target.value)}
            autoComplete="off"
            spellCheck={false}
            aria-invalid={loaderErrors.worm !== undefined}
            className={`${inputClass} font-mono`}
          />
          {loaderErrors.worm !== undefined && <p className="text-sm font-semibold text-crimson">{loaderErrors.worm}</p>}
        </div>
        <button type="submit" className="touch-target-aaa rounded-lg bg-navy px-5 text-sm font-semibold text-white">
          {en("cases.load")}
        </button>
      </form>

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <div>
          {loaded !== null && (
            <TiledDLPViewer
              key={`${loaded.complaintId}|${loaded.wormKey}`}
              complaintId={loaded.complaintId}
              wormKey={loaded.wormKey}
              viewerLabel={subject}
            />
          )}
        </div>

        <div className="space-y-6">
          <p role="status" aria-live="polite" className="sr-only">
            {announcement}
          </p>
          <section
            aria-labelledby={`${ids}-room`}
            className={`space-y-3 rounded-xl p-5 motion-safe:transition-colors motion-safe:duration-200 ${
              canReadIHADR && room === "privileged" ? "border-2 border-amber bg-amber-tint" : "border border-hairline bg-surface"
            }`}
          >
            <div className="flex flex-wrap items-center justify-between gap-3">
              <h2 id={`${ids}-room`} ref={roomHeadingRef} tabIndex={-1} data-focus-heading className="text-lg font-bold">
                {canReadIHADR && room === "privileged" ? en("status.privileged") : en("cases.room.case")}
              </h2>
              {canReadIHADR && (
                <button type="button" onClick={() => switchRoom(room === "case" ? "privileged" : "case")} className={secondaryButton}>
                  {room === "case" ? en("cases.room.enter") : en("cases.room.leave")}
                </button>
              )}
            </div>

            {canReadIHADR && room === "privileged" ? (
              <>
                {/* Persistent label: icon + text + amber, never colour alone. */}
                <StatusBadge state="privileged" label={en("status.privileged")} />
                {ihadrError && <p role="alert" className="text-sm font-semibold text-crimson">{ihadrError}</p>}
                {canWriteIHADR && (
                  <form onSubmit={(event) => void submitIHADRNote(event)} noValidate className="space-y-3">
                    <label htmlFor={`${ids}-mediation`} className="block text-sm font-semibold">
                      {en("cases.mediationNote")}
                    </label>
                    <textarea
                      id={`${ids}-mediation`}
                      rows={4}
                      value={mediationNote}
                      onChange={(event) => setMediationNote(event.target.value)}
                      className="w-full rounded-lg border border-amber bg-surface p-3 text-sm"
                    />
                    <div className="grid gap-3 sm:grid-cols-2">
                      <select
                        aria-label="Session outcome"
                        value={ihadrOutcome}
                        onChange={(event) => setIhadrOutcome(event.target.value as "IN_PROGRESS" | "SETTLED" | "IMPASSE")}
                        className={inputClass}
                      >
                        <option value="IN_PROGRESS">IN_PROGRESS</option>
                        <option value="SETTLED">SETTLED</option>
                        <option value="IMPASSE">IMPASSE</option>
                      </select>
                      <input
                        type="text"
                        aria-label="Settlement offer (KES, optional)"
                        placeholder="Settlement offer KES (optional)"
                        value={ihadrOfferKes}
                        onChange={(event) => setIhadrOfferKes(event.target.value)}
                        className={`${inputClass} font-mono`}
                      />
                    </div>
                    <button type="submit" disabled={savingIhadr} className={disabledSave}>
                      {savingIhadr ? "Saving…" : en("cases.saveMediation")}
                    </button>
                  </form>
                )}
                {ihadrNotes.length > 0 && (
                  <ul className="space-y-2 pt-2">
                    {ihadrNotes.map((n) => (
                      <li key={n.note_id} className="rounded-lg border border-amber bg-surface p-3 text-sm space-y-1">
                        <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-ink-2">
                          <span className="font-semibold">{n.session_outcome}</span>
                          <span className="font-mono">{formatEat(n.created_at) ?? n.created_at} EAT</span>
                        </div>
                        <p className="whitespace-pre-wrap">{n.note_text}</p>
                      </li>
                    ))}
                  </ul>
                )}
              </>
            ) : (
              <>
                {!canReadIHADR && (
                  <div className="flex items-center gap-2 rounded-lg border border-hairline bg-canvas p-3 text-sm text-ink-2">
                    <Lock aria-hidden="true" className="h-4 w-4 shrink-0" />
                    <span>Restricted</span>
                  </div>
                )}
                <label htmlFor={`${ids}-case-note`} className="block text-sm font-semibold">
                  {en("cases.caseNote")}
                </label>
                <textarea
                  id={`${ids}-case-note`}
                  rows={5}
                  value={caseNote}
                  onChange={(event) => setCaseNote(event.target.value)}
                  aria-describedby={`${ids}-case-note-info`}
                  className="w-full rounded-lg border border-strong bg-surface p-3 text-sm"
                />
                <button type="button" disabled aria-describedby={`${ids}-case-note-info`} className={disabledSave}>
                  {en("cases.saveCaseNote")}
                </button>
                <p id={`${ids}-case-note-info`} className="text-sm text-ink-2">
                  {en("cases.caseNoteUnavailable")}
                </p>
              </>
            )}
          </section>

          <form onSubmit={(event) => void submitService(event)} noValidate className="space-y-3 rounded-xl border border-hairline bg-surface p-5">
            <h2 className="text-lg font-bold">{en("cases.service.title")}</h2>
            {!SERVICE_RECORDER_ROLES.has(role) && (
              <p className="flex items-start gap-2 text-sm font-semibold">
                <AlertTriangle aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" />
                {en("cases.service.roleNotice")}
              </p>
            )}
            <div className="space-y-1">
              <label htmlFor={`${ids}-served-at`} className="block text-sm font-semibold">
                {en("cases.service.servedAt")}
              </label>
              <input
                id={`${ids}-served-at`}
                type="datetime-local"
                value={servedAtLocal}
                onChange={(event) => setServedAtLocal(event.target.value)}
                className={inputClass}
              />
            </div>
            <div className="space-y-1">
              <label htmlFor={`${ids}-service-method`} className="block text-sm font-semibold">
                {en("cases.service.method")}
              </label>
              <select
                id={`${ids}-service-method`}
                value={serviceMethod}
                onChange={(event) => setServiceMethod(event.target.value as "EMAIL" | "REGISTERED_POST" | "PERSONAL_SERVICE")}
                className={inputClass}
              >
                <option value="EMAIL">{en("cases.service.methodEmail")}</option>
                <option value="REGISTERED_POST">{en("cases.service.methodPost")}</option>
                <option value="PERSONAL_SERVICE">{en("cases.service.methodPersonal")}</option>
              </select>
            </div>
            <div className="space-y-1">
              <label htmlFor={`${ids}-proof-ref`} className="block text-sm font-semibold">
                {en("cases.service.proofRef")}
              </label>
              <input
                id={`${ids}-proof-ref`}
                value={proofRef}
                onChange={(event) => setProofRef(event.target.value)}
                maxLength={256}
                autoComplete="off"
                className={inputClass}
              />
            </div>
            <label htmlFor={`${ids}-service-confirm`} className="flex min-h-12 items-start gap-3 text-sm font-semibold">
              <input
                id={`${ids}-service-confirm`}
                type="checkbox"
                checked={serviceConfirmed}
                onChange={(event) => setServiceConfirmed(event.target.checked)}
                className="mt-1 h-5 w-5 shrink-0 accent-navy"
              />
              <span>{en("cases.service.confirm")}</span>
            </label>
            <button
              type="submit"
              disabled={recordingService}
              className="touch-target-aaa rounded-lg bg-navy px-5 text-sm font-semibold text-white disabled:opacity-60"
            >
              {recordingService ? en("cases.service.submitting") : en("cases.service.submit")}
            </button>
            <div aria-live="polite" className="space-y-2">
              {serviceError !== null && <p className="text-sm font-semibold text-crimson">{serviceError}</p>}
              {serviceRecordedDue !== null && (
                <StatusBadge state="valid" label={en("cases.service.recorded", { due: serviceRecordedDue })} />
              )}
            </div>
          </form>

          <form onSubmit={(event) => void sendDecision(event)} noValidate className="space-y-3 rounded-xl border border-hairline bg-surface p-5">
            <h2 className="text-lg font-bold">{en("cases.supervisor.title")}</h2>
            {acr === "mfa" ? (
              <StatusBadge state="valid" label={en("cases.supervisor.mfaOk")} />
            ) : (
              <p className="flex items-start gap-2 text-sm font-semibold">
                <AlertTriangle aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" />
                {en("cases.supervisor.mfaMissing", { acr: acr ?? "none" })}
              </p>
            )}
            {!APPROVER_ROLES.has(role) && (
              <p className="flex items-start gap-2 text-sm font-semibold">
                <AlertTriangle aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" />
                {en("cases.supervisor.roleMissing", { role })}
              </p>
            )}
            <div className="space-y-1">
              <label htmlFor={`${ids}-recommendation`} className="block text-sm font-semibold">
                {en("cases.supervisor.recommendation")}
              </label>
              <input
                id={`${ids}-recommendation`}
                value={recommendationId}
                onChange={(event) => setRecommendationId(event.target.value)}
                autoComplete="off"
                spellCheck={false}
                className={`${inputClass} font-mono`}
              />
            </div>
            <fieldset className="space-y-2">
              <legend className="text-sm font-semibold">{en("cases.supervisor.decision")}</legend>
              {[
                { value: true, label: en("cases.supervisor.approve") },
                { value: false, label: en("cases.supervisor.reject") },
              ].map((option) => (
                <label key={String(option.value)} className="flex min-h-12 items-center gap-3 text-sm">
                  <input
                    type="radio"
                    name={`${ids}-decision`}
                    checked={approved === option.value}
                    onChange={() => setApproved(option.value)}
                    className="h-5 w-5 accent-navy"
                  />
                  {option.label}
                </label>
              ))}
            </fieldset>
            <div className="space-y-1">
              <label htmlFor={`${ids}-review`} className="block text-sm font-semibold">
                {en("cases.supervisor.notes")}
              </label>
              <textarea
                id={`${ids}-review`}
                rows={3}
                value={reviewNotes}
                onChange={(event) => setReviewNotes(event.target.value)}
                className="w-full rounded-lg border border-strong bg-surface p-3 text-sm"
              />
            </div>
            <button
              type="submit"
              disabled={sendingDecision}
              className="touch-target-aaa rounded-lg bg-navy px-5 text-sm font-semibold text-white disabled:opacity-60"
            >
              {sendingDecision ? en("cases.supervisor.sending") : en("cases.supervisor.send")}
            </button>
            <div aria-live="polite" className="space-y-2">
              {decisionError !== null && <p className="text-sm font-semibold text-crimson">{decisionError}</p>}
              {batchResult !== null &&
                (batchResult.ok ? (
                  <>
                    <p className="text-sm">
                      {en("cases.supervisor.result", { dispatched: batchResult.dispatched, failed: batchResult.failed })}
                    </p>
                    {batchResult.items.map((item) => (
                      <StatusBadge
                        key={item.id}
                        state={item.ok ? "valid" : "invalid"}
                        label={item.ok ? en("cases.supervisor.itemOk") : en("cases.supervisor.itemFailed", { error: item.error })}
                      />
                    ))}
                  </>
                ) : (
                  <StatusBadge state="invalid" label={batchResult.message} />
                ))}
            </div>
          </form>
        </div>
      </div>
    </div>
  );
}
