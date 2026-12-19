/**
 * Tabs — one component, two flavours. The local flavour (buttons +
 * aria-selected) backs the Config page's Env/Files/Secrets; the routed flavour
 * (NavLink) backs the machine page's Overview/Logs/Terminal. The tests pin the
 * ARIA split and the selection semantics of each — and the known gap that the
 * local flavour has no disabled support of its own (FOLLOW-UP: the page
 * re-implements it by gating onSelect).
 */

import { useState } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { Tabs, type TabDef } from './Tabs';
import { click, render, text } from '../test/harness';

const LOCAL: TabDef[] = [
  { id: 'env', label: 'Env' },
  { id: 'files', label: 'Files' },
  { id: 'secrets', label: 'Secrets' },
];

describe('Tabs — the local flavour', () => {
  function LocalTabs({ active }: { active: string }) {
    const [current, setCurrent] = useState(active);
    return <Tabs tabs={LOCAL} active={current} onSelect={setCurrent} />;
  }

  it('renders a tablist of tabs with aria-selected on exactly the active one', () => {
    const r = render(<LocalTabs active="env" />);
    const list = r.container.querySelector('.tabs') as HTMLElement;
    expect(list.getAttribute('role')).toBe('tablist');

    const tabs = [...list.querySelectorAll('[role="tab"]')] as HTMLButtonElement[];
    expect(tabs.map((t) => t.textContent)).toEqual(['Env', 'Files', 'Secrets']);
    expect(tabs.map((t) => t.getAttribute('aria-selected'))).toEqual(['true', 'false', 'false']);
    r.unmount();
  });

  it('clicking a tab moves the selection', () => {
    const r = render(<LocalTabs active="env" />);
    const tabs = [...r.container.querySelectorAll('[role="tab"]')] as HTMLButtonElement[];
    click(tabs[1]!);
    expect(tabs.map((t) => t.getAttribute('aria-selected'))).toEqual(['false', 'true', 'false']);
    r.unmount();
  });

  it('the local flavour has no disabled attribute of its own (FOLLOW-UP: pages gate onSelect)', () => {
    const seen: string[] = [];
    const GatedTabs = () => (
      <Tabs
        tabs={LOCAL}
        active="env"
        onSelect={(id) => {
          if (id !== 'secrets') seen.push(id); // the page-side gate
        }}
      />
    );
    const r = render(<GatedTabs />);
    const tabs = [...r.container.querySelectorAll('[role="tab"]')] as HTMLButtonElement[];
    for (const t of tabs) {
      expect(t.disabled).toBe(false); // Tabs renders no disabled state of its own
    }
    click(tabs[2]!);
    expect(seen).toEqual([]); // the gate swallowed it, the component still fired
    expect(text(r.container)).toContain('Env');
    r.unmount();
  });
});

describe('Tabs — the routed flavour', () => {
  const ROUTED: TabDef[] = [
    { id: 'ov', label: 'Overview', to: '/machines/web-1' },
    { id: 'logs', label: 'Logs', to: '/machines/web-1/logs' },
    { id: 'term', label: 'Terminal', to: '/machines/web-1/terminal' },
  ];

  it('renders NavLinks and marks the current one', () => {
    const r = render(
      <MemoryRouter initialEntries={['/machines/web-1/logs']}>
        <Tabs tabs={ROUTED} />
      </MemoryRouter>,
    );
    const nav = r.container.querySelector('.tabs') as HTMLElement;
    expect(nav.getAttribute('role')).toBeNull(); // the routed flavour is a nav, not a tablist

    const links = [...nav.querySelectorAll('a')] as HTMLAnchorElement[];
    expect(links.map((l) => l.getAttribute('href'))).toEqual(['/machines/web-1', '/machines/web-1/logs', '/machines/web-1/terminal']);
    // FOLLOW-UP: the routed flavour renders NavLinks without `end`, so the
    // Overview link also prefix-matches /machines/web-1/logs and both tabs
    // claim aria-current="page". Codified as it stands; `end` fixes it.
    expect(links.map((l) => l.getAttribute('aria-current'))).toEqual(['page', 'page', null]);
    r.unmount();
  });

  it('on the exact overview path only Overview is current', () => {
    const r = render(
      <MemoryRouter initialEntries={['/machines/web-1']}>
        <Tabs tabs={ROUTED} />
      </MemoryRouter>,
    );
    const links = [...r.container.querySelectorAll('a')] as HTMLAnchorElement[];
    expect(links.map((l) => l.getAttribute('aria-current'))).toEqual(['page', null, null]);
    r.unmount();
  });
});