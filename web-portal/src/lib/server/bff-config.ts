export const SESSION_IDLE_TTL_SECONDS = 1800; // 30 minutes idle timeout
export const SESSION_ABSOLUTE_TTL_SECONDS = 28800; // 8 hours absolute lifetime
export const LOGIN_STATE_COOKIE = "accmis_oidc_state";
export const LOGIN_STATE_TTL_SECONDS = 300; // 5 minutes

export function isProductionEnv(): boolean {
  return (process.env.ENV ?? "").trim().toLowerCase() === "production";
}

export function isDemoModeEnabled(): boolean {
  return process.env.DEMO_MODE === "true" && !isProductionEnv();
}

export function sessionCookieName(): string {
  return process.env.COOKIE_SECURE === "false" ? "accmis_sid" : "__Host-accmis_sid";
}

export function isSecureCookieEnabled(): boolean {
  return process.env.COOKIE_SECURE !== "false";
}

export function allowedAppOrigins(): string[] {
  const raw = (process.env.APP_ORIGINS ?? "").trim();
  const entries = raw
    ? raw.split(",").map((v) => v.trim()).filter(Boolean)
    : isProductionEnv()
      ? []
      : ["http://localhost:3000", "http://127.0.0.1:3000"];

  const normalized: string[] = [];
  for (const entry of entries) {
    try {
      normalized.push(new URL(entry).origin);
    } catch {
      // Ignore malformed origin entries.
    }
  }
  return normalized;
}

export function internalApiOrigin(): string | null {
  const raw = (process.env.INTERNAL_API_URL ?? process.env.INTERNAL_API_BASE_URL ?? "").trim();
  if (!raw) return null;
  try {
    return new URL(raw).origin;
  } catch {
    return null;
  }
}

function realmPathOf(publicIssuer: string, fallback: string): string {
  try {
    return new URL(publicIssuer).pathname.replace(/\/+$/, "");
  } catch {
    return fallback;
  }
}

function internalKeycloakBase(): string {
  return (process.env.KEYCLOAK_INTERNAL_URL ?? "http://keycloak:8080").replace(/\/+$/, "");
}

function apiAudience(): string {
  return (process.env.KEYCLOAK_API_AUDIENCE ?? "accmis-core-go-api").trim();
}

/*
 * Keycloak stamps a token's `iss` with the host used for the token request. The BFF exchanges
 * codes and refreshes tokens over the internal service address (`keycloak:8080`), so the issuer we
 * verify is the internal one. The browser only ever sees the public issuer, which is used to build
 * the authorization redirect. `publicIssuer` and `issuer` differ in compose; in a single-hostname
 * deployment they are the same.
 */
export function productionOidcConfig() {
  const publicIssuer = (process.env.KEYCLOAK_ISSUER ?? "http://localhost:8080/realms/acc-staff").replace(/\/+$/, "");
  const internalBase = internalKeycloakBase();
  const realmPath = realmPathOf(publicIssuer, "/realms/acc-staff");
  const clientId = (process.env.KEYCLOAK_CLIENT_ID ?? "accmis-web-portal").trim();
  const redirectUri = (process.env.KEYCLOAK_REDIRECT_URI ?? "http://localhost:3000/api/auth/callback").trim();
  return {
    publicIssuer,
    issuer: `${internalBase}${realmPath}`,
    authorizationEndpoint: `${publicIssuer}/protocol/openid-connect/auth`,
    tokenEndpoint: `${internalBase}${realmPath}/protocol/openid-connect/token`,
    revocationEndpoint: `${internalBase}${realmPath}/protocol/openid-connect/revoke`,
    jwksEndpoint: `${internalBase}${realmPath}/protocol/openid-connect/certs`,
    clientId,
    apiAudience: apiAudience(),
    redirectUri,
    scope: "openid profile email",
  };
}

export function demoOidcConfig() {
  const publicIssuer = (process.env.KEYCLOAK_DEMO_ISSUER ?? "http://localhost:8080/realms/acc-demo").replace(/\/+$/, "");
  const internalBase = internalKeycloakBase();
  const realmPath = realmPathOf(publicIssuer, "/realms/acc-demo");
  return {
    publicIssuer,
    issuer: `${internalBase}${realmPath}`,
    tokenEndpoint: `${internalBase}${realmPath}/protocol/openid-connect/token`,
    revocationEndpoint: `${internalBase}${realmPath}/protocol/openid-connect/revoke`,
    jwksEndpoint: `${internalBase}${realmPath}/protocol/openid-connect/certs`,
    clientId: (process.env.KEYCLOAK_DEMO_CLIENT_ID ?? "accmis-demo-bff").trim(),
    apiAudience: apiAudience(),
    scope: "openid profile email",
  };
}

/** A human-facing gate for demo sign-in. Mandatory in demo mode; never logged. */
export function demoLoginPassphrase(): string | null {
  if (!isDemoModeEnabled()) return null;
  const passphrase = process.env.DEMO_LOGIN_PASSPHRASE ?? "";
  if (passphrase.length < 12) return null;
  return passphrase;
}

/**
 * Server-side password for the synthetic demo personas. It is used only by demo-login when it
 * calls the realm token endpoint; the browser never sees it. Provisioned by scripts/init-stack.*.
 */
export function demoPersonaPassword(): string | null {
  if (!isDemoModeEnabled()) return null;
  const password = process.env.DEMO_PERSONA_PASSWORD ?? "";
  if (password.length < 12) return null;
  return password;
}

export const DEMO_PERSONAS = {
  clerk: { username: "demo-clerk", role: "CLERK", landing: "/triage", labelKey: "signin.clerk" },
  advocate: { username: "demo-advocate", role: "ADVOCATE", landing: "/reply", labelKey: "signin.advocate" },
  counsel: { username: "demo-counsel", role: "COUNSEL", landing: "/cases", labelKey: "signin.counsel" },
  mediator: { username: "demo-mediator", role: "MEDIATOR", landing: "/cases", labelKey: "signin.mediator" },
  supervisor: { username: "demo-supervisor", role: "SUPERVISOR", landing: "/cases", labelKey: "signin.supervisor" },
} as const;

export type DemoPersonaId = keyof typeof DEMO_PERSONAS;

export function isDemoPersona(value: unknown): value is DemoPersonaId {
  return typeof value === "string" && Object.prototype.hasOwnProperty.call(DEMO_PERSONAS, value);
}
