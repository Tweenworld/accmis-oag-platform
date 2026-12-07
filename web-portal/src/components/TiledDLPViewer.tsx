"use client";

import { useCallback, useEffect, useRef, useState, type KeyboardEvent } from "react";
import { ChevronDown, ChevronLeft, ChevronRight, ChevronUp, ShieldAlert } from "lucide-react";
import { api, base64ToBytes, callApi, tileResponseSchema, type ApiFailure } from "../lib/api-client";
import { en, formatEat, type StringKey } from "../lib/i18n";

/*
 * Zero-download evidence viewer (R29, R42). Tiles are 512x512 PNGs watermarked by the vault on the
 * server; that watermark is the real control. Client-side blocking of save/print/copy shortcuts and
 * the context menu is a deterrent only, scoped to this viewer element (never the whole page).
 *
 * Each tile request has its own AbortController. Decoded tiles are kept in a bounded LRU cache of
 * object URLs (max 24) that are revoked on eviction, on document change and on unmount.
 */

const MAX_TILE_CACHE = 24;
const TILE_PX = 512;

interface TileMeta {
  totalPages: number;
  cols: number;
  rows: number;
}
interface CachedTile {
  url: string;
  meta: TileMeta;
}
type TileView = { status: "loading" } | { status: "ready"; tile: CachedTile } | { status: "error"; message: string };
type TileResult = { ok: true; tile: CachedTile } | { ok: false; message: string };

function failureMessage(failure: ApiFailure): string {
  if (failure.kind === "network") return en("dlp.error.unavailable");
  if (failure.kind === "schema") return en("dlp.error.other", { detail: "unexpected response" });
  const detail = failure.problem?.detail ?? failure.problem?.title ?? "";
  if (failure.status === 401) return en("dlp.error.401");
  if (failure.status === 403) {
    const key: StringKey = detail.includes("COI_ATTESTATION")
      ? "dlp.error.COI"
      : detail.includes("STEP_UP_MFA")
        ? "dlp.error.MFA"
        : detail.includes("ETHICAL_WALL")
          ? "dlp.error.WALL"
          : "dlp.error.403";
    return en(key);
  }
  if (failure.status === 404) return en("dlp.error.404");
  if (failure.status === 502 || failure.status === 503) return en("dlp.error.unavailable");
  return en("dlp.error.other", { detail: `HTTP ${failure.status}` });
}

/** Fetches one tile and turns it into an object URL. Never touches React state. */
async function fetchTile(
  complaintId: string,
  wormKey: string,
  page: number,
  tileX: number,
  tileY: number,
  signal: AbortSignal,
): Promise<TileResult | null> {
  let result;
  try {
    result = await callApi(
      () =>
        api.GET("/api/v1/workbench/complaints/{complaintId}/tiles", {
          params: { path: { complaintId }, query: { worm_key: wormKey, page, tile_x: tileX, tile_y: tileY } },
          signal,
          cache: "no-store",
        }),
      tileResponseSchema,
    );
  } catch {
    return null; // aborted
  }
  if (!result.ok) return { ok: false, message: failureMessage(result.failure) };
  const blob = new Blob([base64ToBytes(result.data.tile_png_base64)], { type: "image/png" });
  return {
    ok: true,
    tile: {
      url: URL.createObjectURL(blob),
      meta: { totalPages: result.data.total_pages, cols: result.data.grid_cols, rows: result.data.grid_rows },
    },
  };
}

export function TiledDLPViewer({
  complaintId,
  wormKey,
  viewerLabel,
}: {
  complaintId: string;
  wormKey: string;
  /** Who is viewing (token subject), repeated in the on-screen watermark overlay. */
  viewerLabel: string;
}) {
  const [page, setPage] = useState(1);
  const [tileX, setTileX] = useState(0);
  const [tileY, setTileY] = useState(0);
  const [meta, setMeta] = useState<TileMeta>({ totalPages: 1, cols: 1, rows: 1 });
  const [view, setView] = useState<TileView>({ status: "loading" });
  const [renderedAt] = useState(() => formatEat(Date.now()) ?? "");
  const cacheRef = useRef(new Map<string, CachedTile>());
  const canvasRef = useRef<HTMLCanvasElement>(null);

  // Revoke every cached URL when the document changes or the viewer unmounts.
  useEffect(() => {
    const cache = cacheRef.current;
    return () => {
      for (const tile of cache.values()) URL.revokeObjectURL(tile.url);
      cache.clear();
    };
  }, [complaintId, wormKey]);

  const remember = useCallback((key: string, tile: CachedTile) => {
    const cache = cacheRef.current;
    cache.delete(key);
    cache.set(key, tile);
    while (cache.size > MAX_TILE_CACHE) {
      const oldest = cache.keys().next().value;
      if (oldest === undefined) break;
      const evicted = cache.get(oldest);
      if (evicted !== undefined) URL.revokeObjectURL(evicted.url);
      cache.delete(oldest);
    }
  }, []);

  // Load the current tile: from the LRU cache, otherwise from the server. State is only applied in
  // promise callbacks, and a superseded request is aborted.
  useEffect(() => {
    const key = `${complaintId}|${wormKey}|${page}|${tileX}|${tileY}`;
    const controller = new AbortController();
    const cached = cacheRef.current.get(key);
    const pending: Promise<TileResult | null> =
      cached !== undefined
        ? Promise.resolve({ ok: true, tile: cached })
        : fetchTile(complaintId, wormKey, page, tileX, tileY, controller.signal);
    void pending.then((result) => {
      if (result === null || controller.signal.aborted) {
        if (result?.ok && cached === undefined) URL.revokeObjectURL(result.tile.url);
        return;
      }
      if (!result.ok) {
        setView({ status: "error", message: result.message });
        return;
      }
      remember(key, result.tile);
      setMeta(result.tile.meta);
      setView({ status: "ready", tile: result.tile });
    });
    return () => controller.abort();
  }, [complaintId, wormKey, page, tileX, tileY, remember]);

  // Draw the ready tile into the canvas (no <img>, so there is no "Save image as").
  useEffect(() => {
    if (view.status !== "ready") return undefined;
    const image = new Image();
    let cancelled = false;
    image.onload = () => {
      const context = canvasRef.current?.getContext("2d");
      if (cancelled || context == null) return;
      context.clearRect(0, 0, TILE_PX, TILE_PX);
      context.drawImage(image, 0, 0, TILE_PX, TILE_PX);
    };
    image.src = view.tile.url;
    return () => {
      cancelled = true;
      image.onload = null;
    };
  }, [view]);

  const go = (nextPage: number, x: number, y: number) => {
    setView({ status: "loading" });
    setPage(nextPage);
    setTileX(x);
    setTileY(y);
  };

  const canLeft = tileX > 0;
  const canRight = tileX < meta.cols - 1;
  const canUp = tileY > 0;
  const canDown = tileY < meta.rows - 1;

  // Deterrents scoped to this element only; the server-side watermark is authoritative.
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const key = event.key.toLowerCase();
    if ((event.ctrlKey || event.metaKey) && (key === "s" || key === "p" || key === "c")) {
      event.preventDefault();
      return;
    }
    const moves: Record<string, () => void> = {
      arrowleft: () => canLeft && go(page, tileX - 1, tileY),
      arrowright: () => canRight && go(page, tileX + 1, tileY),
      arrowup: () => canUp && go(page, tileX, tileY - 1),
      arrowdown: () => canDown && go(page, tileX, tileY + 1),
      pageup: () => page > 1 && go(page - 1, 0, 0),
      pagedown: () => page < meta.totalPages && go(page + 1, 0, 0),
    };
    const move = moves[key];
    if (move !== undefined) {
      event.preventDefault();
      move();
    }
  };

  const navButton = "touch-target-aaa inline-flex items-center justify-center rounded-lg border border-strong bg-surface disabled:opacity-60";

  return (
    <section aria-labelledby="dlp-title" data-print-hide className="space-y-3 rounded-xl border border-hairline bg-surface p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="dlp-title" className="inline-flex items-center gap-2 text-base font-bold">
          <ShieldAlert aria-hidden="true" className="h-5 w-5" />
          {en("dlp.title")}
        </h2>
        <div className="flex items-center gap-2">
          <button type="button" onClick={() => go(page - 1, 0, 0)} disabled={page <= 1} aria-label={en("dlp.prevPage")} className={navButton}>
            <ChevronLeft aria-hidden="true" className="h-5 w-5" />
          </button>
          <span className="tabular-kes text-sm font-semibold">{en("dlp.page", { page, total: meta.totalPages })}</span>
          <button
            type="button"
            onClick={() => go(page + 1, 0, 0)}
            disabled={page >= meta.totalPages}
            aria-label={en("dlp.nextPage")}
            className={navButton}
          >
            <ChevronRight aria-hidden="true" className="h-5 w-5" />
          </button>
        </div>
      </div>
      <p className="text-sm text-ink-2">{en("dlp.deterrent")}</p>

      <div
        role="group"
        tabIndex={0}
        aria-label={`${en("dlp.title")}. ${en("dlp.keyboard")}`}
        onKeyDown={onKeyDown}
        onContextMenu={(event) => event.preventDefault()}
        onCopy={(event) => event.preventDefault()}
        className="relative mx-auto aspect-square w-full max-w-[512px] select-none overflow-hidden rounded-lg border border-strong bg-elevated"
      >
        <canvas
          ref={canvasRef}
          width={TILE_PX}
          height={TILE_PX}
          role="img"
          aria-label={en("dlp.tileAlt", { page, x: tileX, y: tileY })}
          className={`h-full w-full ${view.status === "ready" ? "" : "invisible"}`}
        />
        {view.status !== "ready" && (
          <p role="status" className="absolute inset-0 flex items-center justify-center p-6 text-center text-sm font-semibold">
            {view.status === "loading" ? en("dlp.loading") : view.message}
          </p>
        )}
        {/* On-screen canary overlay; the authoritative watermark is burned in by the vault. */}
        <div aria-hidden="true" className="pointer-events-none absolute inset-0 flex items-center justify-center">
          <span className="-rotate-[30deg] whitespace-nowrap text-sm font-bold uppercase tracking-widest text-ink opacity-25">
            {en("dlp.watermark", { who: viewerLabel, time: renderedAt })}
          </span>
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-sm text-ink-2">
          {en("dlp.tile", { x: tileX + 1, y: tileY + 1, cols: meta.cols, rows: meta.rows })}
        </span>
        <div className="flex gap-1">
          <button type="button" onClick={() => go(page, tileX - 1, tileY)} disabled={!canLeft} aria-label={en("dlp.left")} className={navButton}>
            <ChevronLeft aria-hidden="true" className="h-5 w-5" />
          </button>
          <button type="button" onClick={() => go(page, tileX, tileY - 1)} disabled={!canUp} aria-label={en("dlp.up")} className={navButton}>
            <ChevronUp aria-hidden="true" className="h-5 w-5" />
          </button>
          <button type="button" onClick={() => go(page, tileX, tileY + 1)} disabled={!canDown} aria-label={en("dlp.down")} className={navButton}>
            <ChevronDown aria-hidden="true" className="h-5 w-5" />
          </button>
          <button type="button" onClick={() => go(page, tileX + 1, tileY)} disabled={!canRight} aria-label={en("dlp.right")} className={navButton}>
            <ChevronRight aria-hidden="true" className="h-5 w-5" />
          </button>
        </div>
      </div>
    </section>
  );
}
