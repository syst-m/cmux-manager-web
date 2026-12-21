/**
 * topology.ts — the URLs a run talks to, derived once and read from both ends.
 *
 * Two servers, two profiles (WP50, matrix G4):
 *
 *   - `BASE_URL` — the **local** profile: `server.sh` run with the default `E2E_AUTH`, the app
 *     group gated, the eleven legs' server. It is what `use.baseURL` points at and what every
 *     existing journey navigates through.
 *   - `OFF_BASE_URL` — the **off** profile: `server.sh` run with `E2E_AUTH=off` on `OFF_PORT`.
 *     The app group serves the SPA unauthenticated; this is the server the login *form* is
 *     fillable on, and the one a login-journey leg must target by absolute URL rather than by
 *     `baseURL` (the specs' relative navigations all resolve against the local server).
 *
 * Why this file exists at all: `playwright.config.ts` needs both URLs to start its two webServer
 * entries, and the next wave's login leg needs the off one. Playwright transpiles the config and
 * the specs through the same loader, so both can import this module — which is what keeps the
 * `E2E_PORT + 1` derivation in exactly one place. The config used to derive `PORT` inline; the
 * derivation did not move, it moved here so there is one of it.
 *
 * The env contract mirrors the script's: `E2E_PORT` / `E2E_OFF_PORT` (both overridable; the off
 * port defaults to the primary port + 1), `E2E_BASE_URL` / `E2E_OFF_BASE_URL` to point a profile
 * at an already-running server. The Makefile computes the same default and exports `E2E_OFF_PORT`
 * explicitly before invoking Playwright, so its preflight port probe and the config can never
 * disagree about which port the off profile owns.
 */

const HOST = '127.0.0.1';

/** The port the local-profile server binds. One source for `baseURL` and the server itself — the
 *  property the config header has always stated; `E2E_OFF_PORT` extends it to the second server. */
export const PORT = process.env.E2E_PORT ?? '8090';

/** The port the off-profile server binds: the primary port + 1 unless told otherwise. A worktree
 *  pinning E2E_PORT=8133 gets 8134 without having to know about it. */
export const OFF_PORT = process.env.E2E_OFF_PORT ?? String(Number(PORT) + 1);

/** The local-profile server's base URL. */
export const BASE_URL = process.env.E2E_BASE_URL ?? `http://${HOST}:${PORT}`;

/** The off-profile server's base URL. A spec that navigates here is talking to the profile whose
 *  whole job is making the login form reachable — assert the form, not the 401 envelope. */
export const OFF_BASE_URL = process.env.E2E_OFF_BASE_URL ?? `http://${HOST}:${OFF_PORT}`;