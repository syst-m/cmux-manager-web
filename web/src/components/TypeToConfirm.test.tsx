/**
 * TypeToConfirm — the destructive-action guard. The contract is exactly one
 * predicate: `value.trim() === word`. Everything visual — the green label, the
 * green border, the hint that hides on match — hangs off that one boolean, and
 * the caller's submit button is disabled by the same predicate. The tests here
 * pin the predicate and the visuals it drives: near-miss is the whole ballgame
 * ('regenerat' must not turn the field green).
 */

import { describe, expect, it, vi } from 'vitest';
import { TypeToConfirm } from './TypeToConfirm';
import { render, setValue, text } from '../test/harness';

describe('TypeToConfirm', () => {
  it('prompts with the exact word to type', () => {
    const r = render(<TypeToConfirm word="regenerate" value="" onChange={() => {}} />);
    expect(text(r.container.querySelector('label') as HTMLElement)).toBe('Type regenerate to confirm');
    expect((r.container.querySelector('input') as HTMLInputElement).placeholder).toBe('regenerate');
    expect((r.container.querySelector('input') as HTMLInputElement).autocomplete).toBe('off');
    r.unmount();
  });

  it('nothing typed: neutral styling and the hint visible', () => {
    const r = render(<TypeToConfirm word="regenerate" value="" onChange={() => {}} hint="Replaces the host key pair." />);
    const input = r.container.querySelector('input') as HTMLInputElement;
    const label = r.container.querySelector('label') as HTMLElement;
    expect(input.style.borderColor).toBe('');
    expect(label.style.color).toBe('');
    expect(r.container.querySelector('.hint')?.textContent).toBe('Replaces the host key pair.');
    r.unmount();
  });

  it('the near miss does not match — the §1.7 whole point', () => {
    const r = render(<TypeToConfirm word="regenerate" value="regenerat" onChange={() => {}} hint="Still typing…" />);
    const input = r.container.querySelector('input') as HTMLInputElement;
    expect(input.style.borderColor).toBe(''); // not green yet
    expect((r.container.querySelector('label') as HTMLElement).style.color).toBe('');
    expect(r.container.querySelector('.hint')).toBeTruthy();
    r.unmount();
  });

  it('the exact match turns the field green and hides the hint', () => {
    const r = render(<TypeToConfirm word="regenerate" value="regenerate" onChange={() => {}} hint="Still typing…" />);
    const input = r.container.querySelector('input') as HTMLInputElement;
    expect(input.style.borderColor).toBe('var(--status-good)');
    expect((r.container.querySelector('label') as HTMLElement).style.color).toBe('var(--status-good)');
    expect(r.container.querySelector('.hint')).toBeNull();
    r.unmount();
  });

  it('surrounding whitespace still matches — the predicate trims', () => {
    const r = render(<TypeToConfirm word="regenerate" value="  regenerate  " onChange={() => {}} />);
    const input = r.container.querySelector('input') as HTMLInputElement;
    expect(input.style.borderColor).toBe('var(--status-good)');
    r.unmount();
  });

  it('the case is not honoured twice — the predicate is case-sensitive', () => {
    // The implementation compares as written; 'Regenerate' ≠ 'regenerate'.
    const r = render(<TypeToConfirm word="regenerate" value="Regenerate" onChange={() => {}} />);
    expect((r.container.querySelector('input') as HTMLInputElement).style.borderColor).toBe('');
    r.unmount();
  });

  it('it is controlled: onChange reports every keystroke the value changes', () => {
    const onChange = vi.fn();
    const r = render(<TypeToConfirm word="cmux-dev-0" value="" onChange={onChange} />);
    setValue(r.container.querySelector('input') as HTMLInputElement, 'c');
    expect(onChange).toHaveBeenLastCalledWith('c');
    setValue(r.container.querySelector('input') as HTMLInputElement, 'cmux-dev-0');
    expect(onChange).toHaveBeenLastCalledWith('cmux-dev-0');
    r.unmount();
  });
});