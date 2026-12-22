/**
 * 07-config-keys — the three tabs of /config, each one a different endpoint.
 *
 * The page is a tab set over three sources: the environment ConfigMap (`ade-agent-env`), the file
 * ConfigMap (`ade-agent-files`) with its mount table and editor, and the selected machine's SSH keys.
 * The first two are fully implemented in Go and their bodies are reproduced from the fixtures by
 * lib/fixtures.ts, so the rendered table can be compared cell by cell with the data the fake cluster
 * was seeded with — including the byte counts, which come from the decoded value, not the base64.
 *
 * The third tab was the honest half: GET /api/v1/sessions/{id}/keys was the M2 scaffold (501), so the tab
 * could only ever render the error panel the scaffold produced. WP28 implemented it, and the tab now
 * renders the key table — which for the fixture cluster is the empty case, because the Secret the route
 * reads is `cmux-ssh-key` and the fixture pods mount their own `…-auth` Secret instead. So the tab is
 * asserted against the endpoint's body the way the other two are: one row per key the response carries,
 * or the "No authorized keys yet." row when it carries none. The machine picker next to it is the other
 * half worth testing — it is built from the sessions list, and it is the input every other key-related
 * request carries.
 */

import { expect, test } from '@playwright/test';
import { CONFIG_MAP_ENV, CONFIG_MAP_FILES, configEnv, configFiles, fingerprintText, machineIds, machines } from '../lib/fixtures';
import { apiBody, open } from '../lib/session';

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

/** GET …/keys (api.md §6.1) — every field is optional, which is why the empty body is `{}`. */
interface KeysBody {
  sessionId?: string;
  keys?: { name?: string; type?: string; comment?: string; fingerprint?: string; addedAt?: string; addedBy?: string }[];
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

  test('the Machine keys tab offers every machine and renders the keys endpoint\'s answer', async ({ page }) => {
    await open(page, '/config');
    await page.getByRole('tab', { name: 'Machine keys' }).click();

    // The picker is built from the sessions list — the same set legs 02/03/04 render.
    const picker = page.getByLabel('Machine');
    await expect(picker.locator('option')).toHaveText(machineIds);

    const target = machines[0];
    await picker.selectOption(target.id);

    // GET /sessions/{id}/keys answers 200 now (WP28), so the tab renders the table instead of the
    // scaffold's error panel — and the table's rows are the response's keys, cell by cell.
    const body = await apiBody<KeysBody>(page, `/api/v1/sessions/${encodeURIComponent(target.id)}/keys`);
    if (body.sessionId !== undefined) expect(body.sessionId).toBe(target.id); // omitempty: absent on an empty list
    await expect(page.locator('.error-panel[role="alert"]')).toHaveCount(0);

    const table = page
      .locator('.card', { has: page.locator('.card-head h3', { hasText: 'Machine SSH keys' }) })
      .locator('table.table.stacks');
    const keys = body.keys ?? [];
    if (keys.length === 0) {
      // The fixture's pods carry their auth material in `…-auth` Secrets, not in the `cmux-ssh-key`
      // Secret §6.1 names, so every machine's list is empty here and the empty row is what renders.
      await expect(table.locator('tbody tr')).toHaveCount(1);
      await expect(table.locator('tbody tr td[data-k=""]')).toHaveText('No authorized keys yet.');
    } else {
      const rows = table.locator('tbody tr');
      await expect(rows).toHaveCount(keys.length);
      await expect(rows.locator('td[data-k="Key"]')).toHaveText(keys.map((k) => k.comment ?? k.name ?? '—'));
      await expect(rows.locator('td[data-k="Fingerprint"] .fp')).toHaveText(
        keys.map((k) => (k.fingerprint ? fingerprintText(k.fingerprint) : '—')),
      );
    }

    // The regenerate control the tab carries beside the table: gated on typing the word (B3's
    // TypeToConfirm), so the button is disabled until the field holds "regenerate".
    const regenButton = page.locator('.card', { has: page.locator('.card-head h3', { hasText: 'Machine SSH keys' }) }).locator('button.btn', { hasText: /Regenerate/i }).first();
    await expect(regenButton).toBeDisabled();
  });

  // WP90: the tab bar was vitest-only on the coverage matrix's first run — nothing ever named its
  // `.tabs` container. The role and the moving selection are what the page's `{tab === …}` panes are
  // keyed on, so the tablist is the page's router and asserts like one.
  test('the tab bar is the tablist it claims — one selection, moving on click', async ({ page }) => {
    await open(page, '/config');

    const tabs = page.locator('.tabs');
    await expect(tabs).toHaveAttribute('role', 'tablist');
    await expect(tabs.getByRole('tab')).toHaveCount(3);

    const env = tabs.getByRole('tab', { name: 'Environment' });
    const files = tabs.getByRole('tab', { name: 'Files' });
    await expect(env).toHaveAttribute('aria-selected', 'true');
    await expect(files).toHaveAttribute('aria-selected', 'false');

    await files.click();
    await expect(files).toHaveAttribute('aria-selected', 'true');
    await expect(env).toHaveAttribute('aria-selected', 'false');
    await expect(tabs.getByRole('tab', { name: 'Machine keys' })).toHaveAttribute('aria-selected', 'false');
  });

  // WP90: the other vitest-only holdout. TypeToConfirm guards the page's two destructive writes —
  // the file editor and the host-key regeneration — and the gate is only visible through the copy
  // it renders: "Type … to confirm".
  test("the confirm-word guard holds the page's two destructive writes", async ({ page }) => {
    await open(page, '/config');

    // The file editor's gate: the input carries the file's own name as its placeholder.
    await page.getByRole('tab', { name: 'Files' }).click();
    const first = configFiles[0];
    const guard = page.getByPlaceholder(first.name);
    await expect(guard).toHaveValue('');
    await expect(page.getByText('to confirm')).toBeVisible();

    const editor = page.locator('.card', { has: page.locator('.card-head h3', { hasText: first.name }) });
    const textarea = editor.locator('textarea');
    const save = editor.locator('button', { hasText: /^Save / });

    await expect(save).toBeDisabled();                 // neither half holds yet
    await textarea.fill(`${first.content} `);          // the draft now differs from the file…
    await expect(save).toBeDisabled();                 // …but the word is still missing
    await guard.fill(first.name);
    await expect(save).toBeEnabled();                  // …and the gate lifts only when both hold

    // The keys tab's gate: same component, word "regenerate" — one letter short of it.
    await page.getByRole('tab', { name: 'Machine keys' }).click();
    const regen = page.getByPlaceholder('regenerate');
    await expect(regen).toHaveValue('');
    await expect(page.getByText('to confirm')).toBeVisible();
    const regenButton = page
      .locator('.card', { has: page.locator('.card-head h3', { hasText: 'Machine SSH keys' }) })
      .locator('button', { hasText: /^Regenerate host key$/ });
    await expect(regenButton).toBeDisabled();
    await regen.fill('regenera');
    await expect(regenButton).toBeDisabled();
    await regen.fill('regenerate');
    await expect(regenButton).toBeEnabled();
  });
});
