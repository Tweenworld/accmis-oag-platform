import type { MetadataRoute } from "next";

/*
 * Crawler policy.
 *
 * Demo deployments must never be indexed: every record is synthetic and the sign-in page is a
 * demonstration. Production keeps the citizen pages discoverable but blocks the staff workstations,
 * the API and the sign-in page.
 *
 * This route is rendered per request (`dynamic`). `robots.txt` used to be prerendered at build
 * time, which froze the production policy into a demo image because the build container does not
 * carry the runtime `DEMO_MODE` value. Rendering at request time makes the file follow the
 * environment that is actually serving it, matching the `X-Robots-Tag` header set by src/proxy.ts.
 */

export const dynamic = "force-dynamic";

function demoDeployment(): boolean {
  return process.env.DEMO_MODE === "true" || process.env.NEXT_PUBLIC_DEMO_MODE === "true";
}

export default function robots(): MetadataRoute.Robots {
  if (demoDeployment()) {
    return { rules: [{ userAgent: "*", disallow: "/" }] };
  }
  return {
    rules: [
      {
        userAgent: "*",
        allow: ["/", "/intake", "/verify", "/track", "/scorecard"],
        disallow: ["/triage", "/reply", "/cases", "/sign-in", "/api/"],
      },
    ],
  };
}
