"use client";

import { useRef, useState } from "react";
import { Radio, X } from "lucide-react";
import { en, formatEat, type StringKey } from "../lib/i18n";
import { DEMO_MODE } from "../lib/runtime-flags";
import { StatusBadge } from "./StatusBadge";

const EVENTS: readonly { id: string; label: StringKey }[] = [
  { id: "DT_SUSPENSION_ORDER", label: "sim.event.dt" },
  { id: "HC_S62_STAY_ORDER", label: "sim.event.stay" },
  { id: "ECITIZEN_FEE_WAIVER", label: "sim.event.waiver" },
];

/**
 * Demo-only agency simulator. Renders nothing unless NEXT_PUBLIC_DEMO_MODE === "true", always shows
 * "SIMULATED", and never sends a request: core-go exposes no simulator endpoint, so events are only
 * logged on this screen.
 */
export function AgencySimulatorDrawer() {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const [log, setLog] = useState<string[]>([]);

  if (!DEMO_MODE) return null;

  return (
    <>
      <button
        type="button"
        onClick={() => dialogRef.current?.showModal()}
        className="touch-target-aaa inline-flex items-center gap-2 rounded-lg border border-strong bg-surface px-3 text-sm font-semibold text-ink"
      >
        <Radio aria-hidden="true" className="h-4 w-4" />
        {en("sim.open")}
        <span className="rounded border border-strong px-1.5 text-sm">{en("status.simulated")}</span>
      </button>

      {/* Native modal dialog: focus is trapped, Escape closes, focus returns to the opener. */}
      <dialog
        ref={dialogRef}
        aria-labelledby="sim-title"
        className="m-0 ml-auto h-full max-h-none w-full max-w-md bg-canvas p-0 text-ink backdrop:bg-black/40"
      >
        <div className="flex h-full flex-col gap-4 p-6">
          <div className="flex items-start justify-between gap-3 border-b border-hairline pb-3">
            <div className="space-y-2">
              <StatusBadge state="pending" label={en("status.simulated")} />
              <h2 id="sim-title" className="text-lg font-bold">
                {en("sim.title")}
              </h2>
            </div>
            <button
              type="button"
              onClick={() => dialogRef.current?.close()}
              aria-label={en("common.close")}
              className="touch-target-aaa inline-flex items-center justify-center rounded-lg border border-strong"
            >
              <X aria-hidden="true" className="h-5 w-5" />
            </button>
          </div>
          <p className="text-base text-ink-2">{en("sim.explain")}</p>
          <ul className="space-y-3">
            {EVENTS.map((event) => (
              <li key={event.id} className="rounded-xl border border-hairline bg-surface p-4">
                <p className="text-base font-semibold">{en(event.label)}</p>
                <button
                  type="button"
                  onClick={() =>
                    setLog((prev) => [
                      en("sim.logged", { event: en(event.label), time: formatEat(Date.now()) ?? "" }),
                      ...prev,
                    ])
                  }
                  className="touch-target-aaa mt-3 rounded-lg bg-navy px-4 text-sm font-semibold text-white"
                >
                  {en("sim.trigger")}
                </button>
              </li>
            ))}
          </ul>
          <ol aria-live="polite" className="space-y-2 overflow-y-auto text-sm text-ink-2">
            {log.map((entry, index) => (
              <li key={`${log.length - index}`}>{entry}</li>
            ))}
          </ol>
        </div>
      </dialog>
    </>
  );
}
