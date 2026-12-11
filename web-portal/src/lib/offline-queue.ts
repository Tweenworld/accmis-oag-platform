import { openDB, type DBSchema, type IDBPDatabase } from "idb";
import { api, callApi, intakeResponseSchema, type IntakeRequest } from "./api-client";

/*
 * Offline walk-in queue for counter terminals (R15).
 *
 * The counter tablet is treated as untrusted, shared storage:
 * - Only the fields the intake contract accepts are stored. No name, phone or ID number, which the
 *   API does not take anyway; the summary text is kept because it is the complaint itself.
 * - One X-Idempotency-Key UUID per record, reused on every retry.
 * - A record is deleted only after the server confirms it (2xx with a server-issued case reference).
 *   Intake needs no sign-in, so a queued record never waits for a token.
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
  intake: IntakeRequest;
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
  /** ACC/YYYY/NNNNN, issued by the server. */
  caseReference: string;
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
  | { status: "locked" | "offline" | "storage-error" };

export async function flushOfflineQueue(options: { includeNeedsAttention: boolean }): Promise<FlushOutcome> {
  if (typeof navigator === "undefined" || !navigator.onLine) return { status: "offline" };

  const run = async (): Promise<FlushOutcome> => {
    let db: IDBPDatabase<QueueSchema>;
    let items: QueuedWalkIn[];
    try {
      db = await getDb();
      items = await db.getAllFromIndex(STORE, "by-queued-at");
    } catch {
      return { status: "storage-error" };
    }
    let synced = 0;

    for (const item of items) {
      if (item.needsAttention && !options.includeNeedsAttention) continue;

      const result = await callApi(
        () =>
          api.POST("/api/v1/complaints/intake", {
            body: item.intake,
            params: { header: { "X-Idempotency-Key": item.idempotencyKey } },
          }),
        intakeResponseSchema,
      );

      if (result.ok) {
        // The server stored it (a crisis flag never blocks storage); the same key replays the same reference.
        await db.delete(STORE, item.idempotencyKey);
        synced += 1;
        const receipt: SyncReceipt = {
          idempotencyKey: item.idempotencyKey,
          caseReference: result.data.acc_ref_number,
          syncedAtIso: new Date().toISOString(),
        };
        for (const listener of receiptListeners) listener(receipt);
        continue;
      }

      const failure = result.failure;
      let lastError: string;
      let needsAttention: boolean;
      if (failure.kind === "network") {
        lastError = "network";
        needsAttention = false;
      } else if (failure.kind === "schema") {
        lastError = "unexpected response";
        needsAttention = true;
      } else {
        lastError = `HTTP ${failure.status}`;
        // 409: the same record is still being written by another request; retry later.
        const transient = [408, 409, 429].includes(failure.status) || failure.status >= 500;
        needsAttention = !transient;
      }
      await db.put(STORE, { ...item, attempts: item.attempts + 1, lastError, needsAttention });
      if (failure.kind === "network") break; // connection dropped: stop for now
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
