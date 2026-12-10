#!/usr/bin/env node
/*
 * Public-bundle isolation gate.
 *
 * Staff, offline and demo code must never be shipped to a citizen route. This fetches the running
 * portal's public pages, extracts every script chunk they reference, downloads each chunk and
 * fails if a staff-only marker appears. It then checks /sign-in as a positive control so a broken
 * extractor cannot pass the gate by finding no chunks at all.
 *
 * Usage: npm run check:bundles            (PORTAL_URL=http://host:port to override)
 */
const BASE = (process.env.PORTAL_URL ?? "http://localhost:3000").replace(/\/+$/, "");
const PUBLIC_ROUTES = ["/", "/intake", "/verify", "/track"];
const CONTROL_ROUTE = "/sign-in";

// Markers that exist only in workstation/offline/demo modules.
const FORBIDDEN = ["accmis-regional-offline-v1", "accmis-offline-walkin-flush", "DEMO ONLY"];
const CONTROL_MARKER = "DEMO ONLY";

function scriptUrls(html) {
  const urls = new Set();
  for (const match of html.matchAll(/<script[^>]+src="([^"]+)"/g)) {
    const src = match[1];
    if (src.startsWith("/_next/")) urls.add(src);
  }
  // App Router also streams chunk references inside inline flight data.
  for (const match of html.matchAll(/"(\/_next\/static\/[^"\\]+\.js)"/g)) {
    urls.add(match[1]);
  }
  return [...urls];
}

async function fetchChunks(route) {
  const page = await fetch(`${BASE}${route}`, { redirect: "manual" });
  if (page.status !== 200) throw new Error(`${route} returned ${page.status}`);
  const html = await page.text();
  const urls = scriptUrls(html);
  if (urls.length === 0) throw new Error(`${route} referenced no script chunks`);
  const chunks = await Promise.all(
    urls.map(async (url) => {
      const response = await fetch(`${BASE}${url}`);
      if (!response.ok) throw new Error(`${url} returned ${response.status}`);
      return { url, body: await response.text() };
    }),
  );
  return chunks;
}

let failures = 0;
for (const route of PUBLIC_ROUTES) {
  const chunks = await fetchChunks(route);
  const leaks = [];
  for (const chunk of chunks) {
    for (const marker of FORBIDDEN) {
      if (chunk.body.includes(marker)) leaks.push(`${marker} in ${chunk.url}`);
    }
  }
  if (leaks.length > 0) {
    failures += 1;
    console.log(`${route.padEnd(10)} FAIL  ${leaks.join(", ")}`);
  } else {
    console.log(`${route.padEnd(10)} PASS  ${chunks.length} chunks, no staff/offline/demo markers`);
  }
}

// Positive control: the demo sign-in page does carry the demo marker, so the search works.
const control = await fetchChunks(CONTROL_ROUTE);
const controlHit = control.some((chunk) => chunk.body.includes(CONTROL_MARKER));
console.log(`${CONTROL_ROUTE.padEnd(10)} ${controlHit ? "PASS" : "FAIL"}  positive control "${CONTROL_MARKER}" ${controlHit ? "found" : "missing"}`);
if (!controlHit) failures += 1;

if (failures > 0) {
  console.error(`\n${failures} route(s) failed the bundle isolation check.`);
  process.exit(1);
}
console.log("\nAll public routes are free of staff, offline and demo bundle markers.");
