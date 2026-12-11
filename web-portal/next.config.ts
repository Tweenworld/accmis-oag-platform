import type { NextConfig } from "next";

/**
 * Demo surfaces (persona switcher, seeded certificates) must never ship on a production
 * deployment. Next.js loads this module for both `next build` and `next start`, so throwing
 * here refuses to build or boot the portal instead of leaking demo behaviour to citizens.
 *
 * Only the literal values true/1/yes/on count; anything else is disabled, so an operator
 * typo cannot enable a demo surface silently.
 */
function truthy(raw: string | undefined): boolean {
  const value = (raw ?? "").trim().toLowerCase();
  return value === "true" || value === "1" || value === "yes" || value === "on";
}

const DEMO_FLAG_ENV_VARS = ["DEMO_MODE", "NEXT_PUBLIC_DEMO_MODE", "DEMO_PERSONAS"] as const;

if ((process.env.ENV ?? "").trim().toLowerCase() === "production") {
  const offending = DEMO_FLAG_ENV_VARS.filter((name) => truthy(process.env[name]));
  if (offending.length > 0) {
    throw new Error(
      `Refusing to start web-portal with ENV=production while demo flags are enabled: ${offending.join(", ")}.`,
    );
  }
}

const nextConfig: NextConfig = {
  // `next dev` otherwise writes a generated web-portal/AGENTS.md that competes with the repo's
  // sovereign charter at ../AGENTS.md.
  agentRules: false,
  output: "standalone",
  poweredByHeader: false,
  reactStrictMode: true,
  images: {
    unoptimized: true,
  },
};

export default nextConfig;
