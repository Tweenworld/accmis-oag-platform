import net from "node:net";

interface ValkeyConfig {
  host: string;
  port: number;
  password: string;
}

function getValkeyConfig(): ValkeyConfig {
  const raw = (process.env.VALKEY_ADDR ?? "valkey:6379").trim();
  const idx = raw.lastIndexOf(":");
  const host = idx > 0 ? raw.slice(0, idx) : raw;
  const port = idx > 0 ? Number.parseInt(raw.slice(idx + 1), 10) || 6379 : 6379;
  const password = process.env.VALKEY_PASSWORD ?? "";
  return { host, port, password };
}

function encodeCommand(args: string[]): Buffer {
  const parts: Buffer[] = [Buffer.from(`*${args.length}\r\n`, "utf8")];
  for (const arg of args) {
    const buf = Buffer.from(arg, "utf8");
    parts.push(Buffer.from(`$${buf.length}\r\n`, "utf8"), buf, Buffer.from("\r\n", "utf8"));
  }
  return Buffer.concat(parts);
}

type RespValue = string | number | null | RespValue[];

function parseResp(buf: Buffer, offset = 0): { value: RespValue; next: number } | null {
  if (offset >= buf.length) return null;
  const prefix = String.fromCharCode(buf[offset]);
  const lineEnd = buf.indexOf("\r\n", offset);
  if (lineEnd === -1) return null;
  const line = buf.subarray(offset + 1, lineEnd).toString("utf8");

  if (prefix === "+" || prefix === ":") {
    return {
      value: prefix === ":" ? Number.parseInt(line, 10) : line,
      next: lineEnd + 2,
    };
  }
  if (prefix === "-") {
    throw new Error(`Valkey error: ${line}`);
  }
  if (prefix === "$") {
    const len = Number.parseInt(line, 10);
    if (len === -1) return { value: null, next: lineEnd + 2 };
    const start = lineEnd + 2;
    const end = start + len;
    if (buf.length < end + 2) return null;
    return { value: buf.subarray(start, end).toString("utf8"), next: end + 2 };
  }
  if (prefix === "*") {
    const count = Number.parseInt(line, 10);
    if (count === -1) return { value: null, next: lineEnd + 2 };
    let cursor = lineEnd + 2;
    const items: RespValue[] = [];
    for (let i = 0; i < count; i++) {
      const item = parseResp(buf, cursor);
      if (!item) return null;
      items.push(item.value);
      cursor = item.next;
    }
    return { value: items, next: cursor };
  }
  throw new Error(`Unexpected RESP prefix: ${prefix}`);
}

export async function valkeyCommand(args: string[]): Promise<RespValue> {
  const { host, port, password } = getValkeyConfig();
  const commands: string[][] = password ? [["AUTH", password], args] : [args];

  return new Promise<RespValue>((resolve, reject) => {
    const socket = net.createConnection({ host, port });
    socket.setTimeout(3000);
    let buffer: Buffer = Buffer.alloc(0);
    let settled = false;

    const finish = (err: Error | null, value?: RespValue) => {
      if (settled) return;
      settled = true;
      socket.destroy();
      if (err) reject(err);
      else resolve(value ?? null);
    };

    socket.on("timeout", () => finish(new Error("Valkey connection timed out")));
    socket.on("error", (err) => finish(err));
    socket.on("connect", () => {
      for (const cmd of commands) {
        socket.write(encodeCommand(cmd));
      }
    });
    socket.on("data", (chunk: Buffer) => {
      buffer = Buffer.concat([buffer, chunk]);
      try {
        let offset = 0;
        let last: RespValue = null;
        for (let i = 0; i < commands.length; i++) {
          const parsed = parseResp(buffer, offset);
          if (!parsed) return; // wait for more bytes
          last = parsed.value;
          offset = parsed.next;
        }
        finish(null, last);
      } catch (err) {
        finish(err instanceof Error ? err : new Error(String(err)));
      }
    });
  });
}

export async function valkeyGet(key: string): Promise<string | null> {
  const res = await valkeyCommand(["GET", key]);
  return typeof res === "string" ? res : null;
}

export async function valkeySetEx(key: string, ttlSeconds: number, value: string): Promise<void> {
  await valkeyCommand(["SET", key, value, "EX", String(Math.max(1, Math.floor(ttlSeconds)))]);
}

export async function valkeySetNxPx(key: string, value: string, ttlMs: number): Promise<boolean> {
  const res = await valkeyCommand(["SET", key, value, "NX", "PX", String(Math.max(100, Math.floor(ttlMs)))]);
  return res === "OK";
}

export async function valkeyDel(key: string): Promise<void> {
  await valkeyCommand(["DEL", key]);
}

export async function valkeyIncrWindow(key: string, windowSeconds: number): Promise<number> {
  const count = await valkeyCommand(["INCR", key]);
  const n = typeof count === "number" ? count : 1;
  if (n === 1) {
    await valkeyCommand(["EXPIRE", key, String(Math.max(1, Math.floor(windowSeconds)))]);
  }
  return n;
}
