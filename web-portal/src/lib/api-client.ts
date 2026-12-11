import createClient, { type Middleware } from "openapi-fetch";
import { z } from "zod";
import type { components } from "../types/generated/accmis-api";

/*
 * Typed access to the ACCMIS API.
 *
 * Source of truth: the Go handlers in services/core-go/internal/transport/http (routes.go,
 * vault_routes.go). The generated `accmis-api.d.ts` (from contracts/openapi/accmis-v1.yaml) disagrees
 * with them on most routes (path prefix, intake fields, tile URL shape, search response), so the
 * paths below mirror the Go handlers. Routes that exist only in the OpenAPI file are marked
 * "OpenAPI only": core-go does not serve them yet and the UI handles that honestly.
 *
 * Browsers call same-origin `/api/v1/...`; the BFF forwarder at src/app/api/v1/[...path]/route.ts
 * attaches the server-held access token and streams the request to INTERNAL_API_URL, so no CORS
 * configuration and no public backend URL is needed.
 */

// ------------------------------------------------------------------ backend location
/** Backend origin for server-side code (Server Components, proxy). Never exposed to the browser. */
export function internalApiBaseUrl(): string | null {
  const raw = process.env.INTERNAL_API_URL ?? process.env.INTERNAL_API_BASE_URL ?? "";
  const trimmed = raw.trim().replace(/\/+$/, "");
  return trimmed === "" ? null : trimmed;
}

// ------------------------------------------------------------------ wire types (core-go)
export interface ProblemDetails {
  title?: string;
  status?: number;
  detail?: string;
  errors?: { message?: string; location?: string }[];
}

type ResponseHeaders = { [name: string]: unknown };
type Json<T> = { headers: ResponseHeaders; content: { "application/json": T } };
type Problem = { headers: ResponseHeaders; content: { "application/problem+json": ProblemDetails } };
type Params<Q = never, P = never> = ([Q] extends [never] ? { query?: never } : { query: Q }) &
  ([P] extends [never] ? { path?: never } : { path: P }) & { header?: never; cookie?: never };
type NoParams = { query?: never; header?: never; path?: never; cookie?: never };

/** intake.go. No sign-in needed; identity is optional and hashed server-side (HMAC + pepper). */
export interface IntakeRequest {
  intake_channel: string;
  office_region_id?: string;
  county_code: number;
  narrative_text: string;
  narrative_language?: string;
  incident_date?: string;
  respondent_advocate_id?: string;
}

export interface SealEvidenceRequest {
  complaint_or_helpform_ref: string;
  original_filename: string;
  mime_type: string;
  payload_base64: string;
  intake_channel: string;
  is_physical_original_returned: boolean;
  physical_exhibit_bag_barcode?: string;
}

export interface BatchApproveRequest {
  items: {
    complaint_id: string;
    acc_ref_number?: string;
    recommendation_id: string;
    approved: boolean;
    review_notes?: string;
  }[];
}

export type AdvocateReplyBody = components["schemas"]["AdvocateReplyRequest"];
export type PleaPosture = components["schemas"]["AdvocateReplyCountInput"]["respondent_plea_posture"];
export const PLEA_POSTURES: readonly PleaPosture[] = [
  "ADMIT_AND_PROPOSE_SETTLEMENT",
  "DENY_WITH_SUBSTANTIVE_DEFENCE",
  "PLEAD_FEE_DISPUTE_TAXATION",
  "PRELIMINARY_OBJECTION",
];

export interface ContractPaths {
  /** executive_scorecard.go: public; k>=5 scrubbed by the vault, 503 if scrubbing fails. */
  "/api/v1/executive/scorecard": {
    parameters: NoParams;
    get: { parameters: NoParams; requestBody?: never; responses: { 200: Json<unknown>; default: Problem } };
  };
  /** routes.go: public, no token. Returns at most 15 rows. */
  "/api/v1/public/advocates/search": {
    parameters: NoParams;
    get: {
      parameters: Params<{ q: string }>;
      requestBody?: never;
      responses: { 200: Json<unknown>; default: Problem };
    };
  };
  /** intake.go: no token. Requires X-Idempotency-Key; replays return the stored response. */
  "/api/v1/complaints/intake": {
    parameters: NoParams;
    post: {
      parameters: { query?: never; header: { "X-Idempotency-Key": string }; path?: never; cookie?: never };
      requestBody: { content: { "application/json": IntakeRequest } };
      responses: { 201: Json<unknown>; default: Problem };
    };
  };
  /** vault_routes.go: requires any valid Bearer token. */
  "/api/v1/evidence/seal": {
    parameters: NoParams;
    post: {
      parameters: NoParams;
      requestBody: { content: { "application/json": SealEvidenceRequest } };
      responses: { 201: Json<unknown>; default: Problem };
    };
  };
  /** vault_routes.go: requires a Bearer token with exactly one ACCMIS role. */
  "/api/v1/workbench/complaints/{complaintId}/tiles": {
    parameters: NoParams;
    get: {
      parameters: Params<{ worm_key: string; page: number; tile_x: number; tile_y: number }, { complaintId: string }>;
      requestBody?: never;
      responses: { 200: Json<unknown>; default: Problem };
    };
  };
  /** vault_routes.go: SUPERVISOR or COMMISSIONER role and acr = "mfa". */
  "/api/v1/workbench/supervisor/batch-approve": {
    parameters: NoParams;
    post: {
      parameters: NoParams;
      requestBody: { content: { "application/json": BatchApproveRequest } };
      responses: { 200: Json<unknown>; default: Problem };
    };
  };
  /** public_verify.go: exactly one of serial or token. 503 + verdict "unavailable" on outage. */
  "/api/v1/public/cogs/verify": {
    parameters: NoParams;
    get: {
      parameters: Params<{ serial?: string; token?: string }>;
      requestBody?: never;
      responses: { 200: Json<unknown>; 503: Json<unknown>; default: Problem };
    };
  };
  /** public_tracker.go: public minimal stage lookup by ref + derived tracking code. */
  "/api/v1/public/complaints/track": {
    parameters: NoParams;
    post: {
      parameters: NoParams;
      requestBody: { content: { "application/json": { ref: string; code: string } } };
      responses: { 200: Json<unknown>; 404: Problem; 429: Problem; default: Problem };
    };
  };
  /** section53_service.go: COUNSEL or SUPERVISOR records first Section 53 service. */
  "/api/v1/workbench/complaints/{complaintId}/record-service": {
    parameters: NoParams;
    post: {
      parameters: Params<never, { complaintId: string }>;
      requestBody: {
        content: {
          "application/json": {
            served_at: string;
            service_method: "EMAIL" | "REGISTERED_POST" | "PERSONAL_SERVICE";
            proof_reference: string;
          };
        };
      };
      responses: { 200: Json<unknown>; 409: Problem; default: Problem };
    };
  };
  /** workbench_ihadr.go: COUNSEL, MEDIATOR, SUPERVISOR; excludes ethical-wall files unless on panel. */
  "/api/v1/workbench/cases": {
    parameters: NoParams;
    get: {
      parameters: NoParams;
      requestBody?: never;
      responses: { 200: Json<unknown>; default: Problem };
    };
  };
  /** workbench_ihadr.go: MEDIATOR/AUDITOR read, MEDIATOR write; uniform 403 for all other roles. */
  "/api/v1/workbench/complaints/{complaintId}/ihadr-notes": {
    parameters: NoParams;
    get: {
      parameters: Params<never, { complaintId: string }>;
      requestBody?: never;
      responses: { 200: Json<unknown>; default: Problem };
    };
    post: {
      parameters: { query?: never; header: { "X-Idempotency-Key": string }; path: { complaintId: string }; cookie?: never };
      requestBody: { content: { "application/json": components["schemas"]["IHADRNoteRequest"] } };
      responses: { 201: Json<unknown>; default: Problem };
    };
  };
  /** advocate_reply.go: requires ADVOCATE (or ADMIN) role; scoped to advocate's P.105 roll. */
  "/api/v1/advocate/cases": {
    parameters: NoParams;
    get: {
      parameters: NoParams;
      requestBody?: never;
      responses: { 200: Json<unknown>; default: Problem };
    };
  };
  "/api/v1/advocate/cases/{complaintId}": {
    parameters: NoParams;
    get: {
      parameters: Params<never, { complaintId: string }>;
      requestBody?: never;
      responses: { 200: Json<unknown>; default: Problem };
    };
  };
  "/api/v1/advocate/cases/{complaintId}/reply": {
    parameters: NoParams;
    post: {
      parameters: { query?: never; header: { "X-Idempotency-Key": string }; path: { complaintId: string }; cookie?: never };
      requestBody: { content: { "application/json": AdvocateReplyBody } };
      responses: { 201: Json<unknown>; default: Problem };
    };
  };
}

// ------------------------------------------------------------------ runtime response schemas
const nullableText = z.string().nullable().optional();

export const advocateSearchRowSchema = z.object({
  advocate_id: z.string().uuid(),
  p105_roll_number: z.string(),
  full_name: z.string(),
  law_firm_name: nullableText,
  office_town: nullableText,
  office_building: nullableText,
  lsk_practising_status: z.string(),
});
export type AdvocateSearchRow = z.infer<typeof advocateSearchRowSchema>;
export const advocateSearchResponseSchema = z.array(advocateSearchRowSchema);

export const intakeResponseSchema = z.object({
  help_form_id: z.string().uuid(),
  complaint_id: z.string().uuid(),
  acc_ref_number: z.string().regex(/^ACC\/\d{4}\/\d{5}$/),
  tracking_reference: z.string().optional(),
  tracking_code: z.string().optional(),
  /** Empty until the s.53 notice is served; the deadline is never guessed. */
  section53_due_at: z.string().optional(),
  /** The deadline workflow starts asynchronously (outbox); the UI must say so honestly. */
  registration_state: z.enum(["PENDING_DEADLINE_WORKFLOW", "REGISTERED"]),
  crisis_flag: z.enum(["NONE", "SELF_HARM_ALERT", "VIOLENCE_THREAT"]),
  helpline_number: z.string().optional(),
  emergency_message: z.string().optional(),
  crisis: z
    .object({ flag: z.string(), helpline: z.string(), emergency: z.string(), message: z.string().optional() })
    .optional(),
});
export type IntakeResponse = z.infer<typeof intakeResponseSchema>;

export const publicTrackerResponseSchema = z.object({
  stage: z.enum(["RECEIVED", "PRELIMINARY_INQUIRY", "IHADR_MEDIATION", "TRIBUNAL_PROSECUTION", "CLOSED"]),
  stage_entered_at: z.string().min(1),
  next_step: z.string().min(1),
  is_demo: z.boolean(),
});
export type PublicTrackerResponse = z.infer<typeof publicTrackerResponseSchema>;

export const recordServiceResponseSchema = z.object({
  complaint_id: z.string().uuid(),
  acc_ref_number: z.string(),
  served_at: z.string().min(1),
  service_method: z.enum(["EMAIL", "REGISTERED_POST", "PERSONAL_SERVICE"]),
  proof_reference: z.string(),
  recorded_by: z.string(),
  recorded_at: z.string().min(1),
  response_days: z.number().int().positive(),
  section53_due_at: z.string().min(1),
});
export type RecordServiceResponse = z.infer<typeof recordServiceResponseSchema>;

export const sealResponseSchema = z.object({
  evidence_id: z.string().min(1),
  seaweed_worm_key: z.string(),
  sha256_digest: z.string().regex(/^[0-9a-f]{64}$/i),
  s106b_certificate_worm_key: z.string(),
  sanitized_byte_size: z.number().int().nonnegative(),
  sealed_at_utc: z.string().min(1),
});
export type SealResponse = z.infer<typeof sealResponseSchema>;

export const tileResponseSchema = z.object({
  tile_png_base64: z.string().min(1),
  total_pages: z.number().int().positive(),
  grid_cols: z.number().int().positive(),
  grid_rows: z.number().int().positive(),
});

export const batchApproveResponseSchema = z.object({
  items: z
    .array(z.object({ complaint_id: z.string(), accepted: z.boolean(), error: z.string().optional() }))
    .nullable(),
  dispatched: z.number().int(),
  failed: z.number().int(),
});

/**
 * public_verify.go response. Signatures are four-state: "not_checked" means no signature is on
 * file, "unknown" means a check was attempted but could not be decided, and "unavailable" is
 * never "not valid".
 */
const signatureState = z.enum(["verified", "failed", "unknown", "not_checked"]);
export const COGS_VERDICTS = ["valid", "expired", "sanctioned", "not_valid", "not_found", "unavailable"] as const;
export const cogsVerificationSchema = z.object({
  verdict: z.enum(COGS_VERDICTS),
  serial: z.string().optional(),
  advocate_name: z.string().optional(),
  roll_number: z.string().optional(),
  expires_at: z.string().optional(),
  checked_at: z.string(),
  ed25519: signatureState,
  mldsa65: signatureState,
  is_demo: z.boolean(),
  status_text: z.string(),
  retryable: z.boolean().optional(),
});
export type CoGSVerification = z.infer<typeof cogsVerificationSchema>;
export type CoGSVerdict = CoGSVerification["verdict"];

/** The 16 scalar KPI fields: integer counts plus one exact decimal string. */
export const scorecardKpiSchema = z.object({
  active_running_files: z.number().int(),
  walkin_counter_logs: z.number().int(),
  total_registered_complaints: z.number().int(),
  cogs_requests_received: z.number().int(),
  cogs_approved_count: z.number().int(),
  cogs_denied_count: z.number().int(),
  ihadr_referred_count: z.number().int(),
  ihadr_settled_count: z.number().int(),
  ihadr_escalated_count: z.number().int(),
  total_recovered_kes: z.string().regex(/^\d+\.\d{2}$/),
  dt_filings_count: z.number().int(),
  dt_total_dispositions: z.number().int(),
  active_suspensions_count: z.number().int(),
  active_strikeoffs_count: z.number().int(),
  outreach_events_count: z.number().int(),
  outreach_students_reached: z.number().int(),
});
export type Scorecard = z.infer<typeof scorecardKpiSchema>;

const countyCellSchema = z.object({
  county_code: z.number().int(),
  county_name: z.string().optional(),
  complaint_count: z.number().int().nullable(),
  suppressed: z.boolean(),
});
export type CountyCell = z.infer<typeof countyCellSchema>;

/** executive_scorecard.go: KPIs plus k>=5 scrubbed county cells and the view refresh time. */
export const scorecardSchema = scorecardKpiSchema.extend({
  as_of: z.string().min(1),
  includes_demo_data: z.boolean().optional(),
  scrub_suppressed_cells: z.number().int().nonnegative(),
  county_cells: z.array(countyCellSchema).nullable(),
});
export type ScorecardResponse = z.infer<typeof scorecardSchema>;

// ------------------------------------------------------------------ client + middleware
let requestCounter = 0;

/**
 * Adds X-Request-ID and, on state-changing requests, `X-Requested-With`. The browser never holds
 * an access token: the BFF attaches it, and `X-Requested-With` lets the BFF's CSRF check tell a
 * same-origin page call from a cross-site form post.
 */
const authMiddleware: Middleware = {
  async onRequest({ request }) {
    if (!request.headers.has("X-Request-ID")) {
      requestCounter += 1;
      request.headers.set("X-Request-ID", `${crypto.randomUUID()}-${requestCounter}`);
    }
    const method = request.method.toUpperCase();
    if (method !== "GET" && method !== "HEAD" && !request.headers.has("X-Requested-With")) {
      request.headers.set("X-Requested-With", "accmis-bff");
    }
    return request;
  },
};

function browserBaseUrl(): string {
  return typeof window === "undefined" ? "http://localhost" : window.location.origin;
}

/** Browser client: same-origin `/api/v1`, forwarded by src/app/api/v1/[...path]/route.ts. */
export const api = createClient<ContractPaths>({ baseUrl: browserBaseUrl(), headers: { Accept: "application/json" } });
api.use(authMiddleware);

/** Server client for Server Components. Null when no backend is configured. */
export function createServerApi(): ReturnType<typeof createClient<ContractPaths>> | null {
  const base = internalApiBaseUrl();
  if (base === null) return null;
  return createClient<ContractPaths>({ baseUrl: base, headers: { Accept: "application/json" } });
}

// ------------------------------------------------------------------ outcomes
export type ApiFailure =
  | { kind: "network" }
  | { kind: "http"; status: number; problem: ProblemDetails | null; isProblemJson: boolean }
  | { kind: "schema" };

export type ApiResult<T> = { ok: true; data: T; response: Response } | { ok: false; failure: ApiFailure };

function isProblem(value: unknown): value is ProblemDetails {
  return typeof value === "object" && value !== null && ("detail" in value || "title" in value);
}

/** Wraps an openapi-fetch call: validates 2xx bodies, classifies failures, never throws (except aborts). */
export async function callApi<T>(
  run: () => Promise<{ data?: unknown; error?: unknown; response: Response }>,
  schema: z.ZodType<T>,
): Promise<ApiResult<T>> {
  let outcome: { data?: unknown; error?: unknown; response: Response };
  try {
    outcome = await run();
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    return { ok: false, failure: { kind: "network" } };
  }
  const { response } = outcome;
  if (!response.ok) {
    const contentType = response.headers.get("content-type") ?? "";
    return {
      ok: false,
      failure: {
        kind: "http",
        status: response.status,
        problem: isProblem(outcome.error) ? outcome.error : null,
        isProblemJson: contentType.includes("application/problem+json"),
      },
    };
  }
  const parsed = schema.safeParse(outcome.data);
  if (!parsed.success) return { ok: false, failure: { kind: "schema" } };
  return { ok: true, data: parsed.data, response };
}

/** A short, non-sensitive description of a failure for display. */
export function describeFailure(failure: ApiFailure): string {
  if (failure.kind === "network") return "network unreachable";
  if (failure.kind === "schema") return "unexpected response from server";
  const detail = failure.problem?.detail ?? failure.problem?.title;
  return detail ? `HTTP ${failure.status}: ${detail}` : `HTTP ${failure.status}`;
}

// ------------------------------------------------------------------ size limits
/** Huma v2 default `MaxBodyBytes` (core-go sets no override): 1 MiB per request body. */
export const SERVER_MAX_BODY_BYTES = 1024 * 1024;
/** Space reserved for the non-payload JSON fields of /evidence/seal. */
const SEAL_ENVELOPE_RESERVE_BYTES = 4096;
/** Largest raw file whose base64 encoding still fits the 1 MiB body: 4 * ceil(n / 3) <= budget. */
export const MAX_SEAL_RAW_BYTES = Math.floor((SERVER_MAX_BODY_BYTES - SEAL_ENVELOPE_RESERVE_BYTES) / 4) * 3;

/** UTF-8 size of a JSON request body, to enforce the server limit before sending. */
export function jsonBodyBytes(body: unknown): number {
  return new TextEncoder().encode(JSON.stringify(body)).byteLength;
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(0)} KiB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
}

/** Base64 in 32 KiB slices, so large buffers never overflow the call stack. */
export function bytesToBase64(bytes: Uint8Array): string {
  const CHUNK = 0x8000;
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += CHUNK) {
    binary += String.fromCharCode(...bytes.subarray(offset, offset + CHUNK));
  }
  return btoa(binary);
}

/** Base64 to bytes (for server-sent PNG tiles). */
export function base64ToBytes(base64: string): Uint8Array<ArrayBuffer> {
  const binary = atob(base64);
  const out = new Uint8Array(new ArrayBuffer(binary.length));
  for (let i = 0; i < binary.length; i += 1) out[i] = binary.charCodeAt(i);
  return out;
}

// ------------------------------------------------------------------ money (BigInt cents only)
const KES_PATTERN = /^(-)?(\d{1,15})(?:\.(\d{1,2}))?$/;

/**
 * Parses a decimal KES string ("24794270.00", "KES 1,250.5") into exact BigInt cents.
 * Returns null for anything that is not a plain amount with at most 2 decimal places: amounts are
 * never rounded or truncated silently.
 */
export function parseKesToCents(raw: string): bigint | null {
  const cleaned = raw.trim().replace(/^KES\s*/i, "").replace(/[,\s]/g, "");
  const match = KES_PATTERN.exec(cleaned);
  if (match === null) return null;
  const [, sign, whole, frac = ""] = match;
  const cents = BigInt(whole) * 100n + BigInt(frac.padEnd(2, "0"));
  return sign === "-" ? -cents : cents;
}

/** Formats cents as "KES 24,794,270.00". */
export function formatCentsToKes(cents: bigint): string {
  const negative = cents < 0n;
  const abs = negative ? -cents : cents;
  const whole = (abs / 100n).toString().replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  const frac = (abs % 100n).toString().padStart(2, "0");
  return `${negative ? "-" : ""}KES ${whole}.${frac}`;
}

/** Formats a server decimal string exactly; unparseable input is shown as received. */
export function formatKesExact(raw: string): string {
  const cents = parseKesToCents(raw);
  return cents === null ? raw : formatCentsToKes(cents);
}

/**
 * Mirrors core-go domain.GenerateSafeHarborSchedule: total > 0, 1..36 months, equal base
 * installments truncated to the cent, remainder cents on the final installment. A preview only;
 * the server's schedule is authoritative.
 */
export function computeSafeHarborCentsSchedule(totalCents: bigint, months: number, maxMonths = 120): bigint[] {
  if (totalCents <= 0n || !Number.isInteger(months) || months < 1 || months > maxMonths) return [];
  const count = BigInt(months);
  const base = totalCents / count;
  const schedule: bigint[] = Array.from({ length: months - 1 }, () => base);
  schedule.push(totalCents - base * (count - 1n));
  return schedule;
}

/** Formats cents as plain decimal string ("15000.00") for API comparison. */
export function formatCentsToPlainDecimal(cents: bigint): string {
  const negative = cents < 0n;
  const abs = negative ? -cents : cents;
  const whole = (abs / 100n).toString();
  const frac = (abs % 100n).toString().padStart(2, "0");
  return `${negative ? "-" : ""}${whole}.${frac}`;
}

export const workbenchCaseItemSchema = z.object({
  complaint_id: z.string().uuid(),
  acc_ref_number: z.string(),
  current_state: z.string(),
  security_tier: z.string(),
  office_region_id: z.string(),
  served_at: z.string().optional(),
  section53_due_at: z.string().optional(),
  coi_attestation_signed: z.boolean(),
  respondent_name: z.string().optional(),
  respondent_roll_number: z.string().optional(),
  is_demo: z.boolean(),
});
export type WorkbenchCaseItem = z.infer<typeof workbenchCaseItemSchema>;

export const workbenchCaseListSchema = z.object({
  cases: z.array(workbenchCaseItemSchema),
});

export const ihadrNoteItemSchema = z.object({
  note_id: z.string().uuid(),
  complaint_id: z.string().uuid(),
  mediator_officer_id: z.string().uuid(),
  session_date: z.string(),
  session_outcome: z.enum(["IN_PROGRESS", "SETTLED", "IMPASSE"]),
  settlement_offer_kes: z.string().optional(),
  note_text: z.string(),
  key_version: z.string(),
  created_by_sub: z.string(),
  created_at: z.string(),
  is_demo: z.boolean(),
});
export type IHADRNoteItem = z.infer<typeof ihadrNoteItemSchema>;

export const ihadrNoteListSchema = z.object({
  notes: z.array(ihadrNoteItemSchema),
});

export const advocateCaseSummarySchema = z.object({
  complaint_id: z.string().uuid(),
  acc_ref_number: z.string(),
  current_state: z.string(),
  served_at: z.string(),
  section53_due_at: z.string().optional(),
  is_demo: z.boolean(),
});
export type AdvocateCaseSummary = z.infer<typeof advocateCaseSummarySchema>;

export const advocateCaseListSchema = z.object({
  cases: z.array(advocateCaseSummarySchema),
});

export const advocateCaseDetailSchema = z.object({
  complaint_id: z.string().uuid(),
  acc_ref_number: z.string(),
  current_state: z.string(),
  served_at: z.string(),
  section53_due_at: z.string().optional(),
  server_time: z.string(),
  is_past_due: z.boolean(),
  counts: z.array(
    z.object({
      allegation_id: z.string().uuid(),
      count_number: z.number().int(),
      soppec_code: z.string(),
      claimed_currency: z.string(),
      claimed_amount: z.string(),
    }),
  ),
  alleged_principal_kes: z.string(),
  has_non_kes_counts: z.boolean(),
  narrative: z.object({
    status: z.enum(["REDACTED", "NOT_REQUIRED", "WITHHELD"]),
    text: z.string().optional(),
    replacement_count: z.number().int().optional(),
    withheld_reason: z.string().optional(),
  }),
  latest_reply_version: z.number().int(),
  safe_harbor_months: z.object({
    min_months: z.number().int(),
    max_months: z.number().int(),
    setting_status: z.string(),
  }),
  is_demo: z.boolean(),
});
export type AdvocateCaseDetail = z.infer<typeof advocateCaseDetailSchema>;

export const advocateReplyResponseSchema = z.object({
  reply_id: z.string().uuid(),
  complaint_id: z.string().uuid(),
  version: z.number().int(),
  is_late: z.boolean(),
  submitted_at: z.string(),
  section53_due_at: z.string().optional(),
  safe_harbor: z
    .object({
      proposal_id: z.string().uuid(),
      status: z.string(),
      total_kes: z.string(),
      months: z.number().int(),
      schedule_kes: z.array(z.string()),
      alleged_principal_kes: z.string(),
      total_differs_from_alleged_principal: z.boolean(),
    })
    .optional(),
});
export type AdvocateReplyResponse = z.infer<typeof advocateReplyResponseSchema>;

// ------------------------------------------------------------------ cached scorecard snapshot
/**
 * Shown only when the scorecard API fails, labelled "Cached snapshot, not live". Values are the
 * verified FY 2026/27 Q1 baseline (AGENTS.md R01; outreach counts match db/reference/003_kenya_baseline.sql).
 */
export const Q1_VERIFIED_FALLBACK_PERIOD = "FY 2026/27 Q1";
export const Q1_VERIFIED_FALLBACK: Scorecard = {
  active_running_files: 3433,
  walkin_counter_logs: 1243,
  total_registered_complaints: 416,
  cogs_requests_received: 105,
  cogs_approved_count: 97,
  cogs_denied_count: 8,
  ihadr_referred_count: 79,
  ihadr_settled_count: 21,
  ihadr_escalated_count: 58,
  total_recovered_kes: "24794270.00",
  dt_filings_count: 47,
  dt_total_dispositions: 49,
  active_suspensions_count: 3,
  active_strikeoffs_count: 1,
  outreach_events_count: 2,
  outreach_students_reached: 1330,
};
