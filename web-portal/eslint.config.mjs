import nextVitals from "eslint-config-next/core-web-vitals";
import nextTs from "eslint-config-next/typescript";

/*
 * Boundary rule: the public zone must never import staff, demo or offline code. This is the
 * machine-checked version of the two-zone split — a violation fails `npm run lint`.
 */
const PUBLIC_BOUNDARY_FILES = [
  "src/app/layout.tsx",
  "src/app/page.tsx",
  "src/app/(public)/**/*.ts",
  "src/app/(public)/**/*.tsx",
  "src/components/PublicShell.tsx",
  "src/components/LanguageSwitcher.tsx",
];

const FORBIDDEN_IN_PUBLIC = {
  group: [
    "**/offline-queue",
    "**/demo-session",
    "**/idb",
    "**/StaffTokenBar",
    "**/AgencySimulatorDrawer",
    "**/DynamicIslandSync",
    "**/WorkstationShell",
    "**/WorkstationUtilityStrip",
  ],
  message:
    "Staff, demo and offline modules must not reach a public route. Load them from the workstation zone only (see src/components/WorkstationUtilityStrip.tsx).",
};

const eslintConfig = [
  ...nextVitals,
  ...nextTs,
  {
    files: PUBLIC_BOUNDARY_FILES,
    rules: {
      "no-restricted-imports": ["error", { patterns: [FORBIDDEN_IN_PUBLIC] }],
    },
  },
];

export default eslintConfig;
