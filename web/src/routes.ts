/**
 * The route table. Paths and titles in one place so the sidebar, the top bar
 * crumbs, the command palette and the router itself all agree — the palette
 * must never navigate to a path the sidebar does not know.
 *
 * Machine sub-routes hang under /machines/:name; the detail page owns the
 * /machines/:name root and the others are siblings addressed from its tabs.
 * M9 adds /machines/new — the provisioning wizard. It hangs off the same spine
 * but is no machine: `new` is a reserved segment there, and the router ranks
 * the static path above the `:name` wildcard so the wizard wins the match.
 */

export interface RouteDef {
  path: string;
  title: string;
  /** Sidebar entry (false for :name children and /login). */
  nav?: boolean;
  /** Icon glyph for the sidebar (text glyph, no icon library in the Q6 stack). */
  ico?: string;
  /**
   * Mobile tab-bar label. ux.md names exactly four destinations —
   * `Over Mach Attn You` — so the tab bar lists the routes that carry a label
   * here instead of slicing the first four of this array (M8: the old slice put
   * Config & Keys and Secrets on the phone and left /attention off it entirely).
   */
  tab?: string;
}

export const routes: RouteDef[] = [
  { path: '/overview', title: 'Overview', nav: true, ico: '◎', tab: 'Over' },
  { path: '/machines', title: 'Machines', nav: true, ico: '▣', tab: 'Mach' },
  { path: '/attention', title: 'Attention', nav: true, ico: '✦', tab: 'Attn' },
  { path: '/config', title: 'Config & Keys', nav: true, ico: '⚙' },
  { path: '/secrets', title: 'Secrets', nav: true, ico: '⚿' },
  { path: '/audit', title: 'Audit', nav: true, ico: '☰' },
  // wp-users-rbac: the admin surface for accounts — roles, namespace grants,
  // API tokens. Like /audit the read behind it is admin-only (§9.1), and like
  // /audit the entry lists for everyone: the page says why it is empty for the
  // rest, instead of the sidebar silently hiding a route the URL still serves.
  { path: '/users', title: 'Users', nav: true, ico: '⚉' },
  { path: '/settings', title: 'Settings', nav: true, ico: '⚒', tab: 'You' },
];

export const machineRoutes = {
  detail: (name: string) => `/machines/${encodeURIComponent(name)}`,
  logs: (name: string) => `/machines/${encodeURIComponent(name)}/logs`,
  terminal: (name: string) => `/machines/${encodeURIComponent(name)}/terminal`,
  /** The wizard — M9. Reserved segment: no machine is ever named `new`. */
  create: () => `/machines/new`,
} as const;

export const routeByPath = new Map(routes.map((r) => [r.path, r]));

/** Crumb trail for the top bar: /machines/web-1 → Machines › web-1. */
export function crumbsFor(pathname: string): { title: string; path: string }[] {
  const parts = pathname.split('/').filter(Boolean);
  if (parts[0] !== 'machines') {
    const hit = routeByPath.get('/' + parts[0]);
    return hit ? [{ title: hit.title, path: hit.path }] : [];
  }
  const out = [{ title: 'Machines', path: '/machines' }];
  if (parts[1] === 'new') {
    // The wizard: the reserved segment crumbles to its own title, not to a
    // machine detail that was never provisioned.
    out.push({ title: 'New machine', path: machineRoutes.create() });
    return out;
  }
  if (parts[1]) out.push({ title: decodeURIComponent(parts[1]), path: machineRoutes.detail(parts[1]) });
  if (parts[2] === 'logs') out.push({ title: 'Logs', path: machineRoutes.logs(parts[1]) });
  if (parts[2] === 'terminal') out.push({ title: 'Terminal', path: machineRoutes.terminal(parts[1]) });
  return out;
}