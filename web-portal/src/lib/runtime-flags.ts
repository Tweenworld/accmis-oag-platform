/*
 * Build-time runtime flags in one neutral module.
 *
 * `DEMO_MODE` is a `NEXT_PUBLIC_` value, so it is safe to read in the browser and in Server
 * Components. `AUTH_BFF_ENABLED` is server-only: read it in Server Components / route handlers and
 * pass the result down as a prop. Both live here, outside every staff module, so a public route can
 * gate the staff entry point without importing staff or demo code.
 */

export const DEMO_MODE = process.env.NEXT_PUBLIC_DEMO_MODE === "true";

export const AUTH_BFF_ENABLED = process.env.AUTH_BFF_ENABLED === "true";
