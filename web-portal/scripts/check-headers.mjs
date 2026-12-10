#!/usr/bin/env node
/*
 * Security-header gate for a running portal.
 *
 * Routes are discovered from the filesystem (src/app/** /page.tsx, route-group folders such as
 * "(public)" stripped), so a newly added page can never be forgotten. Each route, plus one unknown
 * path that must render the 404 page, is requested from PORTAL_URL (default http://localhost:3000).
 * Exits 1 if any required header is missing or Cache-Control lacks no-store.
 *
 * Usage: npm run check:headers            (PORTAL_URL=http://host:port to override)
 */
import { readdir } from "node:fs/promises";
import { join, relative, sep } from "node:path";
import { fileURLToPath } from "node:url";

const APP_DIR = fileURLToPath(new URL("../src/app/", import.meta.url));
const BASE = (process.env.PORTAL_URL ?? "http://localhost:3000").replace(/\/+$/, "");

const REQUIRED = {
  "cache-control": (v) => ["no-store", "no-cache", "must-revalidate", "private"].every((d) => v.includes(d)),
  pragma: (v) => v === "no-cache",
  expires: (v) => v === "0",
  "x-content-type-options": (v) => v === "nosniff",
  "x-frame-options": (v) => v === "DENY",
  "referrer-policy": (v) => v === "strict-origin-when-cross-origin",
  "permissions-policy": (v) => v === "camera=(self), microphone=(self), geolocation=(), payment=()",
  "content-security-policy": (v) => v.includes("frame-ancestors 'none'") && v.includes("object-src 'none'"),
  "x-request-id": (v) => /^[A-Za-z0-9._:-]{8,128}$/.test(v),
};

async function findPages(dir) {
  const out = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) out.push(...(await findPages(full)));
    else if (entry.name === "page.tsx" || entry.name === "page.ts" || entry.name === "page.jsx" || entry.name === "page.js") out.push(full);
  }
  return out;
}

function toRoute(file) {
  const segments = relative(APP_DIR, file).split(sep).slice(0, -1);
  const visible = segments.filter((s) => !(s.startsWith("(") && s.endsWith(")")) && !s.startsWith("@"));
  if (visible.some((s) => s.startsWith("["))) return null; // dynamic segment: needs a sample value
  return `/${visible.join("/")}`;
}

const pages = await findPages(APP_DIR);
const routes = [...new Set(pages.map(toRoute))].sort();
const skipped = routes.filter((r) => r === null).length;
const targets = routes.filter((r) => r !== null).map((path) => ({ path, expect: "page" }));
// Route handlers are not pages, so they are listed explicitly. `/api/auth/session` is the one the
// shell calls on every load; it must carry the same boundary headers as a page.
targets.push({ path: "/api/auth/session", expect: "page" });
targets.push({ path: `/__header-check-unknown-${Date.now()}`, expect: "404" });

const REQUIRE_ROBOTS_NOINDEX = process.env.REQUIRE_ROBOTS_NOINDEX === "true";

const rows = [];
let failed = false;
for (const { path, expect } of targets) {
  let res;
  try {
    res = await fetch(`${BASE}${path}`, { redirect: "manual" });
  } catch (err) {
    rows.push({ path, status: "ERR", result: `FAIL unreachable (${err.cause?.code ?? err.message})` });
    failed = true;
    continue;
  }
  await res.arrayBuffer();
  const problems = [];
  if (expect === "404" && res.status !== 404) problems.push(`status ${res.status}, want 404`);
  if (expect === "page" && res.status >= 400) problems.push(`status ${res.status}`);
  for (const [name, ok] of Object.entries(REQUIRED)) {
    const value = res.headers.get(name);
    if (value === null) problems.push(`missing ${name}`);
    else if (!ok(value)) problems.push(`bad ${name}: ${value}`);
  }
  if (REQUIRE_ROBOTS_NOINDEX) {
    const robots = res.headers.get("x-robots-tag") ?? "";
    if (!robots.includes("noindex") || !robots.includes("noarchive")) {
      problems.push(`bad x-robots-tag: ${robots || "(missing)"}`);
    }
  }
  if (problems.length > 0) failed = true;
  rows.push({ path, status: res.status, result: problems.length === 0 ? "PASS" : `FAIL ${problems.join("; ")}` });
}

const width = Math.max(...rows.map((r) => r.path.length), 5);
console.log(`Portal: ${BASE}   pages discovered: ${pages.length}${skipped > 0 ? ` (${skipped} dynamic skipped)` : ""}`);
console.log(`${"Route".padEnd(width)}  Status  Result`);
for (const r of rows) console.log(`${r.path.padEnd(width)}  ${String(r.status).padEnd(6)}  ${r.result}`);
process.exit(failed ? 1 : 0);
