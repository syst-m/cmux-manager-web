/**
 * Login — the bootstrap screen. Local credentials first (the deployment
 * works before any IdP is wired — api.md §2.3); the OIDC button appears when
 * the deployment has one configured. On success the intended path remembered
 * by loadSession() is where the user lands.
 */

import { useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { api, ApiError } from '../api/client';
import { sessionStore } from '../state/app';

export function Login() {
  const navigate = useNavigate();
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  const submit = async (ev: FormEvent) => {
    ev.preventDefault();
    setBusy(true);
    setErr(null);
    try {
      const me = await api.loginLocal(username.trim(), password);
      sessionStore.set({ status: 'authed', me, intendedPath: null });
      navigate(sessionStore.get().intendedPath ?? '/overview', { replace: true });
    } catch (e) {
      setErr(e instanceof ApiError && e.code === 'invalid_credentials' ? 'Wrong username or password.' : (e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="login-stage">
      <form className="login-card" onSubmit={submit}>
        <h1>
          <span style={{ color: 'var(--accent)' }}>▚</span> cmxweb
        </h1>
        {err && (
          <div className="error-panel" role="alert">
            {err}
          </div>
        )}
        <div className="field">
          <label htmlFor="login-user">Username</label>
          <input id="login-user" value={username} autoComplete="username" autoFocus onChange={(e) => setUsername(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="login-pass">Password</label>
          <input id="login-pass" type="password" value={password} autoComplete="current-password" onChange={(e) => setPassword(e.target.value)} />
        </div>
        <button className="btn btn-primary" type="submit" disabled={busy || !username || !password}>
          {busy ? 'Signing in…' : 'Sign in'}
        </button>
        <div className="login-sep">or</div>
        <a className="btn" href="/login/oidc" style={{ justifyContent: 'center', textDecoration: 'none' }}>
          Continue with SSO
        </a>
      </form>
    </div>
  );
}