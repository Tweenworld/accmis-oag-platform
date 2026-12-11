#!/usr/bin/env node
/*
 * Slice 3a Task 4 — BFF / session / access-control integration tests.
 *
 * These run against a live web-portal and the real Valkey in the compose network:
 *
 *   docker compose exec web-portal node --no-warnings --test scripts/bff-integration-test.mjs
 *
 * They exercise the running routes (demo-login, session, logout, the API forwarder and the
 * server-gated workstation pages) and inspect Valkey directly. Nothing here is mocked; if the
 * portal or Valkey is unreachable the suite fails instead of silently passing.
 *
 * Node 24 strips the types from the two dependency-free server modules this file imports so the
 * assertions read the same configuration the server reads. Modules that depend on `next/headers`
 * are deliberately not imported; their behaviour is covered through HTTP.
 */
import assert from "node:assert/strict";
import crypto from "node:crypto";
import { test } from "node:test";

import {
  DEMO_PERSONAS,
  demoLoginPassphrase,
  isDemoModeEnabled,
  sessionCookieName,
} from "../src/lib/server/bff-config.ts";
import {
  valkeyDel,
  valkeyGet,
  valkeySetEx,
  valkeySetNxPx,
} from "../src/lib/server/valkey.ts";

const PORTAL = (process.env.PORTAL_URL ?? "http://127.0.0.1:3000").replace(/\/+$/, "");
const PASSPHRASE = process.env.DEMO_LOGIN_PASSPHRASE ?? "";
const ORIGIN = PORTAL === "http://localhost:3000" ? "http://127.0.0.1:3000" : PORTAL;
const COOKIE = sessionCookieName();

// The workstation matrix actually implemented in src/app/(workstation)/*/page.tsx.
const PAGE_MATRIX = {
  "/triage": ["clerk"],
  "/reply": ["advocate"],
  "/cases": ["counsel", "mediator", "supervisor"],
};

const DENIED_PATTERN = /not open to your role|haujafunguliwa kwa jukumu lako/i;
const SESSION_KEY = (sid) => `accmis:bff:sess:${sid}`;
const DEMO_RATE_KEY = (username) => `accmis:bff:demo_login:direct:${username}`;

function readSid(response) {
  for (const raw of response.headers.getSetCookie()) {
    const eq = raw.indexOf("=");
    if (eq > 0 && raw.slice(0, eq) === COOKIE) {
      const end = raw.indexOf(";", eq);
      return raw.slice(eq + 1, end === -1 ? undefined : end);
    }
  }
  return null;
}

async function resetDemoRate(personaId) {
  await valkeyDel(DEMO_RATE_KEY(DEMO_PERSONAS[personaId].username)).catch(() => undefined);
}

async function rawDemoLogin(personaId, passphrase = PASSPHRASE, extraHeaders = {}) {
  const startedAt = Date.now();
  const response = await fetch(`${PORTAL}/api/auth/demo-login`, {
    method: "POST",
    headers: {
      Origin: ORIGIN,
      "X-Requested-With": "accmis-bff",
      "Content-Type": "application/json",
      ...extraHeaders,
    },
    body: JSON.stringify({ persona: personaId, passphrase }),
    redirect: "manual",
  });
  const body = await response.json().catch(() => null);
  return { response, body, sid: readSid(response), elapsedMs: Date.now() - startedAt };
}

async function demoLogin(personaId, passphrase = PASSPHRASE) {
  await resetDemoRate(personaId);
  return rawDemoLogin(personaId, passphrase);
}

async function getPage(pathname, sid) {
  const headers = sid ? { Cookie: `${COOKIE}=${sid}` } : {};
  const response = await fetch(`${PORTAL}${pathname}`, { headers, redirect: "manual" });
  const body = await response.text();
  return { response, body };
}

async function getSession(sid) {
  const response = await fetch(`${PORTAL}/api/auth/session`, {
    headers: sid ? { Cookie: `${COOKIE}=${sid}` } : {},
    redirect: "manual",
  });
  return { response, body: await response.json().catch(() => null) };
}

test("preflight: demo mode, passphrase and persona password are configured", () => {
  assert.equal(isDemoModeEnabled(), true, "DEMO_MODE must be true and ENV must not be production");
  assert.ok(PASSPHRASE.length >= 12, "DEMO_LOGIN_PASSPHRASE must be set (>= 12 chars)");
  assert.ok((process.env.DEMO_PERSONA_PASSWORD ?? "").length >= 12, "DEMO_PERSONA_PASSWORD must be provisioned");
});

test("forged or unknown session cookie is rejected", async () => {
  const forged = crypto.randomBytes(32).toString("base64url");
  const { response, body } = await getSession(forged);
  assert.equal(response.status, 200);
  assert.deepEqual(body, { authenticated: false });

  const page = await getPage("/triage", forged);
  assert.equal(page.response.status, 307);
  assert.match(page.response.headers.get("location") ?? "", /\/sign-in/);
});

test("expired session is rejected and its Valkey key removed", async () => {
  const sid = crypto.randomBytes(32).toString("base64url");
  const now = Date.now();
  const expired = {
    sid,
    sub: "expired-test-sub",
    role: "CLERK",
    roles: ["CLERK"],
    acr: null,
    p105RollNumber: null,
    displayName: null,
    accessToken: "server-side-token-not-in-cookie",
    refreshToken: "",
    expiresAtMs: now - 60_000,
    absoluteExpiresAtMs: now - 1_000,
    isDemo: true,
    issuer: "http://keycloak:8080/realms/acc-demo",
    jwksUrl: "http://keycloak:8080/realms/acc-demo/protocol/openid-connect/certs",
    apiAudience: "accmis-core-go-api",
    tokenEndpoint: "http://keycloak:8080/realms/acc-demo/protocol/openid-connect/token",
    revocationEndpoint: "http://keycloak:8080/realms/acc-demo/protocol/openid-connect/revoke",
    clientId: "accmis-demo-bff",
  };
  await valkeySetEx(SESSION_KEY(sid), 60, JSON.stringify(expired));

  const { body } = await getSession(sid);
  assert.deepEqual(body, { authenticated: false });
  assert.equal(await valkeyGet(SESSION_KEY(sid)), null, "expired session must be deleted");
});

test("role matrix: each demo persona against each workstation page", async () => {
  for (const personaId of Object.keys(DEMO_PERSONAS)) {
    const login = await demoLogin(personaId);
    assert.equal(login.response.status, 200, `demo-login failed for ${personaId}`);
    assert.ok(login.sid, `no session cookie for ${personaId}`);

    for (const [pathname, allowedPersonas] of Object.entries(PAGE_MATRIX)) {
      const page = await getPage(pathname, login.sid);
      assert.equal(page.response.status, 200, `${personaId} ${pathname} did not render`);
      assert.doesNotMatch(page.body, /Application error/i, `${personaId} ${pathname} threw`);

      const denied = DENIED_PATTERN.test(page.body);
      const expectedDenied = !allowedPersonas.includes(personaId);
      assert.equal(
        denied,
        expectedDenied,
        `${personaId} on ${pathname}: expected ${expectedDenied ? "denied" : "allowed"}`,
      );
    }
  }
});

test("client-sent Authorization and X-Actor-* headers have no effect", async () => {
  const forgedAuth = {
    Authorization: "Bearer forged.token.value",
    "X-Actor-Role": "SUPERVISOR",
    "X-Actor-Sub": "forged-sub",
  };

  // Anonymous caller cannot become a supervisor by sending headers.
  const anonSession = await fetch(`${PORTAL}/api/auth/session`, { headers: forgedAuth, redirect: "manual" });
  assert.deepEqual(await anonSession.json(), { authenticated: false });

  const anonApi = await fetch(
    `${PORTAL}/api/v1/workbench/complaints/00000000-0000-4000-8000-000000000000/ihadr-notes`,
    {
      method: "POST",
      headers: { ...forgedAuth, Origin: ORIGIN, "X-Requested-With": "accmis-bff", "Content-Type": "application/json" },
      body: JSON.stringify({
        mediator_officer_id: "11111111-1111-7111-8111-000000000005",
        notes_ciphertext_hex: "00",
        session_outcome: "IN_PROGRESS",
      }),
      redirect: "manual",
    },
  );
  assert.equal(anonApi.status, 401, "no session must still be 401");

  // A real CLERK session plus forged MEDIATOR identity headers must still be refused by the
  // kernel RLS firewall. 403 (not 401) also proves the server-side token was forwarded and the
  // client-supplied bearer was discarded.
  const login = await demoLogin("clerk");
  assert.equal(login.response.status, 200);
  const escalation = await fetch(
    `${PORTAL}/api/v1/workbench/complaints/00000000-0000-4000-8000-000000000000/ihadr-notes`,
    {
      method: "POST",
      headers: {
        ...forgedAuth,
        Cookie: `${COOKIE}=${login.sid}`,
        Origin: ORIGIN,
        "X-Requested-With": "accmis-bff",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        mediator_officer_id: "11111111-1111-7111-8111-000000000005",
        notes_ciphertext_hex: "00",
        session_outcome: "IN_PROGRESS",
      }),
      redirect: "manual",
    },
  );
  assert.equal(escalation.status, 403, "CLERK must not write mediation notes");
  assert.match(await escalation.text(), /mediator|row-level security|RLS/i);
});

test("JSON request bodies above the cap are refused before reaching the API", async () => {
  const oversized = JSON.stringify({ narrative: "x".repeat(2 * 1024 * 1024) });
  const tooLarge = await fetch(`${PORTAL}/api/v1/complaints/intake`, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Idempotency-Key": crypto.randomUUID() },
    body: oversized,
    redirect: "manual",
  });
  assert.equal(tooLarge.status, 413, "oversized JSON must be refused by the forwarder");
  assert.match(tooLarge.headers.get("content-type") ?? "", /application\/problem\+json/);
  assert.match(tooLarge.headers.get("cache-control") ?? "", /(^|,\s*)no-store(,|$)/i);
  const problem = await tooLarge.json();
  assert.equal(problem.code, "ERR_PAYLOAD_TOO_LARGE");

  // A normal-sized body must still reach the API (and fail its own validation, not the cap).
  const normal = await fetch(`${PORTAL}/api/v1/complaints/intake`, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Idempotency-Key": crypto.randomUUID() },
    body: JSON.stringify({ narrative: "short" }),
    redirect: "manual",
  });
  assert.notEqual(normal.status, 413, "a small JSON body must not trip the size cap");
});

test("cross-origin POST is refused and the custom header is required", async () => {
  const body = JSON.stringify({ persona: "clerk", passphrase: PASSPHRASE });

  const crossOrigin = await fetch(`${PORTAL}/api/auth/demo-login`, {
    method: "POST",
    headers: { Origin: "https://evil.example", "X-Requested-With": "accmis-bff", "Content-Type": "application/json" },
    body,
    redirect: "manual",
  });
  assert.equal(crossOrigin.status, 403);

  const noCustomHeader = await fetch(`${PORTAL}/api/auth/demo-login`, {
    method: "POST",
    headers: { Origin: ORIGIN, "Content-Type": "application/json" },
    body,
    redirect: "manual",
  });
  assert.equal(noCustomHeader.status, 403);
});

test("OIDC callback rejects a missing or mismatched state", async () => {
  // No login-state cookie at all: the callback must not exchange anything.
  const bare = await fetch(`${PORTAL}/api/auth/callback?code=abc&state=forged`, { redirect: "manual" });
  assert.equal(bare.status, 307);
  assert.match(bare.headers.get("location") ?? "", /\/sign-in\?error=invalid_state/);

  // A well-formed login-state cookie whose state does not match the query parameter.
  const cookieState = crypto.randomBytes(32).toString("base64url");
  const queryState = crypto.randomBytes(32).toString("base64url");
  const record = {
    state: cookieState,
    codeVerifier: crypto.randomBytes(32).toString("base64url"),
    nonce: crypto.randomBytes(32).toString("base64url"),
    returnTo: "/cases",
    createdAtMs: Date.now(),
  };
  const encoded = Buffer.from(JSON.stringify(record), "utf8").toString("base64url");
  const mismatched = await fetch(`${PORTAL}/api/auth/callback?code=abc&state=${queryState}`, {
    headers: { Cookie: `accmis_oidc_state=${encoded}` },
    redirect: "manual",
  });
  assert.equal(mismatched.status, 307);
  assert.match(mismatched.headers.get("location") ?? "", /\/sign-in\?error=invalid_state/);

  // An identity provider error never creates a session.
  const cancelled = await fetch(`${PORTAL}/api/auth/callback?error=access_denied`, { redirect: "manual" });
  assert.equal(cancelled.status, 307);
  assert.match(cancelled.headers.get("location") ?? "", /\/sign-in\?error=cancelled/);
  assert.equal(readSid(cancelled), null, "a failed callback must not set a session cookie");
});

test("refresh lock primitive is exclusive and re-acquirable after release", async () => {
  const lockKey = `accmis:bff:test_lock:${crypto.randomUUID()}`;
  const [first, second] = await Promise.all([
    valkeySetNxPx(lockKey, "a", 5_000),
    valkeySetNxPx(lockKey, "b", 5_000),
  ]);
  assert.equal([first, second].filter(Boolean).length, 1, "exactly one concurrent lock attempt may win");
  await valkeyDel(lockKey);
  assert.equal(await valkeySetNxPx(lockKey, "c", 5_000), true, "lock must be re-acquirable");
  await valkeyDel(lockKey);
});

test("tokens live in Valkey, never in the browser cookie or session response", async () => {
  const login = await demoLogin("supervisor");
  assert.equal(login.response.status, 200);
  assert.ok(login.sid);

  const setCookie = login.response.headers
    .getSetCookie()
    .find((raw) => raw.startsWith(`${COOKIE}=`));
  assert.ok(setCookie, "session cookie must be set");
  assert.match(setCookie, /HttpOnly/i);
  assert.match(setCookie, /SameSite=strict/i);
  assert.match(setCookie, /Path=\//i);
  assert.ok(!setCookie.includes("eyJ"), "the cookie must not carry a JWT");

  const raw = await valkeyGet(SESSION_KEY(login.sid));
  assert.ok(raw, "session record must be stored in Valkey");
  const stored = JSON.parse(raw);
  assert.ok(typeof stored.accessToken === "string" && stored.accessToken.length > 20);
  assert.equal(stored.role, "SUPERVISOR");

  const { body } = await getSession(login.sid);
  assert.equal(body.authenticated, true);
  assert.equal(body.accessToken, undefined);
  assert.equal(body.refreshToken, undefined);
});

test("logout invalidates the session in Valkey and clears access", async () => {
  const login = await demoLogin("counsel");
  assert.equal(login.response.status, 200);
  assert.ok(await valkeyGet(SESSION_KEY(login.sid)), "session must exist before logout");

  const logout = await fetch(`${PORTAL}/api/auth/logout`, {
    method: "POST",
    headers: {
      Cookie: `${COOKIE}=${login.sid}`,
      Origin: ORIGIN,
      "X-Requested-With": "accmis-bff",
    },
    redirect: "manual",
  });
  assert.equal(logout.status, 204);
  assert.equal(await valkeyGet(SESSION_KEY(login.sid)), null, "logout must delete the Valkey session");
  assert.deepEqual((await getSession(login.sid)).body, { authenticated: false });
});

test("demo-login returns no passphrase or token when DEMO_LOGIN_PASSPHRASE is absent", () => {
  const saved = {
    DEMO_MODE: process.env.DEMO_MODE,
    ENV: process.env.ENV,
    DEMO_LOGIN_PASSPHRASE: process.env.DEMO_LOGIN_PASSPHRASE,
  };
  try {
    process.env.DEMO_MODE = "true";
    process.env.ENV = "demo";
    delete process.env.DEMO_LOGIN_PASSPHRASE;
    assert.equal(demoLoginPassphrase(), null, "unset passphrase must disable the route (404)");
    process.env.DEMO_LOGIN_PASSPHRASE = "short";
    assert.equal(demoLoginPassphrase(), null, "passphrase shorter than 12 must disable the route (404)");
    process.env.DEMO_LOGIN_PASSPHRASE = "a-valid-passphrase";
    assert.equal(demoLoginPassphrase(), "a-valid-passphrase");
    process.env.DEMO_MODE = "false";
    assert.equal(demoLoginPassphrase(), null, "demo mode off must disable the route (404)");
  } finally {
    for (const [key, value] of Object.entries(saved)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
  }
});

test("wrong passphrase is refused after a slowing delay", async () => {
  const login = await demoLogin("clerk", "definitely-the-wrong-passphrase");
  assert.equal(login.response.status, 401);
  assert.equal(login.body?.code, "ERR_INVALID_CREDENTIALS");
  assert.ok(login.elapsedMs >= 300, `expected a slowing delay, saw ${login.elapsedMs}ms`);
});

test("successful demo sign-ins do not exhaust the attempt budget", async () => {
  await resetDemoRate("clerk");
  for (let i = 0; i < 12; i += 1) {
    const login = await rawDemoLogin("clerk");
    assert.equal(login.response.status, 200, `sign-in ${i + 1} of 12 was refused`);
    assert.ok(login.sid, `sign-in ${i + 1} of 12 returned no session`);
  }
});

test("repeated wrong passphrases hit the rate limit", async () => {
  // Every attempt counts against the window, including successes, so reset this persona first.
  await resetDemoRate("advocate");
  const attempt = async () => {
    const response = await fetch(`${PORTAL}/api/auth/demo-login`, {
      method: "POST",
      headers: { Origin: ORIGIN, "X-Requested-With": "accmis-bff", "Content-Type": "application/json" },
      body: JSON.stringify({ persona: "advocate", passphrase: "still-the-wrong-passphrase" }),
      redirect: "manual",
    });
    return { status: response.status, body: await response.json().catch(() => null) };
  };

  // The route allows ten attempts in five minutes.
  const statuses = [];
  for (let i = 0; i < 10; i += 1) statuses.push((await attempt()).status);
  assert.deepEqual(
    statuses,
    Array(10).fill(401),
    "the first ten wrong passphrases must be refused as bad credentials, not rate limited",
  );

  const blocked = await attempt();
  assert.equal(blocked.status, 429);
  assert.equal(blocked.body?.code, "ERR_RATE_LIMITED");

  // A client-supplied address header must not hand out a fresh bucket.
  if ((process.env.TRUSTED_IP_HEADER ?? "") === "") {
    const spoofed = await fetch(`${PORTAL}/api/auth/demo-login`, {
      method: "POST",
      headers: {
        Origin: ORIGIN,
        "X-Requested-With": "accmis-bff",
        "Content-Type": "application/json",
        "X-Real-IP": "203.0.113.9",
        "X-Forwarded-For": "203.0.113.9",
      },
      body: JSON.stringify({ persona: "advocate", passphrase: "still-the-wrong-passphrase" }),
      redirect: "manual",
    });
    assert.equal(spoofed.status, 429, "X-Real-IP/X-Forwarded-For must not reset the rate limit");
  }

  await resetDemoRate("advocate");
});

