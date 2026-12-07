/*
 * Live crisis safeguarding for intake text (R13), in this one shared module.
 *
 * The English and Kiswahili phrase lists mirror core-go domain/crisis_guard.go exactly, including
 * its matching rules: case-insensitive, runs of whitespace collapsed, and a match must not be glued
 * to another letter on either side. The Sheng phrases are a draft awaiting native-speaker review.
 *
 * This check only decides which help message to show. It never blocks typing or submission, and
 * the banner it drives never takes focus.
 */

export type CrisisKind = "SELF_HARM" | "VIOLENCE";

interface Phrase {
  readonly text: string;
  readonly kind: CrisisKind;
  readonly lang: "en" | "sw" | "sheng";
  readonly needsReview?: true;
}

const PHRASES: readonly Phrase[] = [
  // Self-harm: mirrors crisis_guard.go
  ...["kill myself", "commit suicide", "end my life", "want to die", "take my own life", "drink poison"].map(
    (text): Phrase => ({ text, kind: "SELF_HARM", lang: "en" }),
  ),
  ...["kujiua", "nitajiua", "nataka kufa", "kujitoa uhai", "kunywa sumu", "nimechoka kuishi"].map(
    (text): Phrase => ({ text, kind: "SELF_HARM", lang: "sw" }),
  ),
  // Violence: mirrors crisis_guard.go
  ...[
    "kill him",
    "kill her",
    "burn his office",
    "burn her office",
    "burn the office",
    "bomb the",
    "shoot the advocate",
    "hack him with a panga",
  ].map((text): Phrase => ({ text, kind: "VIOLENCE", lang: "en" })),
  ...["nitamuua", "tutamchoma", "kumkata na panga", "kupiga risasi", "kuchoma ofisi"].map(
    (text): Phrase => ({ text, kind: "VIOLENCE", lang: "sw" }),
  ),
  // Sheng: draft, not in the server list yet; awaiting native-speaker review.
  { text: "kujimaliza", kind: "SELF_HARM", lang: "sheng", needsReview: true },
  { text: "nitajimaliza", kind: "SELF_HARM", lang: "sheng", needsReview: true },
];

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function compile(kind: CrisisKind): RegExp {
  const alternatives = PHRASES.filter((phrase) => phrase.kind === kind)
    .map((phrase) => escapeRegExp(phrase.text).replace(/ /g, "\\s+"))
    .join("|");
  // Not preceded or followed by a letter (Unicode-aware), like the server's IsLetter check.
  return new RegExp(`(?<!\\p{L})(?:${alternatives})(?!\\p{L})`, "iu");
}

const SELF_HARM = compile("SELF_HARM");
const VIOLENCE = compile("VIOLENCE");

/**
 * Returns the crisis signal whose phrase appears earliest in the text, or null. The server's
 * single-pass Aho-Corasick scan also reports the first match by position.
 */
export function detectCrisis(text: string): CrisisKind | null {
  if (text.length === 0) return null;
  const selfHarm = SELF_HARM.exec(text);
  const violence = VIOLENCE.exec(text);
  if (selfHarm === null && violence === null) return null;
  if (violence === null) return "SELF_HARM";
  if (selfHarm === null) return "VIOLENCE";
  return selfHarm.index <= violence.index ? "SELF_HARM" : "VIOLENCE";
}

/** Number of phrases still awaiting native-speaker review (reported, not shown to users). */
export const CRISIS_PHRASES_NEEDING_REVIEW = PHRASES.filter((phrase) => phrase.needsReview).length;
