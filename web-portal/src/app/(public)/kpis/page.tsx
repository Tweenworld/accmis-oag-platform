import { connection } from "next/server";
import {
  Q1_VERIFIED_FALLBACK,
  Q1_VERIFIED_FALLBACK_PERIOD,
  createServerApi,
  formatKesExact,
  scorecardKpiSchema,
  scorecardSchema,
  type CountyCell,
  type Scorecard,
} from "../../../lib/api-client";
import { KENYA_COUNTIES, en, formatEat, isStringKey } from "../../../lib/i18n";
import { StatusBadge } from "../../../components/StatusBadge";

/*
 * Server Component. GET /api/v1/executive/scorecard is public; core-go sends every county and
 * category cell through the vault's k>=5 scrubber and answers 503 rather than unscrubbed data.
 * It is fetched on the server against INTERNAL_API_URL with cache: "no-store". The cached
 * snapshot appears only when the call fails, clearly labelled, and never shows county cells.
 */

type Loaded =
  | { live: true; kpis: Scorecard; asOf: string; includesDemoData: boolean; counties: CountyCell[]; suppressed: number }
  | { live: false; kpis: Scorecard };

const KPI_KEYS = Object.keys(scorecardKpiSchema.shape) as (keyof Scorecard)[];

async function loadScorecard(): Promise<Loaded> {
  const fallback: Loaded = { live: false, kpis: Q1_VERIFIED_FALLBACK };
  const client = createServerApi();
  if (client === null) return fallback;
  try {
    const { data, response } = await client.GET("/api/v1/executive/scorecard", {
      cache: "no-store",
      signal: AbortSignal.timeout(5000),
    });
    if (!response.ok) return fallback;
    const parsed = scorecardSchema.safeParse(data);
    if (!parsed.success) return fallback;
    const { as_of, includes_demo_data, county_cells, scrub_suppressed_cells, ...kpis } = parsed.data;
    return {
      live: true,
      kpis,
      asOf: as_of,
      includesDemoData: includes_demo_data === true,
      counties: county_cells ?? [],
      suppressed: scrub_suppressed_cells,
    };
  } catch {
    return fallback;
  }
}

function labelFor(key: string): string {
  const candidate = `kpi.${key}`;
  return isStringKey(candidate) ? en(candidate) : key;
}

const INTEGER_FORMAT = new Intl.NumberFormat("en-KE");

function formatValue(key: string, value: number | string): string {
  if (typeof value === "string") return key.endsWith("_kes") ? formatKesExact(value) : value;
  return INTEGER_FORMAT.format(value);
}

function countyName(cell: CountyCell): string {
  return KENYA_COUNTIES.find((county) => county.code === cell.county_code)?.name ?? cell.county_name ?? String(cell.county_code);
}

export default async function ScorecardPage() {
  await connection(); // always request-time, even if no backend was configured at build time
  const loaded = await loadScorecard();
  const entries = KPI_KEYS.map((key) => [key, loaded.kpis[key]] as const);

  /*
   * The contract carries no "headline" marker, so the first four are chosen for what a reader needs
   * first: the size of the open caseload, money recovered, certificates approved, and complaints
   * settled through mediation. Everything else is in the table; the count comes from the response.
   */
  const headlineKeys: (keyof Scorecard)[] = ["active_running_files", "total_recovered_kes", "cogs_approved_count", "ihadr_settled_count"];
  const headline = entries.filter(([key]) => headlineKeys.includes(key));
  const rest = entries.filter(([key]) => !headlineKeys.includes(key));
  const asOf = loaded.live ? formatEat(loaded.asOf) : null;

  return (
    <div className="space-y-6">
      <header className="flex flex-wrap items-end justify-between gap-4 border-b border-hairline pb-4">
        <div className="space-y-1">
          <h1 className="text-3xl font-bold tracking-tight">{en("kpis.title")}</h1>
          <p className="text-base text-ink-2">{en("kpis.subtitle")}</p>
          {asOf !== null && <p className="text-base font-semibold">{en("kpis.asOf", { time: asOf })}</p>}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {loaded.live ? (
            <>
              <StatusBadge state="online" label={en("kpis.live")} />
              {loaded.includesDemoData && <StatusBadge state="pending" label={en("kpis.demo")} />}
            </>
          ) : (
            <StatusBadge state="pending" label={en("kpis.cached", { period: Q1_VERIFIED_FALLBACK_PERIOD })} />
          )}
        </div>
      </header>

      {!loaded.live && <p className="text-base">{en("kpis.cachedReason")}</p>}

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

      {loaded.live && loaded.counties.length > 0 && (
        <section aria-labelledby="kpis-counties" className="space-y-3">
          <h2 id="kpis-counties" className="text-2xl font-bold">
            {en("kpis.counties.title")}
          </h2>
          <p className="text-base">{en("kpis.counties.note", { count: loaded.suppressed })}</p>
          <table className="w-full border-collapse text-left text-base">
            <caption className="sr-only">{en("kpis.counties.caption")}</caption>
            <thead>
              <tr className="border-b border-strong">
                <th scope="col" className="py-2 pr-4 font-bold">
                  {en("kpis.counties.county")}
                </th>
                <th scope="col" className="py-2 text-right font-bold">
                  {en("kpis.counties.complaints")}
                </th>
              </tr>
            </thead>
            <tbody>
              {loaded.counties.map((cell) => (
                <tr key={cell.county_code} className="border-b border-hairline">
                  <th scope="row" className="py-2 pr-4 font-semibold text-ink-2">
                    {countyName(cell)}
                  </th>
                  <td className="tabular-kes py-2 text-right font-semibold">
                    {cell.suppressed || cell.complaint_count === null
                      ? en("kpis.counties.hidden")
                      : INTEGER_FORMAT.format(cell.complaint_count)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
    </div>
  );
}
