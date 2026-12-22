/**
 * Drawer — the side sheet. The accessibility contract of ux.md §5 is the whole
 * test plan: focus moves into the panel on open and returns to the invoking
 * element on close; scrim and Escape close it; the scrim is `.scrim` (z-index
 * 40, under the panel's 41) and a *sibling* of the panel, never a container of
 * it — F74; and a closed drawer renders *nothing* — its content must be
 * unreachable DOM, not a hidden overlay, so a page cannot accidentally tab
 * into it.
 */

import { describe, expect, it, vi } from 'vitest';
import { Drawer } from './Drawer';
import { click, render } from '../test/harness';

describe('Drawer', () => {
  function openOnClose(onClose = vi.fn()) {
    const trigger = document.createElement('button');
    trigger.textContent = 'Open quick-view';
    document.body.appendChild(trigger);
    trigger.focus();

    const r = render(
      <>
        <Drawer open onClose={onClose} title="Machine quick-view">
          <p>Body copy.</p>
        </Drawer>
      </>,
    );
    return { r, trigger, onClose };
  }

  it('a closed drawer renders nothing — content is unreachable, not hidden', () => {
    const r = render(
      <Drawer open={false} onClose={vi.fn()} title="Machine quick-view">
        <p>Body copy.</p>
      </Drawer>,
    );
    expect(r.container.innerHTML).toBe('');
    r.unmount();
  });

  it('focus moves into the panel on open, into its dialog element', () => {
    const { r } = openOnClose();
    const panel = r.container.querySelector('.drawer') as HTMLElement;
    expect(panel.getAttribute('role')).toBe('dialog');
    expect(panel.getAttribute('aria-modal')).toBe('true');
    expect(panel.getAttribute('aria-labelledby')).toBeTruthy();
    expect(document.activeElement).toBe(panel);
    r.unmount();
  });

  it('focus returns to the invoking element on close', () => {
    const { r, trigger } = openOnClose();
    expect(document.activeElement).toBe(r.container.querySelector('.drawer'));
    r.unmount(); // the drawer's cleanup restores focus…
    expect(document.activeElement).toBe(trigger);
    trigger.remove();
  });

  it('the close button closes it', () => {
    const onClose = vi.fn();
    const r = render(
      <Drawer open onClose={onClose} title="T">
        <p>x</p>
      </Drawer>,
    );
    click(r.container.querySelector('.icon-btn') as HTMLElement);
    expect(onClose).toHaveBeenCalledTimes(1);
    r.unmount();
  });

  it('Escape closes it', () => {
    const onClose = vi.fn();
    const r = render(
      <Drawer open onClose={onClose} title="T">
        <p>x</p>
      </Drawer>,
    );
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(onClose).toHaveBeenCalledTimes(1);
    r.unmount();
  });

  it('the scrim sits beside the panel, not over it — and still closes the sheet', () => {
    // F74: the drawer's scrim used to be `.dialog-scrim` — ConfirmDialog's class, which carries
    // z-index 50. ConfirmDialog nests its panel *inside* that scrim; the drawer renders its panel
    // as a sibling, so z-index 50 put the scrim over the sheet itself, Close button included.
    // The sheet's scrim is `.scrim` (z-index 40, below the panel's 41): a sibling of `.drawer`,
    // never a container of it, and never the dialog's class. The z-index half is the browser's
    // to enforce — 09-audit.spec.ts pins it by clicking the ✕ — but the structure is the
    // component's own contract and is asserted here.
    const { r, onClose } = openOnClose();
    const drawer = r.container.querySelector('.drawer') as HTMLElement;
    const scrim = r.container.querySelector('.scrim') as HTMLElement;
    expect(scrim, 'the sheet has a scrim').not.toBeNull();
    expect(scrim.parentElement, 'the scrim is a sibling of the panel').toBe(drawer.parentElement);
    expect(scrim.contains(drawer), 'the scrim does not contain the panel').toBe(false);
    expect(r.container.querySelector('.dialog-scrim'), 'the drawer does not borrow the dialog scrim').toBeNull();
    // And the scrim is still a close path, not merely a backdrop — the F74 pairing is `.scrim`
    // *under* `.drawer`, which only holds if the scrim still takes the click.
    click(scrim);
    expect(onClose).toHaveBeenCalledTimes(1);
    r.unmount();
  });

  it('the title and the close button are labelled for the screen reader', () => {
    const r = render(
      <Drawer open onClose={vi.fn()} title="Machine quick-view">
        <p>Body copy.</p>
      </Drawer>,
    );
    expect(r.container.querySelector('h3')?.textContent).toBe('Machine quick-view');
    expect(r.container.querySelector('.icon-btn')?.getAttribute('aria-label')).toBe('Close');
    r.unmount();
  });
});