/**
 * 07-config-keys — the three tabs of /config, each one a different endpoint.
 *
 * The page is a tab set over three sources: the environment ConfigMap (`ade-agent-env`), the file
 * ConfigMap (`ade-agent-files`) with its mount table and editor, and the selected machine's SSH keys.
 * The first two are fully implemented in Go and their bodies are reproduced from the fixtures by
 * lib/fixtures.ts, so the rendered table can be compared cell by cell with the data the fake cluster
 * was seeded with — including the byte counts, which come from the decoded value, not the base64.
 *
 * The third tab is the honest half: GET /api/v1/sessions/{id}/keys is the M2 scaffold
 * (internal/api/sessions.go:146 → 501), so the tab renders the error panel the endpoint produced. The
 * machine picker next to it is fully populated, which is the part worth testing — it is built from the
 * sessions list, and it is the input every other key-related request will carry.
 */

import { expect, test } from '@playwright/test';
import { CONFIG_MAP_ENV, CONFIG_MAP_FILES, configEnv, configFiles, machineIds, machines } from '../lib/fixtures';
import { apiBody, callApi, open } from '../lib/session';

interface ConfigEnvBody {
  configMap: string;
  resourceVersion?: string;
  values: Record<string, string>;
}

interface ConfigFileBody {
  name: string;
  content: string;
  size: number;
  mount?: { path?: string; mechanism?: string; writableInPod?: boolean; persistsAcrossReplacement?: boolean };
}

interface ConfigFilesBody {
  configMap: string;
  files: ConfigFileBody[];
}

/** ConfigAndKeys.tsx:257's editor hint, in the order the JSX builds it. */
function editorHint(f: { mount?: { path?: string; mechanism?: string; writableInPod?: boolean; persistsAcrossReplacement?: boolean } }): string {
  return [
    f.mount?.path ?? '—',
    f.mount?.persistsAcrossReplacement ? 'persists across replacement' : 'resets on replacement',
    f.mount?.writableInPod ? 'writable in pod' : 'read-only in pod',
  ].join(' · ');
}

test.describe('07-config-keys', () => {
  test('the Environment tab renders every key the ade-agent-env ConfigMap holds', async ({ page }) => {
    await open(page, '/config');
    await expect(page.locator('.page-head h1')).toHaveText('Config & Keys');

    const tabs = page.getByRole('tablist');
    await expect(tabs.getByRole('tab')).toHaveText(['Environment', 'Files', 'Machine keys']);
    await expect(tabs.getByRole('tab', { name: 'Environment' })).toHaveAttribute('aria-selected', 'true');

    // The endpoint and the fixture agree…
    const body = await apiBody<ConfigEnvBody>(page, '/api/v1/config/env');
    expect(body).toMatchObject({ configMap: CONFIG_MAP_ENV, values: configEnv.values });

    // …and the table renders exactly that, in the order the handler sorted the keys.
    const keys = Object.keys(configEnv.values).sort();
    const table = page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^Environment$/ }) }).locator('table.table');
    await expect(table.locator('tbody tr')).toHaveCount(keys.length);
    await expect(table.locator('tbody tr td[data-k="Key"]')).toHaveText(keys);
    await expect(table.locator('tbody tr td[data-k="Value"]')).toHaveText(keys.map((k) => configEnv.values[k]));
  });

  test('the Files tab lists the mount table and the editor opens the selected file', async ({ page }) => {
    await open(page, '/config');
    await page.getByRole('tab', { name: 'Files' }).click();

    const body = await apiBody<ConfigFilesBody>(page, '/api/v1/config/files');
    expect(body.configMap).toBe(CONFIG_MAP_FILES);
    // The endpoint's files are the fixture's, byte for byte: same names, same base64, same sizes.
    expect(body.files.map((f) => ({ name: f.name, content: f.content, size: f.size }))).toEqual(
      configFiles.map((f) => ({ name: f.name, content: f.content, size: f.size })),
    );

    const mountCard = page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^File mount$/ }) });
    const rows = mountCard.locator('button.access-row');
    await expect(rows).toHaveCount(configFiles.length);
    await expect(rows.locator('.v')).toHaveText(configFiles.map((f) => f.name));
    await expect(rows.locator('.hint')).toHaveText(configFiles.map((f) => `${f.size}B · ${f.mount?.mechanism ?? '—'}`));

    // The tab preselects the first file as soon as the list arrives (ConfigAndKeys.tsx:166 falls back
    // to `files[0]?.name`), so the editor never shows its empty state in a run that has files — the
    // heading is the file's name, the mount line is the endpoint's mount semantics, and the textarea
    // holds the file's content verbatim.
    const editorFor = (name: string) => page.locator('.card', { has: page.locator('.card-head h3', { hasText: name }) });
    const first = configFiles[0];
    await expect(editorFor(first.name).locator('.hint')).toHaveText(editorHint(first));
    await expect(editorFor(first.name).locator('textarea')).toHaveValue(first.content);

    // Picking another file moves the editor: same three assertions, the second entry's values. Proving
    // the selection is live (and not a constant) is the point — the heading follows `selected`.
    const second = configFiles[1];
    await rows.nth(1).click();
    await expect(editorFor(second.name).locator('.hint')).toHaveText(editorHint(second));
    await expect(editorFor(second.name).locator('textarea')).toHaveValue(second.content);
  });

  test('the Machine keys tab offers every machine and reports the keys endpoint honestly', async ({ page }) => {
    await open(page, '/config');
    await page.getByRole('tab', { name: 'Machine keys' }).click();

    // The picker is built from the sessions list — the same set legs 02/03/04 render.
    const picker = page.getByLabel('Machine');
    await expect(picker.locator('option')).toHaveText(machineIds);

    const target = machines[0];
    await picker.selectOption(target.id);

    // GET /sessions/{id}/keys is the M2 scaffold, so the tab shows the panel the 501 produced…
    const { status, body } = await callApi<{ error?: { code?: string; message?: string } }>(
      page.request,
      `/api/v1/sessions/${encodeURIComponent(target.id)}/keys`,
    );
    expect(status).toBe(501);
    expect(body.error?.code).toBe('not_implemented');
    await expect(page.locator('.error-panel[role="alert"] .code')).toHaveText('not_implemented');
    await expect(page.locator('.error-panel[role="alert"]')).toContainText(body.error?.message ?? '');
  });
});
