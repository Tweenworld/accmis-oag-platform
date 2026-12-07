import { openDB, type DBSchema, type IDBPDatabase } from "idb";
import { api, callApi, intakeResponseSchema, type IntakeRequest } from "./api-client";
import { getStaffToken, readTokenClaims } from "./access-token";

/*
 * Offline walk-in queue for counter terminals (R15).
 *
 * The counter tablet is treated as untrusted, shared storage:
 * - Only the fields the intake contract accepts are stored. No name, phone or ID number, which the
 *   API does not take anyway; the summary text is kept because it is the complaint itself.
 * - One X-Idempotency-Key UUID per record, reused on every retry.
 * - A record is deleted only after the server confirms it (2xx with a non-empty help_form_id).
 * - Flushes are serialized across tabs with navigator.locks; other tabs are told about changes over
 *   a BroadcastChannel so every pending count stays in sync.
 */

const DB_NAME = "accmis-regional-offline-v1";
const DB_VERSION = 2;
const STORE = "walkin_queue";
const LOCK_NAME = "accmis-offline-walkin-flush";
const CHANNEL_NAME = "accmis-offline-walkin";

export interface QueuedWalkIn {
  idempotencyKey: string;
  queuedAtIso: string;
  intake: Omit<IntakeRequest, "complainant_id_hash">;
  attempts: number;
  /** Short status text, never response bodies or personal data. */
  lastError: string | null;
  /** Permanent rejection (4xx): skipped by automatic sync, retried only by "Sync now". */
  needsAttention: boolean;
}

interface QueueSchema extends DBSchema {
  walkin_queue: {
    key: string;
    value: QueuedWalkIn;
    indexes: { "by-queued-at": string };
  };
}

let dbPromise: Promise<IDBPDatabase<QueueSchema>> | null = null;

function getDb(): Promise<IDBPDatabase<QueueSchema>> {
  if (dbPromise === null) {
    dbPromise = openDB<QueueSchema>(DB_NAME, DB_VERSION, {
      upgrade(db, oldVersion) {
        // v1 stored names and phone numbers the intake contract never accepted: drop it.
        if (oldVersion < 2 && db.objectStoreNames.contains(STORE)) db.deleteObjectStore(STORE);
        const store = db.createObjectStore(STORE, { keyPath: "idempotencyKey" });
        store.createIndex("by-queued-at", "queuedAtIso");
      },
    }).catch((err: unknown) => {
      dbPromise = null; // allow a later retry (for example after the user leaves private mode)
      throw err;
    });
  }
  return dbPromise;
}

// ------------------------------------------------------------------ external store (pending count)
let pendingCount = 0;
const countListeners = new Set<() => void>();
let channel: BroadcastChannel | null = null;

function emitCount(): void {
  for (const listener of countListeners) listener();
}

async function refreshCount(): Promise<void> {
  try {
    const db = await getDb();
    const next = await db.count(STORE);
    if (next !== pendingCount) {
      pendingCount = next;
      emitCount();
    }
  } catch {
    // Storage unavailable: the count stays as last known; enqueue reports the real error.
  }
}

function notifyOtherTabs(): void {
  channel?.postMessage("changed");
}

function ensureChannel(): void {
  if (channel !== null || typeof BroadcastChannel === "undefined") return;
  channel = new BroadcastChannel(CHANNEL_NAME);
  channel.onmessage = () => {
    void refreshCount();
  };
}

/** useSyncExternalStore subscribe: never sets React state; it only schedules a count refresh. */
export function subscribeOfflineQueue(listener: () => void): () => void {
  countListeners.add(listener);
  ensureChannel();
  void refreshCount();
  return () => {
    countListeners.delete(listener);
  };
}

export function getOfflineCountSnapshot(): number {
  return pendingCount;
}

export function getOfflineCountServerSnapshot(): number {
  return 0;
}

// ------------------------------------------------------------------ sync receipts
export interface SyncReceipt {
  idempotencyKey: string;
  helpFormId: string;
  syncedAtIso: string;
}

const receiptListeners = new Set<(receipt: SyncReceipt) => void>();

/** Lets a screen replace its temporary local id with the server-issued id once a record syncs. */
export function subscribeSyncReceipts(listener: (receipt: SyncReceipt) => void): () => void {
  receiptListeners.add(listener);
  return () => {
    receiptListeners.delete(listener);
  };
}

// ------------------------------------------------------------------ enqueue / flush
/** Resolves only after IndexedDB has committed the record; rejects if storage fails. */
export async function enqueueWalkIn(
  intake: QueuedWalkIn["intake"],
  idempotencyKey: string,
): Promise<QueuedWalkIn> {
  const db = await getDb();
  const entry: QueuedWalkIn = {
    idempotencyKey,
    queuedAtIso: new Date().toISOString(),
    intake,
    attempts: 0,
    lastError: null,
    needsAttention: false,
  };
  const tx = db.transaction(STORE, "readwrite");
  await tx.store.put(entry);
  await tx.done; // committed, not merely queued
  await refreshCount();
  notifyOtherTabs();
  return entry;
}

export type FlushOutcome =
  | { status: "done"; synced: number; remaining: number }
  | { status: "locked" | "no-token" | "offline" | "storage-error" };

export async function flushOfflineQueue(options: { includeNeedsAttention: boolean }): Promise<FlushOutcome> {
  if (typeof navigator === "undefined" || !navigator.onLine) return { status: "offline" };
  const token = getStaffToken();
  if (token === null) return { status: "no-token" };

  const run = async (): Promise<FlushOutcome> => {
    let db: IDBPDatabase<QueueSchema>;
    let items: QueuedWalkIn[];
    try {
      db = await getDb();
      items = await db.getAllFromIndex(STORE, "by-queued-at");
    } catch {
      return { status: "storage-error" };
    }
    const complainantIdHash = readTokenClaims(token)?.complainantIdHash ?? null;
    let synced = 0;

    for (const item of items) {
      if (item.needsAttention && !options.includeNeedsAttention) continue;

      if (complainantIdHash === null) {
        // core-go takes the complainant identity from the token; without it the server returns 403.
        await db.put(STORE, {
          ...item,
          attempts: item.attempts + 1,
          lastError: "token has no complainant identity",
          needsAttention: true,
        });
        continue;
      }

      const result = await callApi(
        () =>
          api.POST("/api/v1/complaints/intake", {
            body: { ...item.intake, complainant_id_hash: complainantIdHash },
            headers: { "X-Idempotency-Key": item.idempotencyKey },
          }),
        intakeResponseSchema,
      );

      if (result.ok && result.data.help_form_id !== "") {
        await db.delete(STORE, item.idempotencyKey);
        synced += 1;
        const receipt: SyncReceipt = {
          idempotencyKey: item.idempotencyKey,
          helpFormId: result.data.help_form_id,
          syncedAtIso: new Date().toISOString(),
        };
        for (const listener of receiptListeners) listener(receipt);
        continue;
      }

      let lastError = "crisis guard: not registered";
      let needsAttention = true;
      if (!result.ok) {
        const failure = result.failure;
        if (failure.kind === "network") {
          lastError = "network";
          needsAttention = false;
        } else if (failure.kind === "schema") {
          lastError = "unexpected response";
        } else {
          lastError = `HTTP ${failure.status}`;
          needsAttention = failure.status >= 400 && failure.status < 500 && failure.status !== 408 && failure.status !== 429;
        }
      }
      await db.put(STORE, { ...item, attempts: item.attempts + 1, lastError, needsAttention });
      if (!result.ok && result.failure.kind === "network") break; // connection dropped: stop for now
    }

    await refreshCount();
    notifyOtherTabs();
    return { status: "done", synced, remaining: pendingCount };
  };

  if ("locks" in navigator) {
    return navigator.locks.request(LOCK_NAME, { ifAvailable: true }, async (lock) =>
      lock === null ? { status: "locked" } : run(),
    );
  }
  return run();
}
