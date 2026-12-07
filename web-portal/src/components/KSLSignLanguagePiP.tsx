"use client";

import { useEffect, useId, useRef, useState, useSyncExternalStore, type KeyboardEvent } from "react";
import { Hand, X } from "lucide-react";
import { getLanguage, getServerLanguage, subscribeLanguage, translator, type StringKey } from "../lib/i18n";

const STEP_TEXT: Record<number, StringKey> = {
  1: "ksl.step1",
  2: "ksl.step2",
  3: "ksl.step3",
  4: "ksl.step4",
};

/**
 * Kenyan Sign Language help panel (Art. 54). A non-modal floating panel that follows the wizard
 * step. No KSL videos or live interpreter exist yet, so it says so plainly instead of inventing
 * sign glosses.
 */
export function KSLSignLanguagePiP({ currentStep }: { currentStep: number }) {
  const t = translator(useSyncExternalStore(subscribeLanguage, getLanguage, getServerLanguage));
  const [open, setOpen] = useState(false);
  const toggleRef = useRef<HTMLButtonElement>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const panelId = useId();
  const wasOpen = useRef(false);

  useEffect(() => {
    if (open) headingRef.current?.focus();
    else if (wasOpen.current) toggleRef.current?.focus();
    wasOpen.current = open;
  }, [open]);

  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key === "Escape") {
      event.stopPropagation();
      setOpen(false);
    }
  };

  return (
    <>
      <button
        ref={toggleRef}
        type="button"
        onClick={() => setOpen((value) => !value)}
        aria-expanded={open}
        aria-controls={panelId}
        className="touch-target-aaa inline-flex items-center gap-2 rounded-lg border border-strong bg-surface px-4 text-base font-semibold text-ink"
      >
        <Hand aria-hidden="true" className="h-5 w-5" />
        {t("ksl.open")}
      </button>

      {open && (
        <aside
          id={panelId}
          aria-labelledby={`${panelId}-title`}
          onKeyDown={onKeyDown}
          className="fixed bottom-4 right-4 z-40 w-[min(22rem,calc(100vw-2rem))] space-y-3 rounded-xl border-2 border-navy bg-surface p-4 shadow-lg"
        >
          <div className="flex items-start justify-between gap-2">
            <h2 id={`${panelId}-title`} ref={headingRef} tabIndex={-1} data-focus-heading className="text-base font-bold">
              {t("ksl.title")}
            </h2>
            <button
              type="button"
              onClick={() => setOpen(false)}
              aria-label={t("ksl.close")}
              className="touch-target-aaa inline-flex items-center justify-center rounded-lg border border-strong"
            >
              <X aria-hidden="true" className="h-5 w-5" />
            </button>
          </div>
          <p className="text-base">{t(STEP_TEXT[currentStep] ?? "ksl.step1")}</p>
          <p className="text-base text-ink-2">{t("ksl.videoPending")}</p>
          <p className="text-base text-ink-2">{t("ksl.interpreter")}</p>
        </aside>
      )}
    </>
  );
}
