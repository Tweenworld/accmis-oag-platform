import crypto from "node:crypto";
import { cookies } from "next/headers";
import {
  SESSION_ABSOLUTE_TTL_SECONDS,
  SESSION_IDLE_TTL_SECONDS,
  sessionCookieName,
} from "./bff-config";
import { verifyAccessToken } from "./oidc";
import { ACCMIS_ROLES, type AccmisRole } from "./roles";
import { valkeyDel, valkeyGet, valkeySetEx, valkeySetNxPx } from "./valkey";

export { ACCMIS_ROLES };

export interface StoredSession {
  sid: string;
  sub: string;
  role: AccmisRole;
  roles: string[];
  acr: string | null;
  p105RollNumber: string | null;
  displayName: string | null;
  accessToken: string;
  refreshToken: string;
  expiresAtMs: number;
  absoluteExpiresAtMs: number;
  isDemo: boolean;
  issuer: string;
  jwksUrl: string;
  apiAudience: string;
  tokenEndpoint: string;
  revocationEndpoint: string;
  clientId: string;
}

export interface PublicSessionInfo {
  authenticated: true;
  sub: string;
  role: AccmisRole;
  acr: string | null;
  p105RollNumber: string | null;
  displayName: string | null;
  isDemo: boolean;
}

function sessionKey(sid: string): string {
  return `accmis:bff:sess:${sid}`;
}

function refreshLockKey(sid: string): string {
  return `accmis:bff:refresh_lock:${sid}`;
}

export function generateSessionId(): string {
  return crypto.randomBytes(32).toString("base64url");
}

export async function createSession(input: Omit<StoredSession, "sid" | "absoluteExpiresAtMs">): Promise<StoredSession> {
  const sid = generateSessionId();
  const absoluteExpiresAtMs = Date.now() + SESSION_ABSOLUTE_TTL_SECONDS * 1000;
  const record: StoredSession = {
    ...input,
    sid,
    absoluteExpiresAtMs,
  };
  await valkeySetEx(sessionKey(sid), SESSION_IDLE_TTL_SECONDS, JSON.stringify(record));
  return record;
}

async function refreshWithLock(session: StoredSession): Promise<StoredSession | null> {
  const lockKey = refreshLockKey(session.sid);
  const lockToken = crypto.randomBytes(16).toString("hex");
  const acquired = await valkeySetNxPx(lockKey, lockToken, 10_000);

  if (!acquired) {
    // Another concurrent request is refreshing; read the rotated session it writes.
    for (let attempt = 0; attempt < 20; attempt++) {
      await new Promise((resolve) => setTimeout(resolve, 100));
      const latestRaw = await valkeyGet(sessionKey(session.sid));
      if (!latestRaw) return null;
      const latest = JSON.parse(latestRaw) as StoredSession;
      if (latest.expiresAtMs > Date.now() + 15_000) {
        return latest;
      }
    }
    return null;
  }

  try {
    if (!session.refreshToken) {
      await deleteSession(session.sid);
      return null;
    }
    const body = new URLSearchParams({
      grant_type: "refresh_token",
      client_id: session.clientId,
      refresh_token: session.refreshToken,
    });
    const res = await fetch(session.tokenEndpoint, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: body.toString(),
      cache: "no-store",
    });
    if (!res.ok) {
      await deleteSession(session.sid);
      return null;
    }
    const tokenJson = (await res.json()) as {
      access_token?: string;
      refresh_token?: string;
    };
    if (!tokenJson.access_token) {
      await deleteSession(session.sid);
      return null;
    }

    let claims;
    try {
      claims = await verifyAccessToken(tokenJson.access_token, {
        issuer: session.issuer,
        jwksUrl: session.jwksUrl,
        audiences: [session.apiAudience],
      });
    } catch {
      await deleteSession(session.sid);
      return null;
    }

    const updated: StoredSession = {
      ...session,
      role: claims.role,
      roles: claims.roles,
      acr: claims.acr,
      p105RollNumber: claims.p105RollNumber,
      displayName: claims.displayName,
      accessToken: tokenJson.access_token,
      refreshToken: tokenJson.refresh_token ?? session.refreshToken,
      expiresAtMs: claims.expiresAtMs,
    };
    const remainingAbsSeconds = Math.floor((updated.absoluteExpiresAtMs - Date.now()) / 1000);
    if (remainingAbsSeconds <= 0) {
      await deleteSession(session.sid);
      return null;
    }
    await valkeySetEx(
      sessionKey(session.sid),
      Math.min(SESSION_IDLE_TTL_SECONDS, remainingAbsSeconds),
      JSON.stringify(updated),
    );
    return updated;
  } catch {
    await deleteSession(session.sid);
    return null;
  } finally {
    await valkeyDel(lockKey).catch(() => undefined);
  }
}

export async function getSession(sid: string | undefined | null): Promise<StoredSession | null> {
  if (!sid || !/^[A-Za-z0-9_-]{32,128}$/.test(sid)) return null;
  let raw: string | null = null;
  try {
    raw = await valkeyGet(sessionKey(sid));
  } catch {
    return null;
  }
  if (!raw) return null;

  let parsed: StoredSession;
  try {
    parsed = JSON.parse(raw) as StoredSession;
  } catch {
    await deleteSession(sid);
    return null;
  }

  const now = Date.now();
  if (now >= parsed.absoluteExpiresAtMs) {
    await deleteSession(sid);
    return null;
  }

  if (now >= parsed.expiresAtMs - 30_000) {
    return refreshWithLock(parsed);
  }

  // Slide idle TTL bounded by absolute lifetime.
  const remainingAbsSeconds = Math.floor((parsed.absoluteExpiresAtMs - now) / 1000);
  await valkeySetEx(
    sessionKey(sid),
    Math.min(SESSION_IDLE_TTL_SECONDS, Math.max(1, remainingAbsSeconds)),
    raw,
  ).catch(() => undefined);

  return parsed;
}

export async function deleteSession(sid: string): Promise<void> {
  await valkeyDel(sessionKey(sid)).catch(() => undefined);
}

export async function readSessionFromCookies(): Promise<StoredSession | null> {
  const store = await cookies();
  const sid = store.get(sessionCookieName())?.value ?? store.get("accmis_sid")?.value;
  return getSession(sid);
}

export function toPublicSession(session: StoredSession): PublicSessionInfo {
  return {
    authenticated: true,
    sub: session.sub,
    role: session.role,
    acr: session.acr,
    p105RollNumber: session.p105RollNumber,
    displayName: session.displayName,
    isDemo: session.isDemo,
  };
}
