"use client";

import { useId, type ChangeEvent } from "react";
import { LANGS, translate, type Lang } from "../lib/i18n";
import { chooseLanguage, useLanguageChoice } from "../lib/language-preference";

/**
 * Language control for the public shell. A native `<select>`: one control, keyboard operable,
 * 48 px tall, no custom listbox to re-implement.
 */
export function LanguageSwitcher() {
  const id = useId();
  const lang = useLanguageChoice();

  const onChange = (event: ChangeEvent<HTMLSelectElement>) => {
    const next = LANGS.find((candidate) => candidate === event.target.value);
    if (next !== undefined) chooseLanguage(next as Lang);
  };

  return (
    <div className="flex items-center gap-2">
      <label htmlFor={id} className="sr-only">
        {translate(lang, "lang.label")}
      </label>
      <select
        id={id}
        value={lang}
        onChange={onChange}
        className="touch-target-aaa rounded-lg border border-strong bg-surface px-2 text-base font-semibold text-ink"
      >
        {LANGS.map((option) => (
          <option key={option} value={option}>
            {translate(lang, `lang.${option}`)}
          </option>
        ))}
      </select>
    </div>
  );
}
