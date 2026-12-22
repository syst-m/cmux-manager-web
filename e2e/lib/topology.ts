/**
 * topology.ts — the URLs a run talks to, derived once and read from both ends.
 *
 * Three servers, three profiles — WP50's two (matrix G4) plus WP78's third:
 *
 *   - `BASE_URL` — the **local** profile: `server.sh` run with the default `E2E_AUTH`, the app
 *     group gated, the eleven legs' server. It is what `use.baseURL` points at and what every
 *     existing journey navigates through.
 *   - `OFF_BASE_URL` — the **off** profile: `server.sh` run with `E2E_AUTH=off` on `OFF_PORT`.
 *     The app group serves the SPA unauthenticated; this is the server the login *form* is
 *     fillable on, and the one a login-journey leg must target by absolute URL rather than by
 *     `baseURL` (the specs' relative navigations all resolve against the local server).
 *   - `OIDC_BASE_URL` — the **oidc** profile: `server.sh` run with `E2E_AUTH=oidc` on
 *     `OIDC_PORT`, the app group gated with its users sourced from the real issuer. This is the
 *     server 16-oidc-login walks a browser through the live login on, and it carries
 *     `OIDC_ISSUER` / `OIDC_REDIRECT_BASE` alongside — the two issuer-side URLs the spec and
 *     the server's config block agree on without either hardcoding the other's.
 *
 * Why this file exists at all: `playwright.config.ts` needs both URLs to start its two webServer
 * entries, and the next wave's login leg needs the off one. Playwright transpiles the config and
 * the specs through the same loader, so both can import this module — which is what keeps the
 * `E2E_PORT + 1` derivation in exactly one place. The config used to derive `PORT` inline; the
 * derivation did not move, it moved here so there is one of it.
 *
 * The env contract mirrors the script's: `E2E_PORT` / `E2E_OFF_PORT` / `E2E_OIDC_PORT` (all
 * overridable; the off port defaults to the primary + 1, the oidc port to the primary + 2),
 * `E2E_BASE_URL` / `E2E_OFF_BASE_URL` / `E2E_OIDC_BASE_URL` to point a profile at an
 * already-running server. The Makefile computes the same defaults and exports `E2E_OFF_PORT` and
 * `E2E_OIDC_PORT` explicitly before invoking Playwright, so its preflight port probe and the
 * config can never disagree about which port which profile owns.
 */

const HOST = '127.0.0.1';

/** The port the local-profile server binds. One source for `baseURL` and the server itself — the
 *  property the config header has always stated; `E2E_OFF_PORT` extends it to the second server. */
export const PORT = process.env.E2E_PORT ?? '8090';

/** The port the off-profile server binds: the primary port + 1 unless told otherwise. A worktree
 *  pinning E2E_PORT=8133 gets 8134 without having to know about it. */
export const OFF_PORT = process.env.E2E_OFF_PORT ?? String(Number(PORT) + 1);

/** The port the oidc-profile server binds (WP78): the primary port + 2 unless told otherwise.
 *  Same derivation, one step further — the worktree gets 8135 from E2E_PORT=8133. */
export const OIDC_PORT = process.env.E2E_OIDC_PORT ?? String(Number(PORT) + 2);

/** The local-profile server's base URL. */
export const BASE_URL = process.env.E2E_BASE_URL ?? `http://${HOST}:${PORT}`;

/** The off-profile server's base URL. A spec that navigates here is talking to the profile whose
 *  whole job is making the login form reachable — assert the form, not the 401 envelope. */
export const OFF_BASE_URL = process.env.E2E_OFF_BASE_URL ?? `http://${HOST}:${OFF_PORT}`;

/** The oidc-profile server's base URL (WP78). The server a real login is walked through: its
 *  `/login` 302s to the issuer and its `/login/callback` is where the code comes home. */
export const OIDC_BASE_URL = process.env.E2E_OIDC_BASE_URL ?? `http://${HOST}:${OIDC_PORT}`;

/** The issuer the oidc profile authenticates against (default: the deployment's freeidp).
 *  Both this module and `server.sh`'s config block default it to the same value — the harness's
 *  standing convention that the two ends of a run each compute the default once. */
export const OIDC_ISSUER = process.env.E2E_OIDC_ISSUER ?? 'https://10.10.111.140';

/** The redirect base the issuer accepts. freeidp validates redirect_uri against the client's
 *  registered URIs, and the registered pair is `https://10.10.111.144/login/callback` (the LB)
 *  and the cluster's own Service DNS name — no loopback. The spec's walk therefore reaches the
 *  app only through its own `/login` redirect and anchors its one visit to `/login/callback` at
 *  `OIDC_BASE_URL` (see 16-oidc-login). */
export const OIDC_REDIRECT_BASE = process.env.E2E_OIDC_REDIRECT_BASE ?? 'https://10.10.111.144';