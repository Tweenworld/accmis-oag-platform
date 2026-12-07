"use client";

import { useEffect, useState, useSyncExternalStore } from "react";
import { RefreshCw } from "lucide-react";
import { en } from "../lib/i18n";
import { subscribeStaffSession } from "../lib/access-token";
import {
  flushOfflineQueue,
  getOfflineCountServerSnapshot,
  getOfflineCountSnapshot,
  subscribeOfflineQueue,
  type FlushOutcome,
} from "../lib/offline-queue";
import { StatusBadge } from "./StatusBadge";

function subscribeOnline(callback: () => void): () => void {
  window.addEventListener("online", callback);
  window.addEventListener("offline", callback);
  return () => {
    window.removeEventListener("online", callback);
    window.removeEventListener("offline", callback);
  };
}

function describe(outcome: FlushOutcome): string {
  switch (outcome.status) {
    case "done":
      return en("sync.result", { synced: outcome.synced, left: outcome.remaining });
    case "no-token":
      return en("sync.needsToken");
    case "locked":
      return en("sync.blocked");
    default:
      return "";
  }
}

/** Online / offline pill with the pending offline-queue count (header, every page). */
export function DynamicIslandSync() {
  const online = useSyncExternalStore(subscribeOnline, () => navigator.onLine, () => true);
  const pending = useSyncExternalStore(subscribeOfflineQueue, getOfflineCountSnapshot, getOfflineCountServerSnapshot);
  const [syncing, setSyncing] = useState(false);
  const [message, setMessage] = useState("");

  // Automatic sync when the connection returns or a staff token is set. Records the server
  // rejected permanently are left for an explicit "Sync now".
  useEffect(() => {
    let cancelled = false;
    const attempt = () => {
      void flushOfflineQueue({ includeNeedsAttention: false }).then((outcome) => {
        if (!cancelled && outcome.status === "done" && outcome.synced > 0) setMessage(describe(outcome));
      });
    };
    window.addEventListener("online", attempt);
    const unsubscribe = subscribeStaffSession(attempt);
    attempt();
    return () => {
      cancelled = true;
      window.removeEventListener("online", attempt);
      unsubscribe();
    };
  }, []);

  const syncNow = async () => {
    setSyncing(true);
    try {
      setMessage(describe(await flushOfflineQueue({ includeNeedsAttention: true })));
    } finally {
      setSyncing(false);
    }
  };

  return (
    <div className="flex flex-wrap items-center gap-2" data-print-hide>
      {online ? (
        <StatusBadge
          state="online"
          label={pending > 0 ? `${en("status.online")} · ${en("status.queued", { count: pending })}` : en("status.online")}
        />
      ) : (
        <StatusBadge state="offline" label={en("status.offline", { count: pending })} />
      )}
      {online && pending > 0 && (
        <button
          type="button"
          onClick={() => void syncNow()}
          disabled={syncing}
          className="touch-target-aaa inline-flex items-center gap-2 rounded-lg border border-strong bg-surface px-3 text-sm font-semibold text-ink disabled:opacity-60"
        >
          <RefreshCw aria-hidden="true" className="h-4 w-4" />
          {syncing ? en("sync.syncing") : en("sync.now")}
        </button>
      )}
      <p role="status" aria-live="polite" className="text-sm text-ink-2">
        {message}
      </p>
    </div>
  );
}
