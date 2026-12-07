import { useCallback, useEffect, useRef, useState } from "react";

/*
 * Clears in-memory personal data on shared devices after inactivity (citizen and counter screens).
 *
 * Deadline-based, not interval-counting: the deadline is an absolute timestamp, so a tab that was
 * throttled in the background, or a device that slept, still clears on time when it wakes.
 * Nothing is persisted; clearing simply resets the caller's React state via `onClear`.
 */

export const IDLE_TIMEOUT_MS = 10 * 60 * 1000;
export const IDLE_WARNING_MS = 60 * 1000;

const ACTIVITY_EVENTS = ["pointerdown", "keydown", "wheel", "touchstart"] as const;

export interface IdleClearState {
  /** Seconds until clearing while the warning is shown, otherwise null. */
  secondsLeft: number | null;
  /** True once data has been cleared, until `stayActive` dismisses the notice. */
  cleared: boolean;
  /** Call from the warning's "I am still here" button. */
  stayActive: () => void;
}

export function useIdleClear(onClear: () => void, enabled = true): IdleClearState {
  const [secondsLeft, setSecondsLeft] = useState<number | null>(null);
  const [cleared, setCleared] = useState(false);
  const deadlineRef = useRef(0);
  const onClearRef = useRef(onClear);

  useEffect(() => {
    onClearRef.current = onClear;
  }, [onClear]);

  const stayActive = useCallback(() => {
    deadlineRef.current = Date.now() + IDLE_TIMEOUT_MS;
    setSecondsLeft(null);
    setCleared(false);
  }, []);

  useEffect(() => {
    if (!enabled) return undefined;
    deadlineRef.current = Date.now() + IDLE_TIMEOUT_MS;

    const onActivity = () => {
      deadlineRef.current = Date.now() + IDLE_TIMEOUT_MS;
    };

    const tick = () => {
      const remaining = deadlineRef.current - Date.now();
      if (remaining <= 0) {
        onClearRef.current();
        setCleared(true);
        setSecondsLeft(null);
        deadlineRef.current = Date.now() + IDLE_TIMEOUT_MS;
        return;
      }
      setSecondsLeft(remaining <= IDLE_WARNING_MS ? Math.ceil(remaining / 1000) : null);
    };

    for (const name of ACTIVITY_EVENTS) window.addEventListener(name, onActivity, { passive: true });
    document.addEventListener("visibilitychange", tick);
    const timer = window.setInterval(tick, 1000);
    return () => {
      for (const name of ACTIVITY_EVENTS) window.removeEventListener(name, onActivity);
      document.removeEventListener("visibilitychange", tick);
      window.clearInterval(timer);
    };
  }, [enabled]);

  return { secondsLeft, cleared, stayActive };
}
