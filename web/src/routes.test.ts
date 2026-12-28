/**
 * The route table — the single source the sidebar, the top-bar crumbs, the
 * command palette and the router itself all read, so they can never disagree
 * about a path or a title. The invariants that matter:
 *   - every entry has a path and a title (a route without a title renders a
 *     blank crumb);
 *   - the mobile tab bar lists exactly Over / Mach / Attn / You (M8: the old
 *     `slice(0, 4)` dropped /attention and put Config & Keys on the phone);
 *   - `crumbsFor` decodes the machine segment and knows the three sub-routes;
 *   - the M9 wizard path `/machines/new` crumbles to its own title, not to a
 *     machine detail (it is a reserved segment, never a machine).
 */

import { describe, expect, it } from 'vitest';
import { crumbsFor, machineRoutes, routeByPath, routes } from './routes';

describe('the route table', () => {
  it('has exactly the eight documented routes', () => {
    expect(routes.map((r) => r.path)).toEqual([
      '/overview',
      '/machines',
      '/attention',
      '/config',
      '/secrets',
      '/audit',
      '/users',
      '/settings',
    ]);
  });

  it('every entry carries a title and is a nav entry', () => {
    for (const r of routes) {
      expect(r.title.length, r.path).toBeGreaterThan(0);
      expect(r.nav, r.path).toBe(true);
      expect(r.ico?.length, r.path).toBeGreaterThan(0);
    }
  });

  it('the tab bar lists exactly the four ux.md destinations (M8)', () => {
    const tabbed = routes.filter((r) => r.tab);
    expect(tabbed.map((r) => [r.path, r.tab])).toEqual([
      ['/overview', 'Over'],
      ['/machines', 'Mach'],
      ['/attention', 'Attn'],
      ['/settings', 'You'],
    ]);
  });

  it('routeByPath resolves in O(1) and misses are misses', () => {
    expect(routeByPath.get('/audit')?.title).toBe('Audit');
    expect(routeByPath.get('/nowhere')).toBeUndefined();
    // The palette must never navigate to a path the sidebar does not know:
    // every machine sub-route is *not* a top-level entry — the wizard included,
    // reachable from the Machines page rather than from the palette's page list.
    expect(routeByPath.has('/machines/web-1/logs')).toBe(false);
    expect(routeByPath.has('/machines/new')).toBe(false);
  });
});

describe('machineRoutes', () => {
  it('builds the sub-routes, encodes the name, and names the wizard (M9)', () => {
    expect(machineRoutes.detail('web-1')).toBe('/machines/web-1');
    expect(machineRoutes.logs('web-1')).toBe('/machines/web-1/logs');
    expect(machineRoutes.terminal('web-1')).toBe('/machines/web-1/terminal');
    expect(machineRoutes.detail('cmux dev 0')).toBe('/machines/cmux%20dev%200');
    // The wizard: no name, and the reserved segment is the path itself.
    expect(machineRoutes.create()).toBe('/machines/new');
  });
});

describe('crumbsFor', () => {
  it('a top-level path crumbles to its single title', () => {
    expect(crumbsFor('/settings')).toEqual([{ title: 'Settings', path: '/settings' }]);
    expect(crumbsFor('/')).toEqual([]);
    expect(crumbsFor('/nowhere')).toEqual([]);
  });

  it('a machine path crumbles Machines › name', () => {
    expect(crumbsFor('/machines')).toEqual([{ title: 'Machines', path: '/machines' }]);
    expect(crumbsFor('/machines/web-1')).toEqual([
      { title: 'Machines', path: '/machines' },
      { title: 'web-1', path: '/machines/web-1' },
    ]);
  });

  it('the sub-routes append Logs / Terminal and decode the segment', () => {
    expect(crumbsFor('/machines/web-1/logs')).toEqual([
      { title: 'Machines', path: '/machines' },
      { title: 'web-1', path: '/machines/web-1' },
      { title: 'Logs', path: '/machines/web-1/logs' },
    ]);
    expect(crumbsFor('/machines/web-1/terminal')[2]).toEqual({
      title: 'Terminal',
      path: '/machines/web-1/terminal',
    });
    expect(crumbsFor('/machines/cmux%20dev%200')[1]?.title).toBe('cmux dev 0');
  });

  it('an unknown machine sub-route is just the detail crumb', () => {
    expect(crumbsFor('/machines/web-1/exec').map((c) => c.title)).toEqual(['Machines', 'web-1']);
  });

  it('the wizard path crumbles to its own title (M9)', () => {
    expect(crumbsFor('/machines/new')).toEqual([
      { title: 'Machines', path: '/machines' },
      { title: 'New machine', path: '/machines/new' },
    ]);
  });
});