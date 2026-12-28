/**
 * CreateMachine — the v2 3.1 wizard, M9's web half: name, runtime (cmux/orca —
 * D8's template choice), image, resources, storage size, owner, key. It renders
 * all of them; the wire body carries the four `MachineCreateRequest` declares
 * plus the name in the path — the render takes only what it needs:
 *
 *   - name      → POST /api/v1/sessions/{id}
 *   - namespace → body.namespace — one the caller's grant set carries (M9)
 *   - runtime   → body.template — cmux or orca
 *   - image     → body.image — optional; empty takes the template's default
 *                 (F110, closed: the default is the pinned newest registry tag,
 *                 DEFAULT_IMAGES below)
 *   - owner     → body.owner — empty takes the actor
 *
 * Resources, storage size and key are the machine template's committed values
 * (500m / 1Gi / 20Gi, the template's ssh secret); the form shows them so the
 * wizard names every field v2 3.1 does, and they travel read-only until a
 * milestone carries them through the body.
 *
 * The write is the §1.7 shape: one Idempotency-Key minted for the logical
 * operation. Provisioning is not delete-adjacent (OQ-3's flagged set stays
 * scale and host-key regeneration), so a bare POST executes — but the answer is
 * the `anyOf` union either way, so a DryRunResponse arm replays under the same
 * key with ?confirm=true, the pair NamespaceGrantPanel established. On success
 * the wizard lands on the machine's detail page.
 */

import { useState, type FormEvent } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { ApiError, api, newIdempotencyKey } from '../api/client';
import { isDryRun } from '../api/types';
import { ErrorPanel } from '../components/EmptyState';
import { sessionStore, toast } from '../state/app';
import { useStore } from '../state/store';
import { machineRoutes } from '../routes';

/** The template's committed values the form shows read-only (internal/kube/machine.go's defaults). */
const TEMPLATE_DEFAULTS = {
  cpu: '500m',
  memory: '1Gi',
  storage: '20Gi',
  key: 'cmux-ssh-key',
} as const;

/**
 * The template's default image — the newest tag each machine repo carried in the
 * internal registry when the default was pinned (2026-12-28). This mirrors
 * internal/kube/machine.go's defaultMachineImages, which is the server's single
 * source: a blank field takes the template's default there, and this pre-fills the
 * same value here so the user sees what a blank field would provision. Update the
 * two together when a newer version is pushed — resolve the newest tag against the
 * registry (tag → digest → config.created), then change both. Pinned, deliberately
 * not `latest` and not a registry lookup at create time — see machine.go's comment.
 */
const DEFAULT_IMAGES: Record<'cmux' | 'orca', string> = {
  cmux: '10.10.111.134:5000/ade-sandbox/cmux:v1.0.2',
  orca: '10.10.111.134:5000/ade-sandbox/orca:v1.0.0',
};

/**
 * F103: the name's client-side grammar — a DNS label, the shape a StatefulSet
 * (and therefore a machine) can be named. The server's `dnsNameish` is looser;
 * this is stricter on purpose, so the round trip is not the first place a typo
 * shows up.
 */
const DNS_LABEL = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/;

/**
 * F105: the {id} values the route tree reserves — `new` is this very wizard
 * at /machines/new. The server rejects the same set with validation_failed;
 * the wizard catches it before the round trip, the way it catches the grammar.
 */
const RESERVED_SEGMENTS = new Set(['new']);

export function CreateMachine() {
  const me = useStore(sessionStore).me;
  const navigate = useNavigate();
  const [name, setName] = useState('');
  const [namespace, setNamespace] = useState(me?.namespaces?.[0] ?? '');
  const [template, setTemplate] = useState<'cmux' | 'orca'>('cmux');
  // Pre-filled with the template's default (F110): the user sees what a blank field
  // would provision, and clearing the field takes that default — the server's own rule.
  const [image, setImage] = useState<string>(DEFAULT_IMAGES.cmux);
  const [owner, setOwner] = useState(me?.username ?? '');
  const [busy, setBusy] = useState(false);
  // F103: the whole error, not its name. The grant panel hands the ApiError to
  // ErrorPanel and the user reads *what* failed, not just which code it wore.
  const [err, setErr] = useState<Error | null>(null);
  // The id the failed submit named — the 409 link points at the machine that
  // exists, not at whatever the name field holds after the error.
  const [errName, setErrName] = useState('');

  /**
   * The runtime toggle, and the one field it moves with it: while the image still
   * holds the outgoing runtime's default, the field follows the toggle to the new
   * runtime's default — a blank-or-default field means "I want the default", and
   * the default of *this* runtime is what the user asked for. A typed value is a
   * choice and stays.
   */
  const pickTemplate = (next: 'cmux' | 'orca'): void => {
    if (image === DEFAULT_IMAGES[template]) setImage(DEFAULT_IMAGES[next]);
    setTemplate(next);
  };

  const submit = async (ev: FormEvent): Promise<void> => {
    ev.preventDefault();
    const id = name.trim();
    const ns = namespace.trim();
    // F103: the name is validated before the round trip — a space or an
    // uppercase letter used to travel to the server and come back as a bare
    // `validation_failed`. The grammar is a DNS label: what a StatefulSet can
    // be named, and what the URL it rides in can carry.
    if (!id) {
      setErrName('');
      setErr(new ApiError({ code: 'validation_failed', message: 'The machine needs a name — it rides in the URL.', requestId: 'client' }, 422));
      return;
    }
    if (!DNS_LABEL.test(id)) {
      setErrName(id);
      setErr(
        new ApiError(
          {
            code: 'validation_failed',
            message: `“${id}” is not a DNS label — lowercase letters, digits and dashes, starting and ending alphanumeric (the server enforces the same grammar).`,
            requestId: 'client',
          },
          422,
        ),
      );
      return;
    }
    if (RESERVED_SEGMENTS.has(id)) {
      setErrName(id);
      setErr(
        new ApiError(
          {
            code: 'validation_failed',
            message: `“${id}” is reserved — it names a route of the manager (this wizard lives at /machines/new), not a machine. The server rejects the same name.`,
            requestId: 'client',
          },
          422,
        ),
      );
      return;
    }
    if (!ns) {
      setErrName('');
      setErr(new ApiError({ code: 'validation_failed', message: 'The target namespace is required — one the caller’s grant set carries (M9).', requestId: 'client' }, 422));
      return;
    }
    // F110: the image is no longer required — a blank field takes the template's
    // default (the pinned newest registry tag), the server's own rule, and the
    // field is pre-filled with that default so the blank only ever arrives when
    // the user clears it deliberately. There is nothing to catch here the way the
    // name and the namespace have something to catch.
    setBusy(true);
    setErr(null);
    const key = newIdempotencyKey();
    try {
      const body = { namespace: ns, template, image: image.trim(), owner: owner.trim() };
      const planned = await api.createMachine(id, body, { idempotencyKey: key });
      if (isDryRun(planned)) await api.createMachine(id, body, { idempotencyKey: key, confirm: true });
      toast(`Provisioned ${id}`);
      navigate(machineRoutes.detail(id));
    } catch (e) {
      setBusy(false);
      setErrName(id);
      setErr(e instanceof Error ? e : new Error(String(e)));
    }
  };

  return (
    <>
      <div className="page-head">
        <h1>New machine</h1>
        <span className="hint">provisioned by POST /api/v1/sessions/&#123;id&#125;</span>
      </div>

      <form className="wizard" onSubmit={(e) => void submit(e)} aria-label="New machine" style={{ maxWidth: 560 }}>
        <div className="field">
          <label htmlFor="machine-name">Name</label>
          <input
            id="machine-name"
            value={name}
            spellCheck={false}
            autoComplete="off"
            placeholder="e.g. cmux-sam-1"
            style={{ fontFamily: 'var(--font-mono)' }}
            onChange={(e) => setName(e.target.value)}
          />
          <span className="hint">The machine's identity — a DNS label; it rides in the URL.</span>
        </div>

        <div className="field">
          <label htmlFor="machine-namespace">Namespace</label>
          <input
            id="machine-namespace"
            value={namespace}
            spellCheck={false}
            autoComplete="off"
            placeholder={me?.namespaces?.join(', ') ?? 'e.g. ade-sandbox'}
            style={{ fontFamily: 'var(--font-mono)' }}
            onChange={(e) => setNamespace(e.target.value)}
          />
          <span className="hint">One your grant set carries; created when granted but absent.</span>
        </div>

        <div className="field">
          <label>Runtime</label>
          <div className="seg" role="group" aria-label="Runtime">
            <button type="button" aria-pressed={template === 'cmux'} onClick={() => pickTemplate('cmux')}>
              cmux
            </button>
            <button type="button" aria-pressed={template === 'orca'} onClick={() => pickTemplate('orca')}>
              orca
            </button>
          </div>
          <span className="hint">D8's two machine templates — the bundle renders from the one you pick.</span>
        </div>

        <div className="field">
          <label htmlFor="machine-image">Image</label>
          <input
            id="machine-image"
            value={image}
            spellCheck={false}
            autoComplete="off"
            placeholder={`e.g. ${DEFAULT_IMAGES.cmux}`}
            style={{ fontFamily: 'var(--font-mono)' }}
            onChange={(e) => setImage(e.target.value)}
          />
          <span className="hint">
            The image the machine runs — pre-filled with the {template} default, the newest tag in the
            registry; clear it to take the template's default.
          </span>
        </div>

        <div className="field">
          <label htmlFor="machine-owner">Owner</label>
          <input
            id="machine-owner"
            value={owner}
            spellCheck={false}
            autoComplete="off"
            style={{ fontFamily: 'var(--font-mono)' }}
            onChange={(e) => setOwner(e.target.value)}
          />
          <span className="hint">Who the cmux.io/owner stamp names; empty takes you.</span>
        </div>

        <fieldset style={{ border: 0, padding: 0, margin: 0 }}>
          <legend style={{ padding: 0 }}>Template spec</legend>
          <div className="field">
            <label htmlFor="machine-cpu">Resources · cpu</label>
            <input id="machine-cpu" value={TEMPLATE_DEFAULTS.cpu} readOnly style={{ fontFamily: 'var(--font-mono)' }} />
          </div>
          <div className="field">
            <label htmlFor="machine-memory">Resources · memory</label>
            <input id="machine-memory" value={TEMPLATE_DEFAULTS.memory} readOnly style={{ fontFamily: 'var(--font-mono)' }} />
          </div>
          <div className="field">
            <label htmlFor="machine-storage">Storage size</label>
            <input id="machine-storage" value={TEMPLATE_DEFAULTS.storage} readOnly style={{ fontFamily: 'var(--font-mono)' }} />
          </div>
          <div className="field">
            <label htmlFor="machine-key">Key</label>
            <input id="machine-key" value={TEMPLATE_DEFAULTS.key} readOnly style={{ fontFamily: 'var(--font-mono)' }} />
          </div>
          <span className="hint">The template's committed values — shown because v2 3.1 names them; they travel read-only.</span>
        </fieldset>

        {err && (
          <div>
            <ErrorPanel err={err} />
            {/* F103: a 409 means the name is taken — say which machine and
                where to look at it, instead of the bare word "conflict". */}
            {err instanceof ApiError && err.status === 409 && (
              <p style={{ marginTop: 'var(--s-2)' }}>
                A machine named <code style={{ fontFamily: 'var(--font-mono)' }}>{errName}</code> already exists —{' '}
                <Link to={machineRoutes.detail(errName)}>open its detail page</Link>.
              </p>
            )}
          </div>
        )}

        <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
          <button type="submit" className="btn btn-primary" disabled={busy}>
            {busy ? 'Provisioning…' : 'Create machine'}
          </button>
        </div>
      </form>
    </>
  );
}