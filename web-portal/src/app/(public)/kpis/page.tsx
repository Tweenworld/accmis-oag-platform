import { connection } from "next/server";
import {
  Q1_VERIFIED_FALLBACK,
  Q1_VERIFIED_FALLBACK_PERIOD,
  createServerApi,
  formatKesExact,
  scorecardSchema,
  type Scorecard,
} from "../../../lib/api-client";
import { en, isStringKey } from "../../../lib/i18n";
import { StatusBadge } from "../../../components/StatusBadge";

/*
 * Server Component. core-go registers GET /api/v1/executive/scorecard without a token, so it is
 * fetched on the server against INTERNAL_API_URL with cache: "no-store". Every field the API
 * returns is shown; the cached snapshot appears only when the call fails, clearly labelled.
 */

async function loadScorecard(): Promise<{ data: Scorecard; live: boolean }> {
  const client = createServerApi();
  if (client === null) return { data: Q1_VERIFIED_FALLBACK, live: false };
  try {
    const { data, response } = await client.GET("/api/v1/executive/scorecard", {
      cache: "no-store",
      signal: AbortSignal.timeout(5000),
    });
    if (!response.ok) return { data: Q1_VERIFIED_FALLBACK, live: false };
    const parsed = scorecardSchema.safeParse(data);
    if (!parsed.success || Object.keys(parsed.data).length === 0) return { data: Q1_VERIFIED_FALLBACK, live: false };
    return { data: parsed.data, live: true };
  } catch {
    return { data: Q1_VERIFIED_FALLBACK, live: false };
  }
}

/** Unknown fields from a newer API are still shown, under their raw field name. */
function labelFor(key: string): string {
  const candidate = `kpi.${key}`;
  return isStringKey(candidate) ? en(candidate) : key;
}

const INTEGER_FORMAT = new Intl.NumberFormat("en-KE");

function formatValue(key: string, value: number | string): string {
  if (typeof value === "string") return key.endsWith("_kes") ? formatKesExact(value) : value;
  return INTEGER_FORMAT.format(value);
}

export default async function ScorecardPage() {
  await connection(); // always request-time, even if no backend was configured at build time
  const { data, live } = await loadScorecard();
  const entries = Object.entries(data);

  /*
   * The contract carries no "headline" marker, so the first four are chosen for what a reader needs
   * first: the size of the open caseload, money recovered, certificates approved, and complaints
   * settled through mediation. Everything the API returns is still rendered: the rest in the table,
   * and the total comes from the response, never a literal.
   */
  const headlineKeys = ["active_running_files", "total_recovered_kes", "cogs_approved_count", "ihadr_settled_count"];
  const headline = entries.filter(([key]) => headlineKeys.includes(key));
  const rest = entries.filter(([key]) => !headlineKeys.includes(key));

  return (
    <div className="space-y-6">
      <header className="flex flex-wrap items-end justify-between gap-4 border-b border-hairline pb-4">
        <div className="space-y-1">
          <h1 className="text-3xl font-bold tracking-tight">{en("kpis.title")}</h1>
          <p className="text-base text-ink-2">{en("kpis.subtitle")}</p>
        </div>
        {live ? (
          <StatusBadge state="online" label={en("kpis.live")} />
        ) : (
          <StatusBadge state="pending" label={en("kpis.cached", { period: Q1_VERIFIED_FALLBACK_PERIOD })} />
        )}
      </header>

      {!live && <p className="text-base">{en("kpis.cachedReason")}</p>}

      <dl className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        {headline.map(([key, value]) => (
          <div key={key} className="rounded-xl border border-hairline bg-surface p-4">
            <dt className="text-sm font-semibold text-ink-2">{labelFor(key)}</dt>
            <dd className="tabular-kes mt-2 text-2xl font-bold">{formatValue(key, value)}</dd>
          </div>
        ))}
      </dl>

      <p className="text-base font-semibold">{en("kpis.count", { count: entries.length })}</p>

      {rest.length > 0 && (
        <table className="w-full border-collapse text-left text-base">
          <caption className="sr-only">{en("kpis.tableCaption")}</caption>
          <thead>
            <tr className="border-b border-strong">
              <th scope="col" className="py-2 pr-4 font-bold">
                {en("kpis.columnIndicator")}
              </th>
              <th scope="col" className="py-2 text-right font-bold">
                {en("kpis.columnValue")}
              </th>
            </tr>
          </thead>
          <tbody>
            {rest.map(([key, value]) => (
              <tr key={key} className="border-b border-hairline">
                <th scope="row" className="py-2 pr-4 font-semibold text-ink-2">
                  {labelFor(key)}
                </th>
                <td className="tabular-kes py-2 text-right font-semibold">{formatValue(key, value)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
