/**
 * UsersAdmin — the admin surface wp-users-rbac adds: every account the table
 * holds, and per account the three writes an administrator owns — the role
 * (row 31), the namespace grants (rows 41–43, via the same
 * NamespaceGrantPanel Settings mounts for the visitor themself, never a second
 * grant UI), and the API tokens (row 32).
 *
 * It is a **section of Settings**, not a routed page, and that is a constraint,
 * not a preference: 10-settings pins the Settings grid's three card headings and
 * 12-command-palette pins the palette list to the route table — neither journey
 * is this package's to edit, and the route table feeds both. The section rides
 * below the existing panel, outside `.detail-grid`, and Settings mounts it only
 * for an admin (the component guards again), so a member's Settings is
 * byte-for-byte what it was.
 *
 * Identities arrive by OIDC login or from the auth Secret — there is no create
 * route, by the user's own ruling: an admin cannot mint an identity that has
 * never authenticated. The surface therefore manages, it does not provision.
 *
 * The list is `x-role: admin` (§9.1), so a non-admin visitor never issues the
 * read at all — Settings does not mount the section for one, and the component
 * guards again if ever mounted directly. That is also why machine reachability
 * can be derived from this read on the machine detail page — the predicate's
 * inputs are admin-only by construction.
 *
 * Writes follow the two established patterns:
 *   - the role write is the §1.7 dance MachineDetail's lifecycle actions run:
 *     ?dryRun=true probe under one Idempotency-Key, the server-computed plan
 *     in the ConfirmDialog, the confirmed replay under the same key (B4);
 *   - token revocation is destructive and goes through TypeToConfirm, the
 *     NamespaceGrantPanel shape; issuance shows its cleartext exactly once
 *     (§2.4 — the response carries it, no route re-reveals it).
 */

import { useCallback, useEffect, useState } from 'react';
import { api, newIdempotencyKey } from '../api/client';
import type { ApiToken, Role, TokenCreateResult, User } from '../api/types';
import { isDryRun } from '../api/types';
import { toast } from '../state/app';
import { sessionStore } from '../state/app';
import { useStore } from '../state/store';
import { Card, CardHead } from '../components/Card';
import { EmptyState, ErrorPanel } from '../components/EmptyState';
import { ConfirmDialog, type PlanLine, type PlanState } from '../components/ConfirmDialog';
import { NamespaceGrantPanel } from '../components/NamespaceGrantPanel';
import { TypeToConfirm } from '../components/TypeToConfirm';
import { displayValue, relTime } from '../lib/format';

const ROLES: Role[] = ['read-only', 'member', 'admin'];

interface PendingRole {
  user: User;
  role: Role;
  /** The key the dry-run probe used — the confirmed write replays under it (B4). */
  key: string;
  plan: PlanState;
}

/** Plan lines from a DryRunResponse body — the same derivation MachineDetail.tsx runs. */
function planLines(d: { before?: Record<string, unknown>; after?: Record<string, unknown>; sideEffects?: string[] }): PlanLine[] {
  const keys = [...new Set([...Object.keys(d.before ?? {}), ...Object.keys(d.after ?? {})])];
  const lines = keys.map((k) => ({ label: k, before: displayValue(d.before?.[k]), after: displayValue(d.after?.[k]) }));
  for (const s of d.sideEffects ?? []) lines.push({ label: 'side effect', before: '—', after: s });
  return lines;
}

export function UsersAdmin() {
  const me = useStore(sessionStore).me;
  const isAdmin = me?.role === 'admin';
  const [users, setUsers] = useState<User[] | null>(null);
  const [err, setErr] = useState<Error | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [pending, setPending] = useState<PendingRole | null>(null);

  const load = useCallback(async () => {
    setErr(null);
    try {
      const list = await api.listUsers();
      setUsers(list.users ?? []);
    } catch (e) {
      setErr(e instanceof Error ? e : new Error(String(e)));
    }
  }, []);

  useEffect(() => {
    // The non-admin guard first: a member never issues the admin-only read, so
    // the page cannot 403 its way into an error panel — it says why instead.
    if (!isAdmin) return;
    void load();
  }, [isAdmin, load]);

  const selected = (users ?? []).find((u) => u.id === selectedId) ?? null;

  /** The §1.7 probe: dry-run under the key, then the server-computed plan into the dialog. */
  const ask = (user: User, role: Role): void => {
    const p: PendingRole = { user, role, key: newIdempotencyKey(), plan: { status: 'loading' } };
    setPending(p);
    void (async () => {
      try {
        const res = await api.putUserRole(user.id ?? user.username ?? '', { role }, { dryRun: true, idempotencyKey: p.key });
        if (isDryRun(res)) {
          setPending((cur) => (cur && cur.key === p.key ? { ...cur, plan: { status: 'ready', lines: planLines(res) } } : cur));
        } else {
          // A server that answers the probe with the write's result: the write
          // already landed, so close the dialog and reload the truth.
          setPending(null);
          void load();
        }
      } catch (e) {
        setPending((cur) => (cur && cur.key === p.key ? { ...cur, plan: { status: 'failed', message: String(e) } } : cur));
      }
    })();
  };

  /** The confirmed replay — same key as the probe (B4), ?confirm=true so the gate executes. */
  const runRole = async (p: PendingRole): Promise<void> => {
    try {
      await api.putUserRole(p.user.id ?? p.user.username ?? '', { role: p.role }, { confirm: true, idempotencyKey: p.key });
      toast(`${p.user.username} is now ${p.role}`);
      setPending(null);
      await load();
    } catch (e) {
      setPending(null);
      toast(e instanceof Error ? e.message : String(e), 'error');
    }
  };

  return (
    <section className="users-admin" aria-label="Administration">
      {!isAdmin ? (
        // Defense in depth: Settings gates the section on the role, so this
        // branch only fires if the component is ever mounted directly.
        <EmptyState glyph="⚉" title="Administrators only">
          <p>
            Managing accounts is an administrator action: the user list itself is <code>x-role: admin</code> (api.md §9.1),
            so no read is issued for a {me?.role ?? 'signed-in'} visitor. Identities arrive by OIDC login or from the auth
            Secret — ask an administrator for a role or a namespace grant.
          </p>
        </EmptyState>
      ) : (
        <>
          {err && <ErrorPanel err={err} onRetry={() => void load()} />}
          {!err && !users && <div className="skel-rows" aria-busy="true" />}
          {users && (
            <>
              {selected ? (
                <UserAdmin user={selected} onBack={() => setSelectedId(null)} onAskRole={ask} />
              ) : (
                <Card>
                  <CardHead title={`Accounts (${users.length})`} />
                  {users.length === 0 ? (
                    <p className="hint">
                      No accounts yet — identities appear here when someone first signs in (OIDC), or from the auth Secret's
                      users list.
                    </p>
                  ) : (
                    <table className="table">
                      <thead>
                        <tr>
                          <th>username</th>
                          <th>source</th>
                          <th>role</th>
                          <th>tokens</th>
                          <th>namespaces</th>
                          <th />
                        </tr>
                      </thead>
                      <tbody>
                        {users.map((u) => (
                          <tr key={u.id ?? u.username}>
                            <td style={{ fontFamily: 'var(--font-mono)' }}>{u.username}</td>
                            <td>{u.source ?? '—'}</td>
                            <td>
                              <span className={`chip chip-${u.role === 'admin' ? 'warn' : 'ok'}`}>{u.role ?? '—'}</span>
                            </td>
                            <td>{u.tokenCount ?? 0}</td>
                            <td>{(u.namespaces ?? []).length}</td>
                            <td>
                              <button className="btn btn-sm" onClick={() => setSelectedId(u.id ?? u.username ?? null)}>
                                Manage
                              </button>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  )}
                  <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
                    There is no create here by design: an identity exists only once it has authenticated (OIDC) or been listed
                    in <code>Secret/cmux-manager-web-auth</code>.
                  </p>
                </Card>
              )}
            </>
          )}
        </>
      )}
      {pending && (
        <ConfirmDialog
          title={`Change ${pending.user.username}'s role`}
          plan={pending.plan}
          confirmLabel={`Set ${pending.role}`}
          danger={pending.role === 'read-only' && pending.user.role === 'admin'}
          onConfirm={() => runRole(pending)}
          onCancel={() => setPending(null)}
        >
          <p>Roles resolve per request (§2.3): the change takes effect on the account's next request, grants included.</p>
        </ConfirmDialog>
      )}
    </section>
  );
}

/** One account's management column: identity, role, grants (the reused panel), tokens. */
function UserAdmin({ user, onBack, onAskRole }: { user: User; onBack: () => void; onAskRole: (user: User, role: Role) => void }) {
  const id = user.id ?? user.username ?? '';

  return (
    <>
      <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--s-3)', margin: 'var(--s-4) 0 var(--s-3)' }}>
        <button className="btn btn-sm" onClick={onBack}>
          ← All accounts
        </button>
        <h2 style={{ margin: 0, fontFamily: 'var(--font-mono)' }}>{user.username}</h2>
      </div>
      <div className="detail-grid">
        <Card>
          <CardHead title="Identity" />
          <div className="kv">
            <span className="k">id</span>
            <span className="v" style={{ fontFamily: 'var(--font-mono)' }}>{id}</span>
          </div>
          <div className="kv">
            <span className="k">source</span>
            <span className="v">{user.source ?? '—'}</span>
          </div>
          {user.sub && (
            <div className="kv">
              <span className="k">sub</span>
              <span className="v" style={{ fontFamily: 'var(--font-mono)', overflowWrap: 'anywhere' }}>{user.sub}</span>
            </div>
          )}
          <div className="kv">
            <span className="k">role</span>
            <span className="v">
              <span className={`chip chip-${user.role === 'admin' ? 'warn' : 'ok'}`}>{user.role ?? '—'}</span>
            </span>
          </div>
          <div className="field" style={{ marginTop: 'var(--s-3)' }}>
            <label htmlFor={`role-${id}`}>Change role</label>
            <div style={{ display: 'flex', gap: 'var(--s-2)' }}>
              <select
                id={`role-${id}`}
                defaultValue={user.role ?? 'read-only'}
                data-testid="role-select"
                onChange={() => undefined}
              >
                {ROLES.map((r) => (
                  <option key={r} value={r}>
                    {r}
                  </option>
                ))}
              </select>
              <button
                className="btn btn-sm btn-primary"
                disabled={user.role === undefined}
                onClick={(e) => {
                  const sel = (e.currentTarget.previousElementSibling as HTMLSelectElement).value as Role;
                  if (sel !== user.role) onAskRole(user, sel);
                }}
              >
                Apply…
              </button>
            </div>
          </div>
          <p className="hint" style={{ marginTop: 'var(--s-3)' }}>
            The dialog shows the server-computed plan; roles resolve per request, so the change lands on the account's next
            request.
          </p>
        </Card>

        <NamespaceGrantPanel userId={id} />

        <TokenPanel userId={id} defaultRole={user.role ?? 'member'} />
      </div>
    </>
  );
}

/**
 * TokenPanel — the account's API tokens: the metadata list (§2.4: values are
 * stored hashed and never re-revealed), the issuance form whose answer carries
 * the cleartext exactly once, and the TypeToConfirm-guarded revoke.
 */
function TokenPanel({ userId, defaultRole }: { userId: string; defaultRole: Role }) {
  const [tokens, setTokens] = useState<ApiToken[] | null>(null);
  const [err, setErr] = useState<Error | null>(null);
  const [created, setCreated] = useState<TokenCreateResult | null>(null);
  const [name, setName] = useState('');
  const [role, setRole] = useState<Role>(defaultRole);
  const [busy, setBusy] = useState(false);
  const [removing, setRemoving] = useState<string | null>(null);
  const [confirmWord, setConfirmWord] = useState('');

  const load = useCallback(async () => {
    try {
      const list = await api.listUserTokens(userId);
      setTokens(list.tokens ?? []);
    } catch (e) {
      setErr(e instanceof Error ? e : new Error(String(e)));
    }
  }, [userId]);

  useEffect(() => {
    void load();
  }, [load]);

  const issue = async (): Promise<void> => {
    if (busy || !name.trim()) return;
    setBusy(true);
    setErr(null);
    try {
      const key = newIdempotencyKey();
      const body = { name: name.trim(), role };
      let result = await api.createUserToken(userId, body, { idempotencyKey: key });
      if (isDryRun(result)) result = await api.createUserToken(userId, body, { idempotencyKey: key, confirm: true });
      if (!isDryRun(result)) setCreated(result);
      setName('');
      await load();
    } catch (e) {
      setErr(e instanceof Error ? e : new Error(String(e)));
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (): Promise<void> => {
    if (busy || !removing || confirmWord.trim() !== removing) return;
    setBusy(true);
    try {
      const key = newIdempotencyKey();
      await api.deleteUserToken(userId, removing, { idempotencyKey: key });
      toast(`Revoked ${removing}`);
      setRemoving(null);
      setConfirmWord('');
      setCreated(null);
      await load();
    } catch (e) {
      setErr(e instanceof Error ? e : new Error(String(e)));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card>
      <CardHead title="API tokens" />
      {err && (
        <div style={{ marginBottom: 'var(--s-3)' }}>
          <ErrorPanel err={err} onRetry={() => setErr(null)} />
        </div>
      )}
      {created && (
        <div className="token-reveal" style={{ marginBottom: 'var(--s-3)' }}>
          <p className="hint">
            Copy it now — this is the only time the value is shown (§2.4: stored hashed, never re-revealed).
          </p>
          <code style={{ fontFamily: 'var(--font-mono)', overflowWrap: 'anywhere' }}>{created.token}</code>
          <div style={{ marginTop: 'var(--s-2)' }}>
            <button className="btn btn-sm" onClick={() => setCreated(null)}>
              Dismiss
            </button>
          </div>
        </div>
      )}
      {!tokens ? (
        <div className="skel-rows" aria-busy="true" />
      ) : tokens.length === 0 ? (
        <p className="hint">No active tokens — a token authorizes identically to a cookie session (§2.4).</p>
      ) : (
        <table className="table">
          <thead>
            <tr>
              <th>id</th>
              <th>name</th>
              <th>role</th>
              <th>created</th>
              <th>last used</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {tokens.map((t) => (
              <tr key={t.id}>
                <td style={{ fontFamily: 'var(--font-mono)' }}>{t.id}</td>
                <td>{t.name ?? '—'}</td>
                <td>{t.role ?? '—'}</td>
                <td>{relTime(t.createdAt)}</td>
                <td>{t.lastUsedAt ? relTime(t.lastUsedAt) : 'never'}</td>
                <td>
                  <button
                    className="btn btn-sm btn-danger"
                    onClick={() => {
                      setRemoving(t.id ?? null);
                      setConfirmWord('');
                    }}
                    disabled={busy}
                  >
                    Revoke
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {removing && (
        <div className="grant-confirm">
          <TypeToConfirm
            word={removing}
            value={confirmWord}
            onChange={setConfirmWord}
            hint="Revocation is final — a revoked token cannot be un-revoked (§9.2); the owner mints a new one."
          />
          <div style={{ marginTop: 'var(--s-3)', display: 'flex', justifyContent: 'flex-end' }}>
            <button className="btn btn-sm btn-danger" onClick={revoke} disabled={confirmWord.trim() !== removing || busy}>
              Revoke {removing}
            </button>
          </div>
        </div>
      )}
      <div className="token-add">
        <div className="field">
          <label htmlFor="token-name">Name</label>
          <input id="token-name" value={name} spellCheck={false} autoComplete="off" placeholder="e.g. ci" onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="token-role">Role (narrower than the owner's is allowed, wider never)</label>
          <select id="token-role" value={role} onChange={(e) => setRole(e.target.value as Role)}>
            {ROLES.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
        </div>
        <div style={{ marginTop: 'var(--s-3)', display: 'flex', justifyContent: 'flex-end' }}>
          <button className="btn btn-sm btn-primary" onClick={issue} disabled={!name.trim() || busy}>
            Issue token
          </button>
        </div>
      </div>
    </Card>
  );
}