"use client";

import { useEffect, useRef, useState, useSyncExternalStore, type ChangeEvent } from "react";
import { ArrowDown, ArrowUp, Camera, FileUp, Trash2 } from "lucide-react";
import {
  MAX_SEAL_RAW_BYTES,
  api,
  bytesToBase64,
  callApi,
  describeFailure,
  formatBytes,
  sealResponseSchema,
  type SealResponse,
} from "../lib/api-client";
import { formatEat, getLanguage, getServerLanguage, subscribeLanguage, translator } from "../lib/i18n";
import { getServerStaffSession, getStaffSession, subscribeStaffSession } from "../lib/access-token";
import { StatusBadge } from "./StatusBadge";

/*
 * Client-side evidence stitching (R36) and s.106B sealing (R07).
 *
 * Photos are decoded with their EXIF orientation applied, downscaled, and re-encoded to JPEG on a
 * canvas. That strips location and camera metadata, and keeps the stitched PDF inside the server's
 * 1 MiB request limit. PDFs are copied page by page. pdf-lib is imported only when the user stitches.
 * Every preview object URL is revoked on removal and on unmount.
 */

const MAX_EDGE_PX = 1600;
const JPEG_QUALITY = 0.82;

interface StagedPage {
  id: string;
  name: string;
  kind: "image" | "pdf";
  bytes: Uint8Array<ArrayBuffer>;
  previewUrl: string | null;
}

async function normaliseImage(file: File): Promise<{ bytes: Uint8Array<ArrayBuffer>; blob: Blob }> {
  const bitmap = await createImageBitmap(file, { imageOrientation: "from-image" });
  try {
    const scale = Math.min(1, MAX_EDGE_PX / Math.max(bitmap.width, bitmap.height));
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(bitmap.width * scale));
    canvas.height = Math.max(1, Math.round(bitmap.height * scale));
    const context = canvas.getContext("2d");
    if (context === null) throw new Error("canvas unavailable");
    context.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
    const blob = await new Promise<Blob>((resolve, reject) =>
      canvas.toBlob((result) => (result ? resolve(result) : reject(new Error("encode failed"))), "image/jpeg", JPEG_QUALITY),
    );
    return { bytes: new Uint8Array(await blob.arrayBuffer()), blob };
  } finally {
    bitmap.close();
  }
}

export function MobileDocStitcher({ complaintRef, intakeChannel }: { complaintRef: string; intakeChannel: string }) {
  const t = translator(useSyncExternalStore(subscribeLanguage, getLanguage, getServerLanguage));
  const session = useSyncExternalStore(subscribeStaffSession, getStaffSession, getServerStaffSession);
  const [pages, setPages] = useState<StagedPage[]>([]);
  const [notices, setNotices] = useState<string[]>([]);
  const [sealing, setSealing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [receipt, setReceipt] = useState<SealResponse | null>(null);
  const urlsRef = useRef(new Set<string>());

  useEffect(() => {
    const urls = urlsRef.current;
    return () => {
      for (const url of urls) URL.revokeObjectURL(url);
      urls.clear();
    };
  }, []);

  const addFiles = async (event: ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(event.target.files ?? []);
    event.target.value = ""; // allow re-selecting the same file
    const added: StagedPage[] = [];
    const messages: string[] = [];
    for (const file of files) {
      try {
        if (file.type === "application/pdf") {
          added.push({
            id: crypto.randomUUID(),
            name: file.name,
            kind: "pdf",
            bytes: new Uint8Array(await file.arrayBuffer()),
            previewUrl: null,
          });
        } else if (file.type.startsWith("image/")) {
          const { bytes, blob } = await normaliseImage(file);
          const previewUrl = URL.createObjectURL(blob);
          urlsRef.current.add(previewUrl);
          added.push({ id: crypto.randomUUID(), name: file.name, kind: "image", bytes, previewUrl });
        } else {
          messages.push(t("evidence.unsupportedFile", { name: file.name }));
        }
      } catch {
        messages.push(t("evidence.readFailed", { name: file.name }));
      }
    }
    setNotices(messages);
    setReceipt(null);
    setPages((prev) => [...prev, ...added]);
  };

  const removePage = (id: string) => {
    setPages((prev) => {
      const page = prev.find((item) => item.id === id);
      if (page?.previewUrl) {
        URL.revokeObjectURL(page.previewUrl);
        urlsRef.current.delete(page.previewUrl);
      }
      return prev.filter((item) => item.id !== id);
    });
  };

  const movePage = (index: number, delta: -1 | 1) => {
    setPages((prev) => {
      const target = index + delta;
      if (target < 0 || target >= prev.length) return prev;
      const next = [...prev];
      [next[index], next[target]] = [next[target], next[index]];
      return next;
    });
  };

  const seal = async () => {
    setSealing(true);
    setError(null);
    try {
      const { PDFDocument } = await import("pdf-lib");
      const doc = await PDFDocument.create();
      for (const page of pages) {
        if (page.kind === "pdf") {
          const source = await PDFDocument.load(page.bytes);
          const copied = await doc.copyPages(source, source.getPageIndices());
          copied.forEach((item) => doc.addPage(item));
        } else {
          const image = await doc.embedJpg(page.bytes);
          doc.addPage([image.width, image.height]).drawImage(image, { x: 0, y: 0, width: image.width, height: image.height });
        }
      }
      const pdfBytes = await doc.save();
      if (pdfBytes.byteLength > MAX_SEAL_RAW_BYTES) {
        setError(t("evidence.tooLarge", { size: formatBytes(pdfBytes.byteLength), limit: formatBytes(MAX_SEAL_RAW_BYTES) }));
        return;
      }
      const result = await callApi(
        () =>
          api.POST("/api/v1/evidence/seal", {
            body: {
              complaint_or_helpform_ref: complaintRef,
              original_filename: "evidence_bundle.pdf",
              mime_type: "application/pdf",
              payload_base64: bytesToBase64(pdfBytes),
              intake_channel: intakeChannel,
              is_physical_original_returned: true,
            },
          }),
        sealResponseSchema,
      );
      if (result.ok) setReceipt(result.data);
      else setError(t("evidence.failed", { detail: describeFailure(result.failure) }));
    } catch {
      setError(t("evidence.failed", { detail: "the files could not be combined" }));
    } finally {
      setSealing(false);
    }
  };

  const inputClass =
    "touch-target-aaa inline-flex cursor-pointer items-center gap-2 rounded-lg border border-strong bg-surface px-4 text-base font-semibold text-ink focus-within:outline focus-within:outline-3 focus-within:outline-navy";

  return (
    <section aria-labelledby="evidence-title" className="space-y-4 rounded-xl border border-hairline bg-surface p-5">
      <h3 id="evidence-title" className="text-lg font-bold">
        {t("evidence.title")}
      </h3>
      <p className="text-base text-ink-2">{t("evidence.explain")}</p>
      <p className="text-base text-ink-2">{t("evidence.limit", { size: formatBytes(MAX_SEAL_RAW_BYTES) })}</p>

      <div className="flex flex-wrap gap-3">
        <label className={inputClass}>
          <Camera aria-hidden="true" className="h-5 w-5" />
          {t("evidence.camera")}
          <input type="file" accept="image/*" capture="environment" className="sr-only" onChange={(event) => void addFiles(event)} />
        </label>
        <label className={inputClass}>
          <FileUp aria-hidden="true" className="h-5 w-5" />
          {t("evidence.choose")}
          <input
            type="file"
            multiple
            accept="image/jpeg,image/png,image/webp,application/pdf"
            className="sr-only"
            onChange={(event) => void addFiles(event)}
          />
        </label>
      </div>

      {notices.length > 0 && (
        <ul className="space-y-1 text-base font-semibold text-crimson">
          {notices.map((notice) => (
            <li key={notice}>{notice}</li>
          ))}
        </ul>
      )}

      {pages.length > 0 && (
        <ol className="space-y-2">
          {pages.map((page, index) => (
            <li key={page.id} className="flex flex-wrap items-center gap-3 rounded-lg border border-hairline bg-canvas p-2">
              {page.previewUrl !== null ? (
                // Decorative thumbnail of a local object URL; the page name beside it is the label.
                <span
                  aria-hidden="true"
                  className="h-16 w-16 shrink-0 rounded border border-hairline bg-cover bg-center"
                  style={{ backgroundImage: `url("${page.previewUrl}")` }}
                />
              ) : (
                <span aria-hidden="true" className="flex h-16 w-16 items-center justify-center rounded border border-strong text-sm font-bold">
                  PDF
                </span>
              )}
              <span className="min-w-0 flex-1 break-words text-base">{t("evidence.page", { n: index + 1, name: page.name })}</span>
              <span className="flex gap-1">
                <button
                  type="button"
                  onClick={() => movePage(index, -1)}
                  disabled={index === 0}
                  aria-label={t("evidence.moveUp", { n: index + 1 })}
                  className="touch-target-aaa inline-flex items-center justify-center rounded-lg border border-strong disabled:opacity-60"
                >
                  <ArrowUp aria-hidden="true" className="h-5 w-5" />
                </button>
                <button
                  type="button"
                  onClick={() => movePage(index, 1)}
                  disabled={index === pages.length - 1}
                  aria-label={t("evidence.moveDown", { n: index + 1 })}
                  className="touch-target-aaa inline-flex items-center justify-center rounded-lg border border-strong disabled:opacity-60"
                >
                  <ArrowDown aria-hidden="true" className="h-5 w-5" />
                </button>
                <button
                  type="button"
                  onClick={() => removePage(page.id)}
                  aria-label={t("evidence.remove", { n: index + 1 })}
                  className="touch-target-aaa inline-flex items-center justify-center rounded-lg border border-strong"
                >
                  <Trash2 aria-hidden="true" className="h-5 w-5" />
                </button>
              </span>
            </li>
          ))}
        </ol>
      )}

      {session === null && <p className="text-base text-ink-2">{t("evidence.noToken")}</p>}

      <button
        type="button"
        onClick={() => void seal()}
        disabled={pages.length === 0 || sealing || session === null}
        className="touch-target-aaa rounded-lg bg-navy px-5 text-base font-semibold text-white disabled:opacity-60"
      >
        {sealing ? t("evidence.sealing") : t("evidence.seal")}
      </button>

      <div aria-live="polite">
        {error !== null && <p className="text-base font-semibold text-crimson">{error}</p>}
        {receipt !== null && (
          <div className="space-y-3 rounded-lg border border-hairline bg-canvas p-4">
            <StatusBadge state="valid" label={t("evidence.sealed")} />
            <dl className="grid gap-2 text-base sm:grid-cols-2">
              <div>
                <dt className="text-ink-2">{t("evidence.evidenceId")}</dt>
                <dd className="break-all font-mono">{receipt.evidence_id}</dd>
              </div>
              <div>
                <dt className="text-ink-2">{t("evidence.sealedAt")}</dt>
                <dd>{formatEat(receipt.sealed_at_utc) ?? receipt.sealed_at_utc}</dd>
              </div>
              <div className="sm:col-span-2">
                <dt className="text-ink-2">{t("evidence.digest")}</dt>
                <dd className="break-all font-mono">{receipt.sha256_digest}</dd>
              </div>
              {receipt.s106b_certificate_worm_key !== "" && (
                <div className="sm:col-span-2">
                  <dt className="text-ink-2">{t("evidence.certificate")}</dt>
                  <dd className="break-all font-mono">{receipt.s106b_certificate_worm_key}</dd>
                </div>
              )}
            </dl>
          </div>
        )}
      </div>
    </section>
  );
}
