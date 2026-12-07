"use client";

import { useCallback, useEffect, useId, useRef, useState, useSyncExternalStore, type FormEvent, type KeyboardEvent } from "react";
import dynamic from "next/dynamic";
import { AlertTriangle, Flag, Printer } from "lucide-react";
import { api, callApi, describeFailure, intakeResponseSchema } from "../../../lib/api-client";
import {
  getServerStaffSession,
  getStaffSession,
  getStaffToken,
  readTokenClaims,
  subscribeStaffSession,
} from "../../../lib/access-token";
import { KENYA_COUNTIES, LANGS, OFFICE_REGIONS, en, formatEat, type Lang } from "../../../lib/i18n";
import { useIdleClear } from "../../../lib/idle-clear";
import { enqueueWalkIn, subscribeSyncReceipts } from "../../../lib/offline-queue";
import { StatusBadge } from "../../../components/StatusBadge";
import { DynamicIslandSync } from "../../../components/DynamicIslandSync";

const QRCodeSVG = dynamic(() => import("qrcode.react").then((module) => module.QRCodeSVG), { ssr: false });

// ------------------------------------------------------------------ remembered office (the one storage exception)
// Only the regional office id is stored: it identifies the terminal's location, not a person.
const OFFICE_STORAGE_KEY = "accmis.counter.officeRegionId";
const OFFICE_EVENT = "accmis-office-change";
const DEFAULT_OFFICE = "NAIROBI_HQ";

function subscribeOffice(callback: () => void): () => void {
  window.addEventListener("storage", callback);
  window.addEventListener(OFFICE_EVENT, callback);
  return () => {
    window.removeEventListener("storage", callback);
    window.removeEventListener(OFFICE_EVENT, callback);
  };
}

function readOffice(): string {
  try {
    const stored = window.localStorage.getItem(OFFICE_STORAGE_KEY);
    return OFFICE_REGIONS.some((office) => office.id === stored) && stored !== null ? stored : DEFAULT_OFFICE;
  } catch {
    return DEFAULT_OFFICE; // storage blocked: fall back without failing the form
  }
}

function writeOffice(id: string): void {
  try {
    window.localStorage.setItem(OFFICE_STORAGE_KEY, id);
  } catch {
    // Not remembered on this terminal; the selection still applies to this page.
  }
  window.dispatchEvent(new Event(OFFICE_EVENT));
}

// ------------------------------------------------------------------ page
type LastRecord =
  | { kind: "server"; id: string; time: string; flagged: boolean }
  | { kind: "queued"; tempId: string; key: string; time: string; flagged: boolean };

type Notice = { tone: "error" | "info"; text: string } | null;

function nowEat(): string {
  return formatEat(Date.now()) ?? "";
}

export default function CounterTriagePage() {
  const ids = useId();
  const session = useSyncExternalStore(subscribeStaffSession, getStaffSession, getServerStaffSession);
  const office = useSyncExternalStore(subscribeOffice, readOffice, () => DEFAULT_OFFICE);
  const [countyCode, setCountyCode] = useState("");
  const [language, setLanguageChoice] = useState<Lang>("en");
  const [narrative, setNarrative] = useState("");
  const [fieldErrors, setFieldErrors] = useState<{ county?: string; narrative?: string }>({});
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<Notice>(null);
  const [last, setLast] = useState<LastRecord | null>(null);

  const headingRef = useRef<HTMLHeadingElement>(null);
  const countyRef = useRef<HTMLSelectElement>(null);
  const narrativeRef = useRef<HTMLTextAreaElement>(null);
  const formRef = useRef<HTMLFormElement>(null);
  const savingRef = useRef(false); // synchronous guard: a double Enter cannot start two saves
  const keyRef = useRef<string | null>(null); // one idempotency key per record, reused on retry

  const clearRecord = useCallback(() => {
    setCountyCode("");
    setNarrative("");
    setFieldErrors({});
    setNotice(null);
    setLast(null);
    keyRef.current = null;
  }, []);
  const idle = useIdleClear(clearRecord, countyCode !== "" || narrative !== "" || last !== null);

  useEffect(() => {
    headingRef.current?.focus();
  }, []);

  // When a queued record syncs, replace its temporary id with the server-issued one.
  useEffect(
    () =>
      subscribeSyncReceipts((receipt) => {
        setLast((current) =>
          current?.kind === "queued" && current.key === receipt.idempotencyKey
            ? { kind: "server", id: receipt.helpFormId, time: formatEat(receipt.syncedAtIso) ?? "", flagged: current.flagged }
            : current,
        );
      }),
    [],
  );

  const finishRecord = (record: LastRecord, message: Notice) => {
    setLast(record);
    setNotice(message);
    setCountyCode("");
    setNarrative("");
    keyRef.current = null;
    window.requestAnimationFrame(() => countyRef.current?.focus());
  };

  const queueRecord = async (intake: Parameters<typeof enqueueWalkIn>[0], key: string, extra: string | null) => {
    try {
      await enqueueWalkIn(intake, key); // resolves only after IndexedDB commits
      const text = [en("triage.savedOffline"), extra].filter(Boolean).join(" ");
      finishRecord({ kind: "queued", tempId: `PENDING-${key.slice(0, 8).toUpperCase()}`, key, time: nowEat(), flagged: false }, { tone: "info", text });
    } catch (err) {
      const detail = err instanceof Error && err.name !== "" ? err.name : "storage unavailable";
      setNotice({ tone: "error", text: en("triage.saveFailed", { detail }) });
    }
  };

  const submit = async (event?: FormEvent<HTMLFormElement>) => {
    event?.preventDefault();
    if (savingRef.current) return;
    const errors: { county?: string; narrative?: string } = {};
    if (countyCode === "") errors.county = en("triage.errors.county");
    if (narrative.trim() === "") errors.narrative = en("triage.errors.narrative");
    setFieldErrors(errors);
    if (errors.county !== undefined) return countyRef.current?.focus();
    if (errors.narrative !== undefined) return narrativeRef.current?.focus();

    savingRef.current = true;
    setSaving(true);
    setNotice(null);
    const key = (keyRef.current ??= crypto.randomUUID());
    const intake = {
      intake_channel: "WALK_IN",
      office_region_id: office,
      county_code: Number.parseInt(countyCode, 10),
      narrative_text: narrative.trim(),
      narrative_language: language,
    };
    try {
      const token = getStaffToken();
      const hash = token === null ? null : (readTokenClaims(token)?.complainantIdHash ?? null);
      if (!navigator.onLine || token === null) {
        await queueRecord(intake, key, token === null ? en("triage.noToken") : null);
        return;
      }
      if (hash === null) {
        await queueRecord(intake, key, en("triage.identityNote"));
        return;
      }
      const result = await callApi(
        () =>
          api.POST("/api/v1/complaints/intake", {
            body: { ...intake, complainant_id_hash: hash },
            headers: { "X-Idempotency-Key": key },
          }),
        intakeResponseSchema,
      );
      if (result.ok) {
        if (result.data.help_form_id === "") {
          setNotice({ tone: "error", text: en("triage.crisis", { message: result.data.emergency_message ?? "" }) });
          return;
        }
        const date = result.response.headers.get("date");
        finishRecord(
          { kind: "server", id: result.data.help_form_id, time: (date === null ? null : formatEat(date)) ?? nowEat(), flagged: false },
          null,
        );
        return;
      }
      const failure = result.failure;
      const transient =
        failure.kind === "network" || (failure.kind === "http" && [408, 429, 502, 503, 504].includes(failure.status));
      if (transient) {
        await queueRecord(intake, key, null);
        return;
      }
      setNotice({ tone: "error", text: en("triage.serverRejected", { detail: describeFailure(failure) }) });
    } finally {
      savingRef.current = false;
      setSaving(false);
    }
  };

  // Enter registers; Shift+Enter inserts a new line in the summary.
  const onNarrativeKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault();
      formRef.current?.requestSubmit();
    }
  };

  const selectClass = "min-h-12 w-full rounded-lg border border-strong bg-surface px-3 text-base";
  const stickerId = last === null ? null : last.kind === "server" ? last.id : last.tempId;

  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <header className="space-y-1 border-b border-hairline pb-4" data-print-hide>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="space-y-1">
            <h1 ref={headingRef} tabIndex={-1} data-focus-heading className="text-3xl font-bold">
              {en("triage.title")}
            </h1>
            <p className="text-base text-ink-2">{en("triage.subtitle")}</p>
          </div>
          <DynamicIslandSync />
        </div>
      </header>

      {(idle.secondsLeft !== null || idle.cleared) && (
        <div className="space-y-2 rounded-lg border-2 border-navy bg-surface p-4" data-print-hide>
          {idle.secondsLeft !== null ? (
            <>
              <p role="alert" className="sr-only">
                {en("idle.warning", { seconds: 60 })}
              </p>
              <p aria-hidden="true" className="text-base font-semibold">
                {en("idle.warning", { seconds: idle.secondsLeft })}
              </p>
            </>
          ) : (
            <p role="status" className="text-base font-semibold">
              {en("idle.cleared")}
            </p>
          )}
          <button
            type="button"
            onClick={idle.stayActive}
            className="touch-target-aaa rounded-lg border border-strong bg-surface px-4 text-base font-semibold"
          >
            {en("idle.stay")}
          </button>
        </div>
      )}

      {session === null && <p className="text-base text-ink-2" data-print-hide>{en("triage.noToken")}</p>}

      <form ref={formRef} onSubmit={(event) => void submit(event)} noValidate className="space-y-4 rounded-xl border border-hairline bg-surface p-6" data-print-hide>
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="space-y-1">
            <label htmlFor={`${ids}-office`} className="block text-base font-semibold">
              {en("triage.office")}
            </label>
            <select id={`${ids}-office`} value={office} onChange={(event) => writeOffice(event.target.value)} className={selectClass}>
              {OFFICE_REGIONS.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name}
                </option>
              ))}
            </select>
            <p className="text-sm text-ink-2">{en("triage.officeNote")}</p>
          </div>
          <div className="space-y-1">
            <label htmlFor={`${ids}-county`} className="block text-base font-semibold">
              {en("triage.county")}
            </label>
            <select
              id={`${ids}-county`}
              ref={countyRef}
              value={countyCode}
              onChange={(event) => setCountyCode(event.target.value)}
              aria-invalid={fieldErrors.county !== undefined}
              aria-describedby={fieldErrors.county !== undefined ? `${ids}-county-error` : undefined}
              className={selectClass}
            >
              <option value="">{en("triage.countyPlaceholder")}</option>
              {KENYA_COUNTIES.map((county) => (
                <option key={county.code} value={String(county.code)}>
                  {county.name}
                </option>
              ))}
            </select>
            {fieldErrors.county !== undefined && (
              <p id={`${ids}-county-error`} className="text-base font-semibold text-crimson">
                {fieldErrors.county}
              </p>
            )}
          </div>
          <div className="space-y-1">
            <label htmlFor={`${ids}-language`} className="block text-base font-semibold">
              {en("triage.language")}
            </label>
            <select
              id={`${ids}-language`}
              value={language}
              onChange={(event) => setLanguageChoice(LANGS.find((item) => item === event.target.value) ?? "en")}
              className={selectClass}
            >
              {LANGS.map((item) => (
                <option key={item} value={item}>
                  {en(`lang.${item}`)}
                </option>
              ))}
            </select>
          </div>
        </div>
        <div className="space-y-1">
          <label htmlFor={`${ids}-narrative`} className="block text-base font-semibold">
            {en("triage.narrative")}
          </label>
          <p id={`${ids}-narrative-hint`} className="text-sm text-ink-2">
            {en("triage.narrativeHint")}
          </p>
          <textarea
            id={`${ids}-narrative`}
            ref={narrativeRef}
            rows={3}
            value={narrative}
            onChange={(event) => setNarrative(event.target.value)}
            onKeyDown={onNarrativeKeyDown}
            aria-invalid={fieldErrors.narrative !== undefined}
            aria-describedby={`${ids}-narrative-hint${fieldErrors.narrative !== undefined ? ` ${ids}-narrative-error` : ""}`}
            className="w-full rounded-lg border border-strong bg-surface p-3 text-base"
          />
          {fieldErrors.narrative !== undefined && (
            <p id={`${ids}-narrative-error`} className="text-base font-semibold text-crimson">
              {fieldErrors.narrative}
            </p>
          )}
        </div>
        <button
          type="submit"
          disabled={saving}
          aria-disabled={saving}
          className="touch-target-aaa rounded-lg bg-navy px-5 text-base font-semibold text-white disabled:opacity-60"
        >
          {saving ? en("triage.saving") : en("triage.submit")}
        </button>
        <div aria-live="polite">
          {notice !== null && (
            <p
              className={`flex items-start gap-2 rounded-lg p-3 text-base font-semibold ${
                notice.tone === "error" ? "border-2 border-crimson bg-crimson-tint text-crimson" : "border border-strong bg-elevated"
              }`}
            >
              {notice.tone === "error" && <AlertTriangle aria-hidden="true" className="mt-0.5 h-5 w-5 shrink-0" />}
              <span>{notice.text}</span>
            </p>
          )}
        </div>
      </form>

      {last !== null && stickerId !== null && (
        <section aria-labelledby={`${ids}-last`} className="space-y-4 rounded-xl border-2 border-strong bg-surface p-5">
          <div className="flex flex-wrap items-center justify-between gap-3" data-print-hide>
            <h2 id={`${ids}-last`} className="text-xl font-bold">
              {en("triage.lastTitle")}
            </h2>
            {last.kind === "server" ? (
              <StatusBadge state="online" label={en("triage.lastServer", { id: last.id, time: last.time })} />
            ) : (
              <StatusBadge state="offline" label={en("triage.lastQueued", { time: last.time })} />
            )}
          </div>

          {/* Folder sticker: the only thing printed (Ctrl+P or the button) while it is shown. */}
          <div data-print-region className="flex flex-wrap items-center gap-4 rounded-lg border border-hairline p-4">
            <QRCodeSVG value={stickerId} size={96} />
            <div className="space-y-1">
              <p className="text-sm font-semibold">{en("triage.sticker")}</p>
              <p className="break-all font-mono text-lg font-bold">{stickerId}</p>
              <p className="text-sm font-semibold">
                {last.kind === "server" ? en("triage.stickerServer") : en("triage.stickerPending")}
              </p>
            </div>
          </div>

          {last.kind === "queued" && <p className="text-base" data-print-hide>{en("triage.reprintAfterSync")}</p>}

          <div className="flex flex-wrap gap-3" data-print-hide>
            <button
              type="button"
              onClick={() => window.print()}
              className="touch-target-aaa inline-flex items-center gap-2 rounded-lg border border-strong bg-surface px-4 text-base font-semibold"
            >
              <Printer aria-hidden="true" className="h-5 w-5" />
              {en("triage.printSticker")}
            </button>
            <button
              type="button"
              aria-pressed={last.flagged}
              onClick={() => setLast((current) => (current === null ? current : { ...current, flagged: !current.flagged }))}
              className="touch-target-aaa inline-flex items-center gap-2 rounded-lg border border-strong bg-surface px-4 text-base font-semibold"
            >
              <Flag aria-hidden="true" className="h-5 w-5" />
              {en("triage.flag")}
            </button>
          </div>
          {last.flagged && <p className="text-base" data-print-hide>{en("triage.flagged")}</p>}
        </section>
      )}
    </div>
  );
}
