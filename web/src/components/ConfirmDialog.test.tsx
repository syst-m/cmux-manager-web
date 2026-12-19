/**
 * ConfirmDialog — the confirmation step of every §1.7 mutation. Two contracts
 * are load-bearing here:
 *
 *  - **B7's three plan states.** `plan` is `{loading} | {ready, lines} |
 *    {failed}`: Confirm is disabled *only while loading* — a failed plan says
 *    so and leaves the button live; an empty ready plan says "No field
 *    changes", and neither state silently blocks the action the way the old
 *    bare `PlanLine[]` did.
 *  - **the confirm gate end to end (§1.7 / B4).** The final test wires the
 *    dialog to TypeToConfirm the way the host-key regenerate flow does: the
 *    open button stays disabled until the typed string matches exactly, the
 *    probe goes out as `?dryRun=true` under a key, and the confirmed replay
 *    reuses **the same Idempotency-Key without the dry-run flag** — one
 *    logical operation, not two writes.
 */

import { act, useEffect, useState } from 'react';
import { describe, expect, it, vi } from 'vitest';

import { ConfirmDialog, type PlanState } from './ConfirmDialog';
import { TypeToConfirm } from './TypeToConfirm';
import { api } from '../api/client';
import { isDryRun } from '../api/types';
import * as fx from '../test/fixtures';
import { click, flush, mount, res, setValue, tableWith, text } from '../test/harness';

const OLD = 'SHA256:old…';
const planFixture = {
  dryRun: true,
  action: 'regenerate_host_key',
  sessionId: fx.SESSION,
  before: { fingerprint: 'SHA256:9Zl2mQ…' },
  after: { fingerprint: fx.hostKeyRegenerateResult.fingerprint },
  sideEffects: [],
  reversibility: 'irreversible',
};

/** The host-key regenerate flow, assembled the way ConfigAndKeys assembles it. */
const OP_KEY = 'op-key-7c3f';

function RegenPanel() {
  const [typed, setTyped] = useState('');
  const [open, setOpen] = useState(false);
  const [plan, setPlan] = useState<PlanState>({ status: 'loading' });

  useEffect(() => {
    void api
      .regenerateHostKey(fx.SESSION, { dryRun: true, idempotencyKey: OP_KEY })
      .then((r) =>
        setPlan(
          isDryRun(r)
            ? { status: 'ready', lines: [{ label: 'fingerprint', before: OLD, after: `SHA256:${String(r.after.fingerprint).slice(7, 13)}…` }] }
            : { status: 'failed', message: 'the probe answered a committed write' },
        ),
      )
      .catch((e: unknown) => setPlan({ status: 'failed', message: e instanceof Error ? e.message : 'probe failed' }));
  }, []);

  return (
    <>
      <TypeToConfirm word="regenerate" value={typed} onChange={setTyped} hint="This replaces the host key pair." />
      <button onClick={() => setOpen(true)} disabled={typed.trim() !== 'regenerate'}>
        Regenerate host key
      </button>
      {open && (
        <ConfirmDialog
          title="Regenerate host key"
          plan={plan}
          confirmLabel="Regenerate"
          danger
          onCancel={() => setOpen(false)}
          onConfirm={async () => {
            await api.regenerateHostKey(fx.SESSION, { idempotencyKey: OP_KEY });
            setOpen(false);
          }}
        >
          The host key pair is replaced.
        </ConfirmDialog>
      )}
    </>
  );
}

describe('ConfirmDialog', () => {
  it('shows the title, the description and the two actions', () => {
    const m = mount('/x', <ConfirmDialog title="Restart the machine" confirmLabel="Restart" onConfirm={() => {}}>It will take ~20s.</ConfirmDialog>);
    expect(m.container.querySelector('h2')?.textContent).toBe('Restart the machine');
    expect(text(m.container.querySelector('.dialog-body') as HTMLElement)).toBe('It will take ~20s.');
    const actions = [...m.container.querySelectorAll('.dialog-actions button')].map((b) => b.textContent);
    expect(actions).toEqual(['Cancel', 'Restart']);
  });

  it('focus lands on the Confirm button when the dialog mounts', () => {
    const m = mount('/x', <ConfirmDialog title="T" confirmLabel="Go" onConfirm={() => {}}>d</ConfirmDialog>);
    expect(document.activeElement).toBe(m.container.querySelector('.dialog-actions .btn-danger, .dialog-actions .btn-primary'));
  });

  it('Cancel and the scrim both cancel — a click inside the dialog does not', () => {
    const cancelled = vi.fn();
    const m = mount('/x', <ConfirmDialog title="T" confirmLabel="Go" onCancel={cancelled} onConfirm={() => {}}>d</ConfirmDialog>);
    const scrim = m.container.querySelector('.dialog-scrim') as HTMLElement;
    const dialog = m.container.querySelector('.dialog') as HTMLElement;

    click(scrim);
    expect(cancelled).toHaveBeenCalledTimes(1);

    click(dialog);
    expect(cancelled).toHaveBeenCalledTimes(1); // stopPropagation keeps the dialog safe

    click(m.container.querySelector('.dialog-actions .btn') as HTMLElement);
    expect(cancelled).toHaveBeenCalledTimes(2);
  });

  it('Escape cancels', () => {
    const cancelled = vi.fn();
    const m = mount('/x', <ConfirmDialog title="T" confirmLabel="Go" onCancel={cancelled} onConfirm={() => {}}>d</ConfirmDialog>);
    m.container.ownerDocument.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(cancelled).toHaveBeenCalledTimes(1);
  });

  it('danger swaps the action class', () => {
    const m = mount('/x', <ConfirmDialog title="T" confirmLabel="Go" danger onConfirm={() => {}}> d </ConfirmDialog>);
    expect(m.container.querySelector('.btn-danger')).toBeTruthy();
    m.unmount();
    const plain = mount('/x', <ConfirmDialog title="T" confirmLabel="Go" onConfirm={() => {}}> d </ConfirmDialog>);
    expect(plain.container.querySelector('.btn-danger')).toBeNull();
    expect(plain.container.querySelector('.btn-primary')).toBeTruthy();
  });

  it('a busy confirm disables both buttons and reads Working…', async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => {
      release = r;
    });
    const onConfirm = vi.fn(() => gate);
    const m = mount('/x', <ConfirmDialog title="T" confirmLabel="Go" onConfirm={onConfirm}> d </ConfirmDialog>);

    click(m.container.querySelector('.btn-primary') as HTMLElement);
    expect(onConfirm).toHaveBeenCalledTimes(1);
    const buttons = [...m.container.querySelectorAll('.dialog-actions button')] as HTMLButtonElement[];
    expect(buttons.every((b) => b.disabled)).toBe(true);
    expect(buttons[1]?.textContent).toBe('Working…');

    await act(async () => release());
    expect(m.container.querySelector('.btn-primary')?.textContent).toBe('Go');
    expect(buttons.every((b) => !b.disabled)).toBe(true);
  });

  it('a loading plan disables Confirm and says why', () => {
    const m = mount('/x', <ConfirmDialog title="T" plan={{ status: 'loading' }} confirmLabel="Go" onConfirm={() => {}}> d </ConfirmDialog>);
    const confirm = m.container.querySelector('.btn-primary') as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    expect(text(m.container)).toContain('Computing the server-side plan…');
  });

  it('a failed plan names the failure and leaves Confirm enabled (B7)', () => {
    const onConfirm = vi.fn();
    const m = mount('/x', (
      <ConfirmDialog title="T" plan={{ status: 'failed', message: 'timed out' }} confirmLabel="Go" onConfirm={onConfirm}>
        d
      </ConfirmDialog>
    ));
    expect(text(m.container)).toContain('Plan unavailable — timed out');
    const confirm = m.container.querySelector('.btn-primary') as HTMLButtonElement;
    expect(confirm.disabled).toBe(false);
    click(confirm);
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('a ready plan renders the server diff; an empty one says so', () => {
    const m = mount(
      '/x',
      <ConfirmDialog title="T" plan={{ status: 'ready', lines: [{ label: 'ttl', before: '24h', after: '72h' }] }} confirmLabel="Go" onConfirm={() => {}}>
        d
      </ConfirmDialog>,
    );
    expect(text(m.container)).toContain('ttl: 24h → 72h');
    m.unmount();

    const empty = mount('/x', <ConfirmDialog title="T" plan={{ status: 'ready', lines: [] }} confirmLabel="Go" onConfirm={() => {}}> d </ConfirmDialog>);
    expect(text(empty.container)).toContain('No field changes — the server computed an empty plan.');
  });
});

describe('the §1.7 confirm gate end to end', () => {
  it('probe dry-runs under a key, the gate opens on an exact match, the replay reuses the key', async () => {
    const m = mount(
      '/x',
      <RegenPanel />,
      tableWith({
        [`POST /api/v1/sessions/${fx.SESSION}/keys/host:regenerate`]: res(planFixture),
      }),
    );
    const calls = m.calls;
    await flush();

    // The probe went out first — dry run, under the operation key.
    expect(calls[0]?.url).toContain(`sessions/${fx.SESSION}/keys/host:regenerate?dryRun=true`);
    expect(calls[0]?.headers['idempotency-key']).toBe(OP_KEY);

    const input = m.container.querySelector('input') as HTMLInputElement;
    const openBtn = [...m.container.querySelectorAll('button')].find((b) => b.textContent === 'Regenerate host key') as HTMLButtonElement;

    // The gate: nothing typed, then a near miss — neither opens it.
    expect(openBtn.disabled).toBe(true);
    setValue(input, 'regenerat');
    expect(input.style.borderColor).toBe('');
    expect(openBtn.disabled).toBe(true);

    // The exact string opens the gate.
    setValue(input, ' regenerate ');
    expect(input.style.borderColor).toBe('var(--status-good)');
    expect(openBtn.disabled).toBe(false);
    click(openBtn);

    // The server-computed plan rendered inside the dialog.
    expect(text(m.container)).toContain(`fingerprint: ${OLD} → SHA256:5Xk9pQ…`);

    // The confirmed replay: no dryRun flag — and the **same** Idempotency-Key.
    click(m.container.querySelector('.btn-danger') as HTMLElement);
    await m.load();
    expect(calls).toHaveLength(2);
    expect(calls[1]!.url).toContain(`sessions/${fx.SESSION}/keys/host:regenerate`);
    expect(calls[1]!.url).not.toContain('dryRun');
    expect(calls[1]!.headers['idempotency-key']).toBe(OP_KEY); // B4: one logical operation
    expect(m.container.querySelector('.palette, .dialog')).toBeNull(); // the dialog closed on confirm
  });
});