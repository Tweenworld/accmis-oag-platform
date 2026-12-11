"use client";

/*
 * Demo-only utility strip for the workstation: the agency simulator, loaded lazily from inside
 * this client component so no public route ever pulls it in. Closed by default. When demo mode is
 * off the strip renders nothing at all.
 */

import dynamic from "next/dynamic";
import { useLanguageChoice } from "../lib/language-preference";
import { translate } from "../lib/i18n";
import { DEMO_MODE } from "../lib/runtime-flags";

const AgencySimulatorDrawer = dynamic(
  () => import("./AgencySimulatorDrawer").then((module) => module.AgencySimulatorDrawer),
  { ssr: false, loading: () => null },
);

export function WorkstationUtilityStrip() {
  const lang = useLanguageChoice();
  if (!DEMO_MODE) return null;

  return (
    <details className="border-b border-hairline bg-elevated" data-print-hide>
      <summary className="mx-auto flex min-h-12 max-w-7xl cursor-pointer list-none items-center px-4 text-sm font-semibold text-navy sm:px-6">
        {translate(lang, "shell.demoTools")}
      </summary>
      <div className="mx-auto max-w-7xl space-y-3 px-4 pb-4 sm:px-6">
        <p className="text-sm text-ink-2">{translate(lang, "shell.demoToolsNote")}</p>
        <AgencySimulatorDrawer />
      </div>
    </details>
  );
}
