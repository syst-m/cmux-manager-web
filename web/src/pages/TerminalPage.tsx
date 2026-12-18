/**
 * Terminal — the browser-side shell into one machine, over the SPDY exec
 * bridge. The bar carries the identity and the connect hint; the body is the
 * xterm surface. Known-hosts guidance rides along because first connects are
 * where users get stuck.
 */

import { lazy, Suspense, useEffect, useState } from 'react';
import { useParams } from 'react-router-dom';
import { api } from '../api/client';
import type { ConnectInfo } from '../api/types';
import { SkelRows } from '../components/Skeleton';

// xterm.js only ever renders on this one route — lazy-loading it (and its
// stylesheet) keeps the whole terminal stack out of the initial bundle.
const Terminal = lazy(() => import('../components/Terminal').then((m) => ({ default: m.Terminal })));

export function TerminalPage() {
  const { name = '' } = useParams<{ name: string }>();
  const [conn, setConn] = useState<ConnectInfo | null>(null);

  useEffect(() => {
    api
      .sessionConnect(name)
      .then(setConn)
      .catch(() => setConn(null));
  }, [name]);

  return (
    <>
      <div className="page-head">
        <h1 style={{ fontFamily: 'var(--font-mono)' }}>{name}</h1>
        <span className="hint">terminal</span>
      </div>
      <div className="term-bar">
        <span style={{ fontFamily: 'var(--font-mono)' }}>{name}</span>
        <span className="sp" />
        <span className="ctl" title={conn?.knownHosts?.note ?? 'exec via pods/exec'}>
          ws/exec {conn?.ssh ? `· ${conn.ssh.host}:${conn.ssh.port}` : ''}
        </span>
      </div>
      <Suspense
        fallback={
          <div className="term" style={{ minHeight: 320 }}>
            <SkelRows n={6} />
          </div>
        }
      >
        <Terminal session={name} />
      </Suspense>
      {conn?.knownHosts && (
        <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
          {conn.knownHosts.note} {conn.knownHosts.fix}
        </p>
      )}
    </>
  );
}