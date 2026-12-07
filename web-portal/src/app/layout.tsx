import type { Metadata, Viewport } from "next";
import type { ReactNode } from "react";
import "../styles/tokens.css";
import { en } from "../lib/i18n";

/*
 * Root layout: document only. No header, navigation, staff or demo code — the two zone shells own
 * their chrome. `lang` starts as "en" because the server-rendered copy is English; the language
 * store then applies the visitor's saved choice and keeps <html lang> equal to the visible text
 * (see src/lib/language-preference.ts for why the attribute is not set from a cookie here).
 */

export const metadata: Metadata = {
  title: "ACCMIS · Advocates Complaints Commission",
  description: en("app.org"),
};

export const viewport: Viewport = {
  width: "device-width",
  initialScale: 1,
  viewportFit: "cover",
};

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <body className="min-h-screen bg-canvas text-ink">
        <a
          href="#main"
          className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-50 focus:rounded-lg focus:bg-navy focus:px-4 focus:py-3 focus:text-base focus:font-bold focus:text-white"
        >
          {en("app.skip")}
        </a>
        {children}
      </body>
    </html>
  );
}
