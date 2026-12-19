/**
 * 10-settings — the last leg, and the only page that reports on the harness itself.
 *
 * Settings renders three cards: who you are (from the session), the build the binary reports, and the
 * metrics proxy's health. All three are read from endpoints the page itself calls, so the leg can
 * compare each rendered value with the endpoint's body — the same cross-check the earlier legs do on
 * the fleet, applied to the deployment's own self-report. The version string is the interesting one:
 * it comes from `internal/api/version.go`, compiled into the binary that serves the SPA, so the page
 * cannot show a version the running artifact does not have.
 *
 * The metrics proxy is the honest half again: the harness sets `prometheus.base_url` to a Prometheus
 * that is not running, so `GET /api/v1/query?query=prometheus_build_info` answers 422
 * `validation_failed` (the collector's allowlist rejects the query before the proxy is even reached),
 * and the card renders `unreachable` with the error panel underneath.
 */

import { expect, test } from '@playwright/test';
import { callApi, open, apiBody, type MeBody } from '../lib/session';

interface VersionBody {
  version: string;
  commit: string;
}

interface QueryBody {
  result?: unknown[];
  degraded?: { reason?: string; checkedAt?: string };
}

test.describe('10-settings', () => {
  test('the You card renders the identity the session endpoint returned', async ({ page }) => {
    await open(page, '/settings');
    await expect(page.locator('.page-head h1')).toHaveText('Settings');
    await expect(page.locator('.detail-grid .card-head h3')).toHaveText(['You', 'Appearance', 'This deployment']);

    // The page reads the store App filled from GET /api/v1/me; the leg reads the same endpoint and
    // compares, so a projection that drifts (a field renamed, a role mapped differently) fails here.
    const me = await apiBody<MeBody>(page, '/api/v1/me');
    const you = page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^You$/ }) });
    await expect(you.locator('.kv .k')).toHaveText(['username', 'role', 'source', 'tokens']);
    await expect(you.locator('.kv .v')).toHaveText([me.username, me.role, me.source, String(me.tokenCount ?? 0)]);
    expect(me.username).toBeTruthy();
    expect(me.source, 'local login reports source=local').toBe('local');

    // The oidc-only footnote must not appear for a local session (Settings.tsx:55's condition).
    await expect(you.locator('p.hint')).toHaveCount(0);
  });

  test('the deployment card reports the binary\'s version and the metrics proxy\'s failure', async ({ page }) => {
    await open(page, '/settings');
    const card = page.locator('.card', { has: page.locator('.card-head h3', { hasText: 'This deployment' }) });

    // Version: the exact string the page composes (`version (commit[:7])`), built from the endpoint.
    const version = await apiBody<VersionBody>(page, '/api/v1/version');
    await expect(card.locator('.kv .k')).toHaveText(['version', 'metrics proxy']);
    await expect(card.locator('.kv .v').nth(0)).toHaveText(`${version.version} (${version.commit.slice(0, 7)})`);
    expect(version.commit).toMatch(/^[0-9a-f]{40}$/);

    // The proxy: the harness has no Prometheus, and the collector's allowlist rejects the query first.
    const query = await callApi<{ error?: { code?: string; message?: string } }>(
      page.request,
      '/api/v1/query?query=prometheus_build_info',
    );
    expect(query.status).toBe(422);
    await expect(card.locator('.kv .v').nth(1)).toHaveText('unreachable');
    await expect(page.locator('.error-panel[role="alert"] .code')).toHaveText(query.body.error?.code ?? '');
    await expect(page.locator('.error-panel[role="alert"]')).toContainText(query.body.error?.message ?? '');
    // The degraded panel needs a 200 with `degraded`, so it is absent — only the error branch renders.
    await expect(page.locator('.degraded-panel')).toHaveCount(0);

    await expect(card.locator('p.hint')).toHaveText(
      'Prometheus queries route through the proxy at /api/v1/query — Grafana links on the machine pages point at the deployment\'s own Grafana.',
    );
  });

  test('the theme switch flips the attribute the stylesheet keys on', async ({ page }) => {
    await open(page, '/settings');
    const seg = page.getByRole('group', { name: 'Theme' });
    await expect(seg.locator('button')).toHaveText(['Light', 'Dark']);

    // app.ts's setTheme writes localStorage and applyTheme sets `data-theme` on <html>; the buttons'
    // aria-pressed is the in-DOM mirror of the store, so both are asserted on each leg of the toggle.
    for (const theme of ['Dark', 'Light'] as const) {
      await seg.getByRole('button', { name: theme }).click();
      await expect(seg.getByRole('button', { name: theme })).toHaveAttribute('aria-pressed', 'true');
      await expect(seg.getByRole('button', { name: theme === 'Dark' ? 'Light' : 'Dark' })).toHaveAttribute('aria-pressed', 'false');
      await expect(page.locator('html')).toHaveAttribute('data-theme', theme.toLowerCase());
    }
  });
});
