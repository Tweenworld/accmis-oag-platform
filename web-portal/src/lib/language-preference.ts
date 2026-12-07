"use client";

/*
 * Language preference for client-rendered copy.
 *
 * The interface is translated in the browser from src/lib/i18n.ts, so the source of truth for the
 * rendered language has to live where that rendering happens. The same non-personal preference is
 * mirrored into a first-party cookie (`accmis_lang`, one year) so a reload keeps the choice, and
 * `setLanguage` keeps `<html lang>` equal to the language actually on screen — which is what a
 * screen reader needs. Reading the cookie in a Server Component and rendering `lang` from it would
 * label English server HTML as Kiswahili until hydration, so the attribute is owned here instead.
 */

import { useEffect, useSyncExternalStore } from "react";
import { getLanguage, getServerLanguage, setLanguage, subscribeLanguage, type Lang } from "./i18n";

const COOKIE_NAME = "accmis_lang";
const ONE_YEAR_SECONDS = 60 * 60 * 24 * 365;

function readCookie(): Lang | null {
  const match = document.cookie.match(/(?:^|;\s*)accmis_lang=(en|sw|sheng)(?:;|$)/);
  return match === null ? null : (match[1] as Lang);
}

/** Applies a language choice for the session, the page and the next visit. */
export function chooseLanguage(lang: Lang): void {
  setLanguage(lang);
  try {
    document.cookie = `${COOKIE_NAME}=${lang}; Path=/; SameSite=Lax; Max-Age=${ONE_YEAR_SECONDS}`;
  } catch {
    // Cookie blocked: the choice still applies to this page.
  }
}

/** Current language, restored from the cookie once after mount. */
export function useLanguageChoice(): Lang {
  const lang = useSyncExternalStore(subscribeLanguage, getLanguage, getServerLanguage);
  useEffect(() => {
    const stored = readCookie();
    if (stored !== null && stored !== getLanguage()) setLanguage(stored);
  }, []);
  return lang;
}
