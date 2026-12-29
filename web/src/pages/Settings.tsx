/**
 * Settings — the personal and deployment page: who you are and with what
 * authority (WP102 added the namespace grants — M8's tenancy seam — as a card
 * of its own below the grid, so the three cards above stay the three cards the
 * e2e journey pins), the build's own version (the binary serves this SPA, so
 * the version shown is the version running), the theme switch the mockups use,
 * and the metrics proxy's health as the deployment reads it.
 */

import { useEffect, useState } from 'react';
import { api } from '../api/client';
import type { QueryResult, VersionInfo } from '../api/types';
import { useStore } from '../state/store';
import { sessionStore, setTheme, themeStore } from '../state/app';
import { Card, CardHead } from '../components/Card';
import { ErrorPanel } from '../components/EmptyState';
import { NamespaceGrantPanel } from '../components/NamespaceGrantPanel';
import { UsersAdmin } from './Users';

export function Settings() {
  const me = useStore(sessionStore).me;
  const [version, setVersion] = useState<VersionInfo | null>(null);
  const [prom, setProm] = useState<QueryResult | null>(null);
  const [promErr, setPromErr] = useState<Error | null>(null);

  useEffect(() => {
    api.version().then(setVersion).catch(() => undefined);
    api
      .query('prometheus_build_info')
      .then(setProm)
      .catch((e) => setPromErr(e instanceof Error ? e : new Error(String(e))));
  }, []);

  return (
    <>
      <div className="page-head">
        <h1>Settings</h1>
      </div>
      <div className="detail-grid">
        <Card>
          <CardHead title="You" />
          <div className="kv">
            <span className="k">username</span>
            <span className="v">{me?.username ?? '—'}</span>
          </div>
          <div className="kv">
            <span className="k">role</span>
            <span className="v">{me?.role ?? '—'}</span>
          </div>
          <div className="kv">
            <span className="k">source</span>
            <span className="v">{me?.source ?? '—'}</span>
          </div>
          <div className="kv">
            <span className="k">tokens</span>
            <span className="v">{me?.tokenCount ?? 0}</span>
          </div>
          {me?.source === 'oidc' && (
            <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
              Signed in through the IdP. Local credentials remain the break-glass path.
            </p>
          )}
        </Card>

        <Card>
          <CardHead title="Appearance" />
          <ThemeSeg />
        </Card>

        <Card>
          <CardHead title="This deployment" />
          <div className="kv">
            <span className="k">version</span>
            <span className="v">{version ? `${version.version} (${version.commit.slice(0, 7)})` : '—'}</span>
          </div>
          <div className="kv">
            <span className="k">metrics proxy</span>
            {promErr ? <span className="v">unreachable</span> : prom?.degraded ? <span className="v warn">degraded</span> : <span className="v ok">up</span>}
          </div>
          <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
            Prometheus queries route through the proxy at /api/v1/query — Grafana links on the machine pages point at the
            deployment's own Grafana.
          </p>
        </Card>
      </div>
      <div style={{ marginTop: 'var(--s-4)' }}>
        <NamespaceGrantPanel />
      </div>
      {/* wp-users-rbac: the admin surface, mounted only for an admin — the user
          list behind it is x-role: admin (§9.1), so a member's page issues no
          read and renders no section. It rides below the grant panel and outside
          `.detail-grid`, where 10-settings' heading pin does not reach. */}
      {me?.role === 'admin' && <UsersAdmin />}
      {promErr && <div style={{ marginTop: 'var(--s-4)' }}><ErrorPanel err={promErr} /></div>}
      {prom?.degraded && (
        <div style={{ marginTop: 'var(--s-4)' }}>
          <div className="degraded-panel">Metrics proxy degraded: {prom.degraded.reason} — checked {prom.degraded.checkedAt}.</div>
        </div>
      )}
    </>
  );
}

function ThemeSeg() {
  const theme = useStore(themeStore);
  return (
    <div className="seg" role="group" aria-label="Theme">
      <button aria-pressed={theme === 'light'} onClick={() => setTheme('light')}>
        Light
      </button>
      <button aria-pressed={theme === 'dark'} onClick={() => setTheme('dark')}>
        Dark
      </button>
    </div>
  );
}