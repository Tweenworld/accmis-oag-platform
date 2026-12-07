"use client";

import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { Mic, Square, Trash2 } from "lucide-react";
import { getLanguage, getServerLanguage, subscribeLanguage, translator } from "../lib/i18n";

/*
 * Local voice recorder (R11, partial). The recording stays in this tab for the citizen to listen
 * back before typing: no transcription endpoint exists in the API, and browser speech-to-text would
 * send audio off the device (KDPA s.48), so nothing is uploaded or transcribed here.
 *
 * Every object URL is revoked on reset and unmount; microphone tracks are stopped as soon as
 * recording ends or the component unmounts. The parent remounts it (via `key`) to clear it.
 */
export function VoiceIntakeRecorder() {
  const t = translator(useSyncExternalStore(subscribeLanguage, getLanguage, getServerLanguage));
  const [recording, setRecording] = useState(false);
  const [seconds, setSeconds] = useState(0);
  const [audioUrl, setAudioUrl] = useState<string | null>(null);
  const [error, setError] = useState<"mic" | "unsupported" | null>(null);

  const recorderRef = useRef<MediaRecorder | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  const urlRef = useRef<string | null>(null);
  const timerRef = useRef<number | null>(null);

  const stopTracks = () => {
    streamRef.current?.getTracks().forEach((track) => track.stop());
    streamRef.current = null;
  };

  const revokeUrl = () => {
    if (urlRef.current !== null) URL.revokeObjectURL(urlRef.current);
    urlRef.current = null;
  };

  useEffect(
    () => () => {
      if (timerRef.current !== null) window.clearInterval(timerRef.current);
      const recorder = recorderRef.current;
      if (recorder !== null && recorder.state !== "inactive") {
        recorder.ondataavailable = null;
        recorder.onstop = null;
        recorder.stop();
      }
      streamRef.current?.getTracks().forEach((track) => track.stop());
      if (urlRef.current !== null) URL.revokeObjectURL(urlRef.current);
    },
    [],
  );

  const start = async () => {
    setError(null);
    if (typeof MediaRecorder === "undefined" || !navigator.mediaDevices?.getUserMedia) {
      setError("unsupported");
      return;
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      streamRef.current = stream;
      const recorder = new MediaRecorder(stream);
      recorderRef.current = recorder;
      chunksRef.current = [];
      recorder.ondataavailable = (event) => {
        if (event.data.size > 0) chunksRef.current.push(event.data);
      };
      recorder.onstop = () => {
        stopTracks();
        const blob = new Blob(chunksRef.current, { type: recorder.mimeType || "audio/webm" });
        chunksRef.current = [];
        revokeUrl();
        const url = URL.createObjectURL(blob);
        urlRef.current = url;
        setAudioUrl(url);
      };
      recorder.start();
      setSeconds(0);
      setRecording(true);
      timerRef.current = window.setInterval(() => setSeconds((value) => value + 1), 1000);
    } catch {
      stopTracks();
      setError("mic");
    }
  };

  const stop = () => {
    if (timerRef.current !== null) window.clearInterval(timerRef.current);
    timerRef.current = null;
    recorderRef.current?.stop();
    setRecording(false);
  };

  const discard = () => {
    revokeUrl();
    setAudioUrl(null);
    setSeconds(0);
  };

  return (
    <section aria-labelledby="voice-title" className="space-y-3 rounded-xl border border-hairline bg-elevated p-4">
      <h3 id="voice-title" className="text-base font-bold">
        {t("voice.title")}
      </h3>
      <p className="text-base text-ink-2">{t("voice.explain")}</p>
      <div className="flex flex-wrap items-center gap-3">
        {recording ? (
          <button
            type="button"
            onClick={stop}
            className="touch-target-aaa inline-flex items-center gap-2 rounded-lg bg-navy px-4 text-base font-semibold text-white"
          >
            <Square aria-hidden="true" className="h-5 w-5" />
            <span className="tabular-kes">{t("voice.stop", { seconds })}</span>
          </button>
        ) : (
          <button
            type="button"
            onClick={() => void start()}
            className="touch-target-aaa inline-flex items-center gap-2 rounded-lg border border-strong bg-surface px-4 text-base font-semibold text-ink"
          >
            <Mic aria-hidden="true" className="h-5 w-5" />
            {t("voice.start")}
          </button>
        )}
        {recording && (
          <span role="status" className="text-base font-semibold">
            {t("voice.recording")}
          </span>
        )}
      </div>
      {error !== null && (
        <p className="text-base font-semibold text-crimson">{t(error === "mic" ? "voice.micError" : "voice.unsupported")}</p>
      )}
      {audioUrl !== null && (
        <div className="flex flex-wrap items-center gap-3">
          <audio controls src={audioUrl} aria-label={t("voice.playback")} className="max-w-full" />
          <button
            type="button"
            onClick={discard}
            className="touch-target-aaa inline-flex items-center gap-2 rounded-lg border border-strong bg-surface px-4 text-base font-semibold text-ink"
          >
            <Trash2 aria-hidden="true" className="h-5 w-5" />
            {t("voice.delete")}
          </button>
        </div>
      )}
    </section>
  );
}
