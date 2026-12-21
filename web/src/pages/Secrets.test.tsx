/**
 * Render test for `/secrets` — M9's page.
 *
 * M9 was three type errors in one screen: the ledger was built from a
 * `keys[]` array that `SecretRef` does not have (it is `{name, fingerprint,
 * byteLength?, lastModified?}`), the revealed card read a `session` field
 * `RevealResult` does not send, and the reveal reason was defaulted instead of
 * required (the spec's `SecretRevealRequest.reason` is minLength 8). All three
 * are asserted here, plus the countdown that blanks the value again.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Route, Routes } from 'react-router-dom';
import { Secrets } from './Secrets';
import * as fx from '../test/fixtures';
import { click, mount, resetStores, setValue, tableWith, text } from '../test/harness';

const page = (
  <Routes>
    <Route path="/secrets" element={<Secrets />} />
  </Routes>
);

describe('Secrets', () => {
  beforeEach(() => resetStores());

  it('skeletons while the ledger builds, then the rows', async () => {
    const m = mount('/secrets', page);
    // The pre-fetch render: `rows === null` is the page's single loading branch.
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeTruthy();
    expect(m.container.querySelector('tbody tr')).toBeNull();
    expect(m.container.querySelector('.error-panel')).toBeNull();
    await m.load();
    expect(m.container.querySelector('.skel-rows[aria-busy="true"]')).toBeNull();
    expect([...m.container.querySelectorAll('tbody tr')]).toHaveLength(2);
  });

  it('builds the ledger from the sessions’ secretRefs and reveals one with a reason (M9)', async () => {
    const m = mount('/secrets', page);
    await m.load();

    // One read per machine in the store (the two unstubbed ones 404 and are skipped).
    expect([...m.calls.map((c) => `${c.method} ${c.url}`)].sort()).toEqual(
      [
        'GET /api/v1/sessions',
        `GET /api/v1/sessions/${fx.SESSION}`,
        'GET /api/v1/sessions/cmux-dev-9',
        'GET /api/v1/sessions/orca-dev-3',
      ].sort(),
    );

    // M9: the rows come from `SessionDetail.secretRefs`, not a `keys[]` array.
    expect([...m.container.querySelectorAll('tbody tr')].map((r) => [r.querySelector('td[data-k="Machine"]')?.textContent, r.querySelector('td[data-k="Key"]')?.textContent])).toEqual([
      [fx.SESSION, 'gh-token'],
      [fx.SESSION, 'ssh-key'],
    ]);

    const sshRow = [...m.container.querySelectorAll('tbody tr')].find((r) => r.querySelector('td[data-k="Key"]')?.textContent === 'ssh-key') as Element;
    // The row's first button is the fingerprint's copy affordance — click the Reveal one.
    click(sshRow.querySelector('td[data-k=""] button') as Element);

    const dialog = m.container.querySelector('.dialog') as HTMLElement;
    expect(dialog.querySelector('h2')?.textContent).toBe(`Reveal ssh-key on ${fx.SESSION}`);
    const reason = dialog.querySelector('#reveal-reason') as HTMLInputElement;

    // The reason is required at the spec's length, not defaulted to something.
    setValue(reason, 'rot');
    expect(text(dialog)).toContain('At least 8 characters');
    setValue(reason, 'rotating after node migration');
    click(dialog.querySelector('.dialog-actions .btn-primary') as Element);
    await m.load();

    const post = m.calls.find((c) => c.method === 'POST' && c.url === `/api/v1/sessions/${fx.SESSION}/secrets/ssh-key:reveal`);
    expect(JSON.parse(post?.body ?? '{}')).toEqual({ reason: 'rotating after node migration' });

    // M9: RevealResult has no `session`, so the card names the row it came from.
    const head = m.container.querySelector('.card-head h3')?.textContent ?? '';
    expect(head).toContain('Revealed · ssh-key');
    expect(head).toContain(`on ${fx.SESSION}`);
    expect(text(m.container)).toContain('b3BlbnNzaC1rZXk-'); // the value, from RevealResult.value
    expect(text(m.container)).toContain('blanks in 120s'); // expiresIn '120s' → the countdown
  });

  it('shows the empty ledger when no machine mounts a key', async () => {
    const m = mount('/secrets', page, tableWith({ 'GET /api/v1/sessions': { items: [], nextCursor: null, totalCount: 0 } }));
    await m.load();
    expect(text(m.container)).toContain('No keys mounted yet');
  });
});
