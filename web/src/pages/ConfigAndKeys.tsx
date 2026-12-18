/**
 * Config & Keys — the deployment's own config: environment variables, the
 * file mount (agents.md et al.), and the machine SSH keys. Edits go through
 * If-Match on the resourceVersion, so a stale editor loses the race and gets
 * the conflict by name instead of clobbering. File edits require typing the
 * confirmation word — the destructive end of the page.
 */

import { useEffect, useState } from 'react';
import { api, ApiError, errorName } from '../api/client';
import type { ConfigEnv, ConfigFile, ConfigFiles } from '../api/types';
import { Tabs } from '../components/Tabs';
import { Card, CardHead } from '../components/Card';
import { TypeToConfirm } from '../components/TypeToConfirm';
import { Fingerprint } from '../components/Fingerprint';
import { EmptyState, ErrorPanel } from '../components/EmptyState';
import { SkelRows } from '../components/Skeleton';
import { relTime } from '../lib/format';
import { machinesStore, toast } from '../state/app';
import { useStore } from '../state/store';

type TabId = 'env' | 'files' | 'keys';

export function ConfigAndKeys() {
  const [tab, setTab] = useState<TabId>('env');
  return (
    <>
      <div className="page-head">
        <h1>Config &amp; Keys</h1>
      </div>
      <Tabs
        tabs={[
          { id: 'env', label: 'Environment' },
          { id: 'files', label: 'Files' },
          { id: 'keys', label: 'Machine keys' },
        ]}
        active={tab}
        onSelect={(id) => setTab(id as TabId)}
      />
      {tab === 'env' && <EnvTab />}
      {tab === 'files' && <FilesTab />}
      {tab === 'keys' && <KeysTab />}
    </>
  );
}

function EnvTab() {
  const [env, setEnv] = useState<ConfigEnv | null>(null);
  const [err, setErr] = useState<Error | null>(null);
  const [editing, setEditing] = useState<string | null>(null);
  const [draft, setDraft] = useState('');

  const load = () => {
    setErr(null);
    api.configEnv().then(setEnv).catch((e) => setErr(e instanceof Error ? e : new Error(String(e))));
  };
  useEffect(load, []);

  const save = async (key: string) => {
    if (!env) return;
    try {
      const next = await api.putConfigEnv(key, draft, env.resourceVersion);
      setEnv(next);
      setEditing(null);
      toast(`${key} updated`);
    } catch (e) {
      toast(e instanceof ApiError && e.code === 'conflict' ? 'Conflict — someone else saved first. Re-read and retry.' : errorName(e), 'error');
      load();
    }
  };

  if (err) return <ErrorPanel err={err} onRetry={load} />;
  if (!env) return <SkelRows n={8} />;

  const entries = Object.entries(env.values);
  return (
    <Card>
      <CardHead title="Environment" />
      <div className="table-wrap">
        <table className="table stacks">
          <thead>
            <tr>
              <th>Key</th>
              <th>Value</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {entries.map(([k, v]) => (
              <tr key={k}>
                <td data-k="Key" style={{ fontFamily: 'var(--font-mono)' }}>
                  {k}
                </td>
                <td data-k="Value" style={{ fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-xs)', userSelect: 'all' }}>
                  {editing === k ? (
                    <input value={draft} onChange={(e) => setDraft(e.target.value)} autoFocus style={{ width: '100%' }} />
                  ) : (
                    v
                  )}
                </td>
                <td data-k="" style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                  {editing === k ? (
                    <>
                      <button className="btn btn-sm" onClick={() => setEditing(null)}>
                        Cancel
                      </button>{' '}
                      <button className="btn btn-sm btn-primary" onClick={() => save(k)} disabled={!draft}>
                        Save
                      </button>
                    </>
                  ) : (
                    <button
                      className="btn btn-sm btn-ghost"
                      onClick={() => {
                        setEditing(k);
                        setDraft(v);
                      }}
                    >
                      Edit
                    </button>
                  )}
                </td>
              </tr>
            ))}
            {entries.length === 0 && (
              <tr>
                <td data-k="" colSpan={3}>
                  No environment keys defined yet.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      {env.secretKeys && env.secretKeys.length > 0 && (
        <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
          Sourced from ade-agent-keys: {env.secretKeys.map((s) => s.name).join(', ')} — fingerprints only.
        </p>
      )}
    </Card>
  );
}

function FilesTab() {
  const [cfg, setCfg] = useState<ConfigFiles | null>(null);
  const [err, setErr] = useState<Error | null>(null);
  const [selected, setSelected] = useState<string | null>(null);
  const [draft, setDraft] = useState('');
  const [confirmWord, setConfirmWord] = useState('');

  const load = () => {
    setErr(null);
    api
      .configFiles()
      .then((c) => {
        setCfg(c);
        if (c.files[0]) {
          setSelected(c.files[0].name);
          setDraft(c.files[0].content);
        }
      })
      .catch((e) => setErr(e instanceof Error ? e : new Error(String(e))));
  };
  useEffect(load, []);

  const file = cfg?.files.find((f) => f.name === selected) ?? null;

  const pick = (f: ConfigFile) => {
    setSelected(f.name);
    setDraft(f.content);
    setConfirmWord('');
  };

  const save = async () => {
    if (!file || !cfg) return;
    try {
      const next = await api.putConfigFile(file.name, btoa(unescape(encodeURIComponent(draft))), 'edited via cmxweb', cfg.resourceVersion ?? '');
      setCfg(next);
      setConfirmWord('');
      toast(`${file.name} saved`);
    } catch (e) {
      toast(errorName(e), 'error');
      load();
    }
  };

  if (err) return <ErrorPanel err={err} onRetry={load} />;
  if (!cfg) return <SkelRows n={6} />;

  return (
    <div className="detail-grid">
      <Card>
        <CardHead title="File mount" />
        {cfg.files.length === 0 ? (
          <EmptyState glyph="⚒" title="No files mounted">
            Files added here land in the configmap mounted into every machine.
          </EmptyState>
        ) : (
          <div className="skel-rows" style={{ gap: 0 }}>
            {cfg.files.map((f) => (
              <button
                key={f.name}
                className="access-row"
                style={{
                  width: '100%',
                  textAlign: 'left',
                  border: 0,
                  borderBottom: '1px solid var(--border)',
                  background: f.name === selected ? 'var(--accent-subtle)' : 'transparent',
                  cursor: 'pointer',
                }}
                onClick={() => pick(f)}
              >
                <span className="v" style={{ color: 'var(--ink)' }}>
                  {f.name}
                </span>
                <span className="hint" style={{ marginLeft: 'auto' }}>
                  {f.size}B · {f.mount.mechanism}
                </span>
              </button>
            ))}
          </div>
        )}
      </Card>

      <Card>
        <CardHead title={file ? file.name : 'Editor'} />
        {file && (
          <>
            <p className="hint" style={{ marginBottom: 'var(--s-3)' }}>
              {file.mount.path} · {file.mount.persistsAcrossReplacement ? 'persists across replacement' : 'resets on replacement'} ·{' '}
              {file.mount.writableInPod ? 'writable in pod' : 'read-only in pod'}
            </p>
            <textarea
              value={draft}
              spellCheck={false}
              style={{
                width: '100%',
                minHeight: 280,
                fontFamily: 'var(--font-mono)',
                fontSize: 'var(--fs-xs)',
                lineHeight: 1.6,
                resize: 'vertical',
              }}
              onChange={(e) => {
                setDraft(e.target.value);
                setConfirmWord('');
              }}
            />
            <div style={{ marginTop: 'var(--s-3)' }}>
              <TypeToConfirm word={file.name} value={confirmWord} onChange={setConfirmWord} />
            </div>
            <div style={{ marginTop: 'var(--s-3)', display: 'flex', justifyContent: 'flex-end' }}>
              <button className="btn btn-sm btn-primary" onClick={save} disabled={confirmWord.trim() !== file.name || draft === file.content}>
                Save {file.name}
              </button>
            </div>
          </>
        )}
      </Card>
    </div>
  );
}


function KeysTab() {
  const machines = useStore(machinesStore);
  const [pickId, setPickId] = useState<string | null>(null);
  const [keys, setKeys] = useState<{ keys: { name: string; comment: string; fingerprint: string; addedAt: string; addedBy: string }[] } | null>(null);
  const [err, setErr] = useState<Error | null>(null);
  const [regen, setRegen] = useState('');

  useEffect(() => {
    if (machines.status === 'ready' && !pickId && machines.items[0]) setPickId(machines.items[0].id);
  }, [machines, pickId]);

  useEffect(() => {
    if (!pickId) return;
    setKeys(null);
    setErr(null);
    api
      .sessionKeys(pickId)
      .then((k) => setKeys(k))
      .catch((e) => setErr(e instanceof Error ? e : new Error(String(e))));
  }, [pickId]);

  useEffect(() => {
    if (machinesStore.get().status !== 'ready') {
      machinesStore.set({ status: 'loading', items: [] });
      void api
        .listSessions()
        .then((page) => machinesStore.set({ status: 'ready', items: [...page.items].sort((a, b) => a.id.localeCompare(b.id)) }))
        .catch(() => machinesStore.set({ status: 'error', items: [], error: 'unreachable' }));
    }
  }, []);

  const doRegen = async () => {
    if (!pickId) return;
    try {
      const r = await api.regenerateHostKey(pickId);
      setRegen('');
      toast(`Host key regenerated${r.restart.performed ? ' and applied after restart' : ''}`, 'warn');
      api
        .sessionKeys(pickId)
        .then(setKeys)
        .catch(() => undefined);
    } catch (e) {
      toast(errorName(e), 'error');
    }
  };

  return (
    <Card>
      <CardHead title="Machine SSH keys">
        {machines.items.length > 0 && (
          <select
            value={pickId ?? ''}
            onChange={(e) => setPickId(e.target.value)}
            style={{ marginLeft: 'auto', width: 'auto' }}
            aria-label="Machine"
          >
            {machines.items.map((m) => (
              <option key={m.id} value={m.id}>
                {m.id}
              </option>
            ))}
          </select>
        )}
      </CardHead>
      {!pickId && <SkelRows n={4} />}
      {err && <ErrorPanel err={err} onRetry={() => pickId && setKeys(null)} />}
      {keys && (
        <>
          <div className="table-wrap">
            <table className="table stacks">
              <thead>
                <tr>
                  <th>Key</th>
                  <th>Fingerprint</th>
                  <th>Added</th>
                </tr>
              </thead>
              <tbody>
                {keys.keys.map((k) => (
                  <tr key={k.fingerprint}>
                    <td data-k="Key" style={{ fontFamily: 'var(--font-mono)', fontSize: 'var(--fs-xs)' }}>
                      {k.comment || k.name}
                    </td>
                    <td data-k="Fingerprint">
                      <Fingerprint fingerprint={k.fingerprint} />
                    </td>
                    <td data-k="Added" className="num">
                      {k.addedBy} · {relTime(k.addedAt)}
                    </td>
                  </tr>
                ))}
                {keys.keys.length === 0 && (
                  <tr>
                    <td data-k="" colSpan={3}>
                      No authorized keys yet.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          <div style={{ marginTop: 'var(--s-5)' }}>
            <TypeToConfirm word="regenerate" value={regen} onChange={setRegen} hint="Rotates the host key; clients will see a host-key change on next connect." />
            <div style={{ marginTop: 'var(--s-3)', display: 'flex', justifyContent: 'flex-end' }}>
              <button className="btn btn-sm btn-danger" onClick={doRegen} disabled={regen.trim() !== 'regenerate'}>
                Regenerate host key
              </button>
            </div>
          </div>
        </>
      )}
    </Card>
  );
}