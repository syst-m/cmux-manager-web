/**
 * Render test for `/machines/new` — the v2 3.1 wizard, M9's web half. The
 * load-bearing assertions:
 *
 *  - the form carries the fields v2 3.1 names — name, runtime (the cmux/orca
 *    template toggle), image, resources, storage size, owner, key — seeded from
 *    the signed-in user where the wire defaults them that way (namespace from
 *    the grant set, owner from the username);
 *  - the template toggle picks the body's `template`;
 *  - submit POSTs `/api/v1/sessions/{id}` with the four `MachineCreateRequest`
 *    fields the render needs — the name in the path — under an
 *    `Idempotency-Key`, and the confirmed replay rides the §1.7 pair if the
 *    answer comes back as the plan arm;
 *  - success lands on the machine's detail page;
 *  - the image field pre-fills the template's default — the pinned newest registry
 *    tag — and follows the runtime toggle while it still holds that default (F110);
 *  - the submit button holds its gate in flight — disabled and labelled
 *    `Provisioning…` while the POST is pending, and a click on it cannot fire a
 *    second submit (the in-flight half of G12).
 *
 * MachineDetail is mounted alongside so the success navigation is asserted as a
 * real route change, not a toast and a prayer.
 */

import { beforeEach, describe, expect, it } from 'vitest';
import { Route, Routes } from 'react-router-dom';
import { CreateMachine } from './CreateMachine';
import { MachineDetail } from './MachineDetail';
import { toastStore } from '../state/app';
import * as fx from '../test/fixtures';
import { click, mount, res, resetStores, setValue, submit, tableWith } from '../test/harness';

const NEW = 'cmux-new-1';

const page = (
  <Routes>
    <Route path="/machines/new" element={<CreateMachine />} />
    <Route path="/machines/:name" element={<MachineDetail />} />
  </Routes>
);

const fill = (container: HTMLElement, name: string): void => {
  setValue(container.querySelector('#machine-name') as HTMLInputElement, name);
};

beforeEach(() => {
  resetStores();
  sessionStorage.clear();
});

describe('CreateMachine', () => {
  it('renders the v2 3.1 fields, seeded from the signed-in user', async () => {
    const m = mount('/machines/new', page);
    await m.load();

    expect(m.container.querySelector('h1')?.textContent).toBe('New machine');
    // The seven fields v2 3.1 names, by the ids the page hangs its labels on.
    for (const id of ['#machine-name', '#machine-namespace', '#machine-image', '#machine-owner', '#machine-cpu', '#machine-memory', '#machine-storage', '#machine-key']) {
      expect(m.container.querySelector(id), id).toBeTruthy();
    }
    // The runtime toggle — cmux/orca is D8's template choice, not a radio pair.
    const seg = m.container.querySelector('[aria-label="Runtime"]') as HTMLElement;
    expect(seg.querySelectorAll('button')).toHaveLength(2);
    expect(seg.querySelectorAll('button')[0]?.textContent).toBe('cmux');
    expect(seg.querySelectorAll('button')[1]?.textContent).toBe('orca');

    // Seeded: the namespace from the grant set, the owner from the username.
    expect((m.container.querySelector('#machine-namespace') as HTMLInputElement).value).toBe(fx.user.namespaces![0]);
    expect((m.container.querySelector('#machine-owner') as HTMLInputElement).value).toBe(fx.user.username);
    // The template's committed values travel read-only.
    expect((m.container.querySelector('#machine-cpu') as HTMLInputElement).value).toBe('500m');
    expect((m.container.querySelector('#machine-memory') as HTMLInputElement).value).toBe('1Gi');
    expect((m.container.querySelector('#machine-storage') as HTMLInputElement).value).toBe('20Gi');
    expect((m.container.querySelector('#machine-key') as HTMLInputElement).value).toBe('cmux-ssh-key');
    expect((m.container.querySelector('#machine-cpu') as HTMLInputElement).readOnly).toBe(true);
  });

  it('the runtime toggle picks the template the body carries', async () => {
    const m = mount(
      '/machines/new',
      page,
      tableWith({ [`POST /api/v1/sessions/${NEW}`]: res(fx.sessionActionResult, { status: 201 }), [`GET /api/v1/sessions/${NEW}`]: res({ ...fx.sessionDetail, id: NEW }) }),
    );
    await m.load();
    fill(m.container, NEW);
    // The image field pre-fills the cmux default (F110), so the leg overwrites it
    // with a typed value first — a typed image is a choice the toggle must not move,
    // and the body then carries the template the toggle picked beside it.
    setValue(m.container.querySelector('#machine-image') as HTMLInputElement, 'ghcr.io/ade/cmux:v1.1.0');
    const orca = (m.container.querySelector('[aria-label="Runtime"]') as HTMLElement).querySelectorAll('button')[1] as HTMLButtonElement;
    expect(orca.getAttribute('aria-pressed')).toBe('false');
    click(orca);
    expect(orca.getAttribute('aria-pressed')).toBe('true');

    submit(m.container.querySelector('form') as HTMLFormElement);
    await m.load();
    const post = m.calls.find((c) => c.method === 'POST' && c.url.startsWith(`/api/v1/sessions/${NEW}`));
    expect(post).toBeTruthy();
    expect(JSON.parse(post!.body!)).toEqual({
      namespace: fx.user.namespaces![0],
      template: 'orca',
      image: 'ghcr.io/ade/cmux:v1.1.0',
      owner: fx.user.username,
    });
  });

  it('a nameless wizard says so instead of posting', async () => {
    const m = mount('/machines/new', page);
    await m.load();
    submit(m.container.querySelector('form') as HTMLFormElement);
    await m.load();
    expect(m.calls.filter((c) => c.method === 'POST')).toHaveLength(0);
    expect(m.container.querySelector('[role="alert"]')?.textContent).toContain('needs a name');
  });

  it('submit provisions the machine and lands on its detail page', async () => {
    const m = mount(
      '/machines/new',
      page,
      tableWith({ [`POST /api/v1/sessions/${NEW}`]: res(fx.sessionActionResult, { status: 201 }), [`GET /api/v1/sessions/${NEW}`]: res({ ...fx.sessionDetail, id: NEW }) }),
    );
    await m.load();
    fill(m.container, NEW);
    // The image field is NOT touched: it pre-filled the template's default (F110),
    // and the body carries that pre-filled value — what the user sees is what
    // provisions. The literal is spelled out here, not imported from the component:
    // the test pins the value, so a silent edit to DEFAULT_IMAGES fails this leg.
    submit(m.container.querySelector('form') as HTMLFormElement);
    await m.load();

    const post = m.calls.find((c) => c.method === 'POST' && c.url.startsWith(`/api/v1/sessions/${NEW}`));
    expect(post).toBeTruthy();
    expect(post!.url).toBe(`/api/v1/sessions/${NEW}`);
    expect(JSON.parse(post!.body!)).toEqual({
      namespace: fx.user.namespaces![0],
      template: 'cmux',
      image: '10.10.111.134:5000/ade-sandbox/cmux:v1.0.2',
      owner: fx.user.username,
    });
    // §1.7 — the write carries the operation's key.
    expect(post!.headers['idempotency-key']).toBeTruthy();
    expect(post!.headers['x-cmxweb']).toBe('1');

    // The success leg: the wizard is gone and the detail page owns the screen.
    expect(m.container.querySelector('form.wizard')).toBeNull();
    expect(m.container.querySelector('h1')?.textContent).toBe(NEW);
    // The toast rides the queue the App shell renders — assert the queue itself.
    expect(toastStore.get().at(-1)?.msg).toBe(`Provisioned ${NEW}`);
  });

  it('a name that is not a DNS label is caught before the round trip (F103)', async () => {
    const m = mount('/machines/new', page);
    await m.load();
    fill(m.container, 'Bad Name');
    submit(m.container.querySelector('form') as HTMLFormElement);
    await m.load();
    expect(m.calls.filter((c) => c.method === 'POST')).toHaveLength(0);
    const alert = m.container.querySelector('[role="alert"]');
    expect(alert?.textContent).toContain('not a DNS label');
    expect(alert?.textContent).toContain('validation_failed');
  });

  it('the reserved name `new` is caught before the round trip (F105)', async () => {
    const m = mount('/machines/new', page);
    await m.load();
    fill(m.container, 'new');
    submit(m.container.querySelector('form') as HTMLFormElement);
    await m.load();
    expect(m.calls.filter((c) => c.method === 'POST')).toHaveLength(0);
    expect(m.container.querySelector('[role="alert"]')?.textContent).toContain('reserved');
  });

  it('the image pre-fills the template default, follows the toggle while it holds it, and the hint says so (F110)', async () => {
    const m = mount(
      '/machines/new',
      page,
      tableWith({ [`POST /api/v1/sessions/${NEW}`]: res(fx.sessionActionResult, { status: 201 }), [`GET /api/v1/sessions/${NEW}`]: res({ ...fx.sessionDetail, id: NEW }) }),
    );
    await m.load();

    // The field arrives pre-filled with the cmux default — the pinned newest tag,
    // the same value the server would apply to a blank (internal/kube/machine.go).
    const imageField = m.container.querySelector('#machine-image') as HTMLInputElement;
    expect(imageField.value).toBe('10.10.111.134:5000/ade-sandbox/cmux:v1.0.2');
    // And the hint promises the default now — the sentence that used to say there
    // is nothing to fall back to is the sentence this test replaces.
    const hint = m.container.querySelector('#machine-image')?.parentElement?.querySelector('.hint');
    expect(hint?.textContent).toContain("the template's default");

    // The toggle moves the pre-filled default to the new runtime's default — the
    // field still holds the cmux default, so it means "I want the default", and the
    // default of orca is what the user gets.
    const buttons = (m.container.querySelector('[aria-label="Runtime"]') as HTMLElement).querySelectorAll('button');
    click(buttons[1] as HTMLButtonElement);
    await m.load();
    expect(imageField.value).toBe('10.10.111.134:5000/ade-sandbox/orca:v1.0.0');

    // A typed value is a choice: the toggle must not move it back or overwrite it.
    setValue(imageField, 'ghcr.io/ade/cmux:v1.1.0');
    click(buttons[0] as HTMLButtonElement);
    await m.load();
    expect(imageField.value).toBe('ghcr.io/ade/cmux:v1.1.0');

    // A deliberate clear travels as a blank and the server takes the template's
    // default — the field is not re-validated client-side any more, because the
    // blank now means something. The body carries it; provision_test.go pins the
    // 201 and the defaulted After["image"] behind it.
    setValue(imageField, '');
    fill(m.container, NEW);
    submit(m.container.querySelector('form') as HTMLFormElement);
    await m.load();
    const post = m.calls.find((c) => c.method === 'POST' && c.url.startsWith(`/api/v1/sessions/${NEW}`));
    expect(post).toBeTruthy();
    expect(JSON.parse(post!.body!)).toEqual({
      namespace: fx.user.namespaces![0],
      template: 'cmux',
      image: '',
      owner: fx.user.username,
    });
    expect(m.container.querySelector('[role="alert"]')).toBeNull();
  });

  it('a 403 reads as the server sentence beside its code, not a bare word (F103)', async () => {
    const m = mount(
      '/machines/new',
      page,
      tableWith({
        [`POST /api/v1/sessions/${NEW}`]: res(
          { error: { code: 'forbidden', message: 'namespace "someone-else" is outside the caller’s grant set', requestId: 'r8' } },
          { status: 403 },
        ),
      }),
    );
    await m.load();
    fill(m.container, NEW);
    setValue(m.container.querySelector('#machine-namespace') as HTMLInputElement, 'someone-else');
    setValue(m.container.querySelector('#machine-image') as HTMLInputElement, 'ghcr.io/ade/cmux:v1.1.0');
    submit(m.container.querySelector('form') as HTMLFormElement);
    await m.load();
    const alert = m.container.querySelector('[role="alert"]');
    expect(alert?.textContent).toContain('outside the caller’s grant set');
    expect(alert?.textContent).toContain('forbidden');
    // The pre-F103 render was literally the word "forbidden" and nothing else.
    expect(m.container.querySelector('form.wizard')).toBeTruthy();
  });

  it('a 409 links the machine that already exists (F103)', async () => {
    const m = mount(
      '/machines/new',
      page,
      tableWith({
        [`POST /api/v1/sessions/${NEW}`]: res(
          { error: { code: 'conflict', message: `a session named "${NEW}" already exists in cmux-u-sam`, requestId: 'r7' } },
          { status: 409 },
        ),
      }),
    );
    await m.load();
    fill(m.container, NEW);
    setValue(m.container.querySelector('#machine-image') as HTMLInputElement, 'ghcr.io/ade/cmux:v1.1.0');
    submit(m.container.querySelector('form') as HTMLFormElement);
    await m.load();
    const alert = m.container.querySelector('[role="alert"]');
    expect(alert?.textContent).toContain('already exists');
    expect(alert?.textContent).toContain('conflict');
    // The link rides beside the panel, inside the error block — the machine
    // that exists, one click away.
    const link = m.container.querySelector('.error-panel + p a[href]') as HTMLAnchorElement;
    expect(link?.getAttribute('href')).toBe(`/machines/${NEW}`);
    expect(link?.textContent).toContain('detail');
  });

  // G12's in-flight half: every other leg of this file lets the harness answer
  // the create synchronously, so `busy` is only ever seen in its cleared form
  // (the rejected-create test below). This one holds the POST's answer on a
  // gate and grades the button while it waits — the state no other layer could
  // reach: a journey's fixture answers the create before the browser can paint.
  it('the submit button holds its gate in flight while the create is pending', async () => {
    const m = mount(
      '/machines/new',
      page,
      tableWith({
        [`POST /api/v1/sessions/${NEW}`]: res(fx.sessionActionResult, { status: 201 }),
        [`GET /api/v1/sessions/${NEW}`]: res({ ...fx.sessionDetail, id: NEW }),
      }),
    );
    await m.load();
    fill(m.container, NEW);
    setValue(m.container.querySelector('#machine-image') as HTMLInputElement, 'ghcr.io/ade/cmux:v1.1.0');

    // Wrap the harness stub so the POST is recorded as usual but its answer is
    // held until this test releases it — a slow provisioning API.
    const harness = globalThis.fetch;
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    globalThis.fetch = async (input, init) => {
      const answer = await harness(input, init);
      if ((init?.method ?? 'GET') === 'POST') await gate;
      return answer;
    };

    try {
      submit(m.container.querySelector('form') as HTMLFormElement);
      await m.load();

      const btn = m.container.querySelector('button[type="submit"]') as HTMLButtonElement;
      // The disabled gate, held for the whole POST — the button the form
      // submits through is not clickable while the write is in flight.
      expect(btn.disabled, 'the submit gate holds while the POST is pending').toBe(true);

      // The in-flight label the component actually renders — not "Submit…",
      // not "Loading…": `Provisioning…`, the word the product says out loud.
      expect(btn.textContent).toBe('Provisioning…');


      // A second submit cannot fire while the first is pending. The disabled
      // button is the gate — it is the form's default button, so a browser
      // drops both paths to a second submit (a click, and Enter's implicit
      // submission, which skips a disabled default button) — so the user's
      // attempt lands on a dead button and the ledger stays at one POST.
      click(btn);
      expect(
        m.calls.filter((c) => c.method === 'POST' && c.url.startsWith(`/api/v1/sessions/${NEW}`)),
        'the held submit is not double-fired',
      ).toHaveLength(1);
    } finally {
      globalThis.fetch = harness;
      release();
    }

    // In flight is a state, not a deadlock: once the answer lands, the flow
    // finishes the way the success leg above grades it.
    await m.load();
    await m.load();
    expect(m.container.querySelector('form.wizard')).toBeNull();
  });

  it('a rejected create surfaces the server\'s error, not a blank screen', async () => {
    const m = mount(
      '/machines/new',
      page,
      tableWith({
        [`POST /api/v1/sessions/${NEW}`]: res(
          { error: { code: 'validation_failed', message: 'the session name must be a DNS label', requestId: 'r9' } },
          { status: 422 },
        ),
      }),
    );
    await m.load();
    fill(m.container, NEW);
    submit(m.container.querySelector('form') as HTMLFormElement);
    await m.load();
    expect(m.container.querySelector('[role="alert"]')?.textContent).toContain('validation_failed');
    // The form is still the form — the user can fix the name and retry.
    expect(m.container.querySelector('form.wizard')).toBeTruthy();
    expect((m.container.querySelector('button[type="submit"]') as HTMLButtonElement).hasAttribute('disabled')).toBe(false);
  });
});

