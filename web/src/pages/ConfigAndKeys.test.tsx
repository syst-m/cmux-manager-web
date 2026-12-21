/**
 * Render test for `/config` — the three-tab page the review hit hardest.
 *
 * B2 was that every write answers `XResult | DryRunResponse` and the page
 * assigned that union straight into its `ConfigEnv` state, so a dry-run answer
 * rendered an empty table; B3 was the same bug class on the host-key
 * regenerate (`HostKeyRegenerateResult | DryRunResponse`, and `.restart` does
 * not exist on the second arm). Both are asserted here on both arms, plus the
 * If-Match plumbing: the env write takes the body's `resourceVersion`, the
 * file write takes the GET's `ETag` header (§1.5 — the body has none).
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Route, Routes } from 'react-router-dom';
import { ConfigAndKeys } from './ConfigAndKeys';
import * as fx from '../test/fixtures';
import { click, mount, setSelect, setValue, tableWith, text } from '../test/harness';
import type { Mounted } from '../test/harness';
import { machinesStore, sessionStore, toastStore } from '../state/app';

const page = (
  <Routes>
    <Route path="/config" element={<ConfigAndKeys />} />
  </Routes>
);

/** The tab button with that label (the local Tabs flavour renders role=tab). */
function tab(m: Mounted, label: string): Element {
  const hit = [...m.container.querySelectorAll('.tabs [role="tab"]')].find((b) => b.textContent === label);
  if (!hit) throw new Error(`no tab labelled ${label}`);
  return hit;
}

const toasts = () => toastStore.get().map((t) => t.msg);

describe('ConfigAndKeys', () => {
  beforeEach(() => {
    sessionStore.set({ status: 'authed', me: fx.user, intendedPath: null });
    machinesStore.set({ status: 'loading', items: [] });
    toastStore.set([]);
  });

  it('renders the env table and writes through If-Match on the resourceVersion', async () => {
    const m = mount('/config', page);
    // EnvTab's skeleton until the read lands — no table before it settles.
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeTruthy();
    expect(m.container.querySelector('tbody tr')).toBeNull();
    await m.load();
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeNull();

    expect(m.calls.map((c) => `${c.method} ${c.url}`)).toEqual(['GET /api/v1/config/env']);
    expect([...m.container.querySelectorAll('tbody tr')].map((r) => [r.querySelector('td[data-k="Key"]')?.textContent, r.querySelector('td[data-k="Value"]')?.textContent])).toEqual([
      ['ADE_ENV', 'dev'],
      ['LOG_LEVEL', 'info'],
      ['ADE_REGION', 'eu-west-1'],
    ]);

    const row = [...m.container.querySelectorAll('tbody tr')].find((r) => r.querySelector('td[data-k="Key"]')?.textContent === 'LOG_LEVEL') as Element;
    click(row.querySelector('button') as Element);
    setValue(m.container.querySelector('input') as HTMLInputElement, 'debug');
    click(row.querySelector('.btn-primary') as Element);
    await m.load();

    const put = m.calls.find((c) => c.method === 'PUT');
    expect(put?.url).toBe('/api/v1/config/env/LOG_LEVEL');
    // §1.5 optimistic concurrency: the write carries the version it was read at.
    expect(put?.headers['if-match']).toBe(fx.configEnv.resourceVersion);
    expect(JSON.parse(put?.body ?? '{}')).toEqual({ value: 'debug', message: 'edited via cmxweb' });

    // B2: the answer is a ConfigWriteResult, not a ConfigEnv — the table survives
    // and takes the new resourceVersion from the result instead of replacing itself.
    expect([...m.container.querySelectorAll('tbody tr')].map((r) => r.querySelector('td[data-k="Value"]')?.textContent)).toEqual([
      'dev',
      'debug',
      'eu-west-1',
    ]);
    expect(toasts()).toContain('LOG_LEVEL updated — restart required');
  });

  it('takes the dry-run arm of an env write instead of blanking the table (B2)', async () => {
    const m = mount('/config', page, tableWith({ 'PUT /api/v1/config/env/LOG_LEVEL': fx.dryRunResponse }));
    await m.load();

    const row = [...m.container.querySelectorAll('tbody tr')].find((r) => r.querySelector('td[data-k="Key"]')?.textContent === 'LOG_LEVEL') as Element;
    click(row.querySelector('button') as Element);
    setValue(m.container.querySelector('input') as HTMLInputElement, 'debug');
    click(row.querySelector('.btn-primary') as Element);
    await m.load();

    expect(toasts()).toContain('LOG_LEVEL: restart planned (dry run)');
    // The pre-WP7 code stored the DryRunResponse as the env object → `.values`
    // was undefined → the table emptied itself. It still shows what was read.
    expect([...m.container.querySelectorAll('tbody tr')].map((r) => r.querySelector('td[data-k="Value"]')?.textContent)).toEqual([
      'dev',
      'info',
      'eu-west-1',
    ]);
  });

  it('writes a file with the ETag header as If-Match and a base64 body', async () => {
    const m = mount('/config', page);
    await m.load();
    click(tab(m, 'Files'));
    // FilesTab's skeleton until the files read lands.
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeTruthy();
    await m.load();
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeNull();

    expect(m.calls[1]?.url).toBe('/api/v1/config/files');
    expect([...m.container.querySelectorAll('.detail-grid .access-row .v')].map((n) => n.textContent)).toEqual(['agents.md', 'ssh_config']);

    const area = m.container.querySelector('textarea') as HTMLTextAreaElement;
    expect(area.value).toBe(fx.configFiles.files?.[0]?.content);

    // The editor gates on TypeToConfirm: the word has to be typed AND the draft
    // has to differ from what is stored.
    const save = [...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Save agents.md') as Element;
    expect(save.hasAttribute('disabled')).toBe(true);
    setValue(area, `${fx.configFiles.files?.[0]?.content}\n`);
    setValue(m.container.querySelector('input') as HTMLInputElement, 'agents.md');
    expect(save.hasAttribute('disabled')).toBe(false);
    click(save);
    await m.load();

    const put = m.calls.find((c) => c.method === 'PUT' && c.url === '/api/v1/config/files/agents.md');
    // §1.5 — ConfigFilesResponse has no resourceVersion in its body; the If-Match
    // value is the GET's ETag header, which the client surfaces as `cfg.etag`.
    expect(put?.headers['if-match']).toBe('W/"files-1"');
    expect(JSON.parse(put?.body ?? '{}')).toEqual({
      content: btoa(unescape(encodeURIComponent(`${fx.configFiles.files?.[0]?.content}\n`))),
      message: 'edited via cmxweb',
    });
    expect(toasts()).toContain('agents.md saved — restart required');
  });

  it('lists a machine’s keys and reads the regenerate result union (B3)', async () => {
    const m = mount('/config', page);
    await m.load();
    click(tab(m, 'Machine keys'));
    // KeysTab's skeleton until the machine list gives it a pickId.
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeTruthy();
    await m.load();
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeNull();

    // The tab bootstraps the machine list, then reads the first machine's keys.
    expect(m.calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      'GET /api/v1/config/env',
      'GET /api/v1/sessions',
      `GET /api/v1/sessions/${fx.SESSION}/keys`,
    ]);
    expect([...m.container.querySelectorAll('select[aria-label="Machine"] option')].map((o) => o.textContent)).toEqual([
      'cmux-dev-0',
      'cmux-dev-9',
      'orca-dev-3',
    ]);
    const body = text(m.container);
    expect(body).toContain('cmux@cmux-dev-0');
    expect(body).toContain('ci'); // the second key has no comment → falls back to its name
    expect(body).toContain('sam ·'); // addedBy
    expect(body).toContain('— ·'); // addedBy: null renders the empty marker, not "null"

    const regenInput = m.container.querySelector('.field input') as HTMLInputElement;
    setValue(regenInput, 'regenerate');
    click([...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Regenerate host key') as Element);
    await m.load();

    const regen = m.calls.find((c) => c.method === 'POST' && c.url === `/api/v1/sessions/${fx.SESSION}/keys/host:regenerate`);
    expect(regen?.headers['idempotency-key']).toBeTruthy();
    // B3: the non-dry arm is read for `.restart.performed` instead of dereferenced blind.
    expect(toasts()).toContain('Host key regenerated and applied after restart');
    expect(m.calls.filter((c) => c.url === `/api/v1/sessions/${fx.SESSION}/keys`).length).toBe(2);
  });

  it('reads the dry-run arm of the regenerate write (B3)', async () => {
    const m = mount('/config', page, tableWith({ [`POST /api/v1/sessions/${fx.SESSION}/keys/host:regenerate`]: fx.dryRunResponse }));
    await m.load();
    click(tab(m, 'Machine keys'));
    await m.load();

    setValue(m.container.querySelector('.field input') as HTMLInputElement, 'regenerate');
    click([...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Regenerate host key') as Element);
    await m.load();

    // The DryRunResponse arm has no `restart` field — the old code read it anyway.
    expect(toasts()).toContain('restart planned (dry run)');
  });

  it('switches the machine the keys tab reads', async () => {
    const m = mount('/config', page, tableWith({ [`GET /api/v1/sessions/cmux-dev-9/keys`]: fx.keysList }));
    await m.load();
    click(tab(m, 'Machine keys'));
    await m.load();
    setSelect(m.container.querySelector('select[aria-label="Machine"]') as HTMLSelectElement, 'cmux-dev-9');
    await m.load();
    expect(m.calls.some((c) => c.url === '/api/v1/sessions/cmux-dev-9/keys')).toBe(true);
  });
});
