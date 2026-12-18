/**
 * Fingerprint — the sha256 identity of a secret key. The digest is the data:
 * the visible text is `sha256:` + the bare digest truncated at `visible`
 * (default 16), the title carries the *full* value, and the copy button must
 * put the full `sha256:`-prefixed value on the clipboard. Truncation is
 * strict `> visible`, so a digest of exactly `visible` chars shows whole.
 */

import { describe, expect, it } from 'vitest';
import { act } from 'react';
import { Fingerprint } from './Fingerprint';
import { click, render } from '../test/harness';

const fp = (container: HTMLElement) => container.querySelector('.fp')!;
/** The text before the copy button — the displayed digest. JSX splits
 *  `sha256:{shown}` into two text nodes, so collect them all but the button. */
const shownText = (container: HTMLElement): string =>
  [...fp(container).childNodes]
    .filter((n) => n.nodeType === Node.TEXT_NODE)
    .map((n) => n.textContent)
    .join('');

describe('Fingerprint', () => {
  it('shows the digest truncated at 16 by default, full value in the title', () => {
    const digest = 'ab'.repeat(32); // 64 chars, the real length
    const { container } = render(<Fingerprint fingerprint={`sha256:${digest}`} />);
    expect(shownText(container)).toBe(`sha256:${digest.slice(0, 16)}…`);
    expect(fp(container).getAttribute('title')).toBe(`sha256:${digest}`);
  });

  it('honours a custom visible length', () => {
    const digest = 'cd'.repeat(32);
    const { container } = render(<Fingerprint fingerprint={digest} visible={8} />);
    expect(shownText(container)).toBe(`sha256:${digest.slice(0, 8)}…`);
  });

  it('exactly `visible` chars is the boundary: shown whole, no ellipsis', () => {
    const sixteen = 'ef'.repeat(8); // 16 chars — the default cut
    const { container } = render(<Fingerprint fingerprint={`sha256:${sixteen}`} />);
    expect(shownText(container)).toBe(`sha256:${sixteen}`);
    expect(shownText(container)).not.toContain('…');
    const short = 'ghij'; // 4 chars, under any cut
    expect(shownText(render(<Fingerprint fingerprint={`sha256:${short}`} visible={8} />).container)).toBe(
      `sha256:${short}`,
    );
  });

  it('accepts a bare digest and re-prefixes it', () => {
    const bare = '0123456789abcdef'.repeat(4);
    const { container } = render(<Fingerprint fingerprint={bare} visible={10} />);
    expect(shownText(container)).toBe(`sha256:${bare.slice(0, 10)}…`);
    expect(fp(container).getAttribute('title')).toBe(`sha256:${bare}`);
  });

  it('the copy button puts the full sha256 value on the clipboard and confirms', async () => {
    const written: string[] = [];
    const descriptor = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: async (t: string) => void written.push(t) },
    });
    try {
      const bare = 'ff'.repeat(32);
      const { container } = render(<Fingerprint fingerprint={`sha256:${bare}`} />);
      const button = fp(container).querySelector('button')!;
      expect(button.textContent).toBe('⧉');
      expect(button.getAttribute('aria-label')).toBe(`Copy fingerprint sha256:${bare.slice(0, 16)}…`);
      click(button);
      // writeText resolves in a microtask; setCopied(true) lands after it.
      await act(async () => {});
      expect(button.textContent).toBe('✓');
      // The clipboard gets the full prefixed digest, never the truncated view.
      expect(written).toEqual([`sha256:${bare}`]);
      // The confirmation reverts after the component's 1200ms window.
      await act(async () => {
        await new Promise((r) => setTimeout(r, 1300));
      });
      expect(button.textContent).toBe('⧉');
    } finally {
      if (descriptor) Object.defineProperty(navigator, 'clipboard', descriptor);
      else delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });

  it('a denied clipboard fails silently — the title still carries the value', async () => {
    const descriptor = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: async () => Promise.reject(new Error('denied')) },
    });
    try {
      const bare = 'ee'.repeat(32);
      const { container } = render(<Fingerprint fingerprint={`sha256:${bare}`} />);
      click(fp(container).querySelector('button')!);
      // The rejection is caught inside `copy`; nothing should flip to '✓'.
      await act(async () => {});
      expect(fp(container).querySelector('button')?.textContent).toBe('⧉');
      expect(fp(container).getAttribute('title')).toBe(`sha256:${bare}`);
    } finally {
      if (descriptor) Object.defineProperty(navigator, 'clipboard', descriptor);
      else delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });
});