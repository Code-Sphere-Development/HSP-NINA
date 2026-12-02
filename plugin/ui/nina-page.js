// @ts-nocheck -- plain browser JS served as-is by the core
// nina-page: the places this system gets NINA warnings for (list, remove) and,
// inside the "Gerät hinzufügen" dialog, the search that adds one
// (nina-add-page). The plugin (actions.go, regions.go) stays authoritative.
// Everything goes through window.smarthome (pluginAction, t); no fetch of /api
// except the translation fallback, no form element.
// DOM is built with createElement/textContent only.
const PLUGIN_ID = 'nina';
const REFRESH_MS = 10000;
const SEARCH_DELAY_MS = 250;

// --- texts ---------------------------------------------------------------------
// Pages of market plugins run in a sandboxed iframe (opaque origin: no /api
// access of their own, no form submit). The core answers window.smarthome.t(key)
// with the plugin's own translations there, so t() comes first; the fetch of the
// config schema is only a fallback outside the sandbox.

let texts = {};

const coreT = (key) => {
  const t = window.smarthome && window.smarthome.t;
  if (typeof t !== 'function') return undefined;
  try {
    const msg = t(key);
    return typeof msg === 'string' && msg !== '' && msg !== key ? msg : undefined;
  } catch {
    return undefined;
  }
};

async function loadTexts() {
  if (coreT('nina.ui.title') !== undefined) return; // t() knows the plugin's texts
  try {
    const res = await fetch(`/api/v1/admin/plugins/${PLUGIN_ID}/config-schema`, { credentials: 'same-origin' });
    if (!res.ok) return;
    const tr = (await res.json()).translations || {};
    const lang = (document.documentElement.lang || 'de').slice(0, 2);
    texts = { ...(tr.de || {}), ...(tr[lang] || {}) };
  } catch {
    texts = {};
  }
}

/** The text of a key (t() first, then the fallback texts, then the key). */
function text(key) {
  return coreT(key) ?? texts[key] ?? key;
}

function tr(key, params) {
  let msg = text(key);
  if (params) msg = msg.replace(/\{(\w+)\}/g, (whole, name) => (name in params ? String(params[name]) : whole));
  return msg;
}

const call = (action, payload) => window.smarthome.pluginAction(PLUGIN_ID, action, payload || {});

/** The plugin's own error code ("plugin_duplicate" -> "duplicate"). */
function errorCode(e) {
  const code = e && e.code ? String(e.code) : '';
  return code.startsWith('plugin_') ? code.slice('plugin_'.length) : code;
}

function errorText(e) {
  const code = errorCode(e);
  if (code && text(`nina.err.${code}`) !== `nina.err.${code}`) return text(`nina.err.${code}`);
  return e && e.message ? e.message : String(e);
}

// --- DOM -----------------------------------------------------------------------

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  Object.assign(node, props);
  node.append(...children);
  return node;
}

function button(label, onClick, className = '') {
  const b = el('button', { type: 'button', textContent: label, className });
  b.addEventListener('click', onClick);
  return b;
}

const style = `
  :host { display: block; padding: 1rem; font-family: inherit; }
  .meta { color: var(--color-text-muted, #888); font-size: .85rem; }
  .error { color: var(--color-problem, #c00); }
  .ok { color: var(--color-accent, #080); }
  .table-wrap { overflow-x: auto; }
  table { border-collapse: collapse; width: 100%; }
  th, td { text-align: left; padding: .35rem .6rem; border-bottom: 1px solid var(--color-border, #8883); white-space: nowrap; }
  td.actions { display: flex; gap: .5rem; align-items: center; }
  label.field { display: grid; gap: .35rem; margin-block: .6rem; max-width: 28rem; }
  ul.results { list-style: none; margin: .5rem 0 0; padding: 0; display: grid; gap: .25rem; max-width: 36rem; }
  ul.results li { display: flex; gap: .75rem; align-items: center; justify-content: space-between; padding: .4rem .6rem;
    border: 1px solid var(--color-border, #8883); border-radius: var(--radius-m, .625rem); }
  .grow { display: grid; min-width: 0; }
  input {
    font: inherit; padding: var(--space-2, .5rem) var(--space-3, .75rem); min-height: var(--control-height, 2.5rem); box-sizing: border-box;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit); max-width: 100%;
  }
  input:focus-visible { outline: 2px solid var(--color-accent, #0c625c); outline-offset: 1px; }
  button {
    font: inherit; font-weight: 600; cursor: pointer; padding: var(--space-1, .25rem) var(--space-3, .75rem); min-height: 2rem;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit);
  }
  button:focus-visible { outline: 2px solid var(--color-accent, #0c625c); outline-offset: 2px; }
  button:disabled { opacity: .55; cursor: default; }
  button.primary, button.danger { border-color: transparent; }
  button.primary { background: var(--color-accent, #0c625c); color: var(--color-accent-text, #fff); }
  button.danger { background: var(--color-problem, #c0392b); color: #fff; }
`;

/** Places sorted by name (case-insensitive, natural numbers), then key. */
export function sortedByName(list) {
  const collator = new Intl.Collator('de', { sensitivity: 'base', numeric: true });
  return [...list].sort((a, b) => collator.compare(a.name, b.name) || (a.ars < b.ars ? -1 : a.ars > b.ars ? 1 : 0));
}

function messageNodes(message) {
  if (!message) return [];
  return [el('p', { className: message.kind, role: message.kind === 'error' ? 'alert' : 'status', textContent: message.text })];
}

class NinaPage extends HTMLElement {
  data = null; // {regions}
  message = null; // {kind: 'error' | 'ok', text}
  confirmARS = null; // key waiting for the removal confirmation

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    await this.refresh();
    this.timer = setInterval(() => this.refresh(true), REFRESH_MS);
  }

  disconnectedCallback() {
    clearInterval(this.timer);
  }

  async refresh(quiet = false) {
    try {
      this.data = await call('list');
      if (!quiet) this.message = this.message && this.message.kind === 'ok' ? this.message : null;
    } catch (e) {
      if (!quiet) this.message = { kind: 'error', text: `${tr('nina.ui.error')}: ${errorText(e)}` };
    }
    this.render();
  }

  render() {
    const parts = [el('style', { textContent: style }), ...messageNodes(this.message)];
    if (this.data) parts.push(this.table(sortedByName(this.data.regions)));
    parts.push(el('p', {}, button(tr('nina.ui.refresh'), () => this.refresh())));
    this.shadowRoot.replaceChildren(...parts);
  }

  table(list) {
    if (list.length === 0) return el('p', { className: 'meta', textContent: tr('nina.ui.empty') });
    const th = (k) => el('th', { textContent: tr(k) });
    const rows = list.map((r) =>
      el('tr', {}, el('td', { textContent: r.name }), el('td', { textContent: r.state }), el('td', { textContent: r.ars }),
        el('td', { textContent: tr(`nina.ui.source.${r.source}`) }),
        el('td', { textContent: r.polled ? String(r.active) : tr('nina.ui.not_polled') }),
        el('td', { className: 'actions' }, ...this.actionsOf(r)))
    );
    return el('div', { className: 'table-wrap' }, el('table', {},
      el('thead', {}, el('tr', {}, th('nina.ui.col.name'), th('nina.ui.col.state'), th('nina.ui.col.ars'),
        th('nina.ui.col.source'), th('nina.ui.col.active'), el('th'))),
      el('tbody', {}, ...rows)));
  }

  actionsOf(r) {
    if (r.source === 'config') return [el('span', { className: 'meta', textContent: tr('nina.ui.in_config') })];
    if (this.confirmARS === r.ars) {
      return [el('span', { textContent: tr('nina.ui.remove_confirm', { name: r.name }) }),
        button(tr('nina.ui.remove_yes'), () => this.remove(r), 'danger'),
        button(tr('nina.ui.remove_no'), () => { this.confirmARS = null; this.render(); })];
    }
    return [button(tr('nina.ui.remove'), () => { this.confirmARS = r.ars; this.render(); })];
  }

  async remove(r) {
    this.confirmARS = null;
    this.message = null;
    try {
      await call('remove', { ars: r.ars });
      this.message = { kind: 'ok', text: tr('nina.ui.removed', { name: r.name }) };
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
    }
    await this.refresh(true);
  }
}

if (!customElements.get('nina-page')) customElements.define('nina-page', NinaPage);

/** The search inside the "Gerät hinzufügen" dialog. */
class NinaAddPage extends HTMLElement {
  query = '';
  results = null; // null: nothing searched yet
  message = null;
  busy = null; // key being added
  seq = 0; // answers to older searches are dropped

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    this.render();
    const input = this.shadowRoot.querySelector('input');
    if (input) input.focus();
  }

  disconnectedCallback() {
    clearTimeout(this.timer);
  }

  onInput(value) {
    this.query = value;
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.search(), SEARCH_DELAY_MS);
  }

  async search() {
    const q = this.query.trim();
    const mine = ++this.seq;
    if ([...q].length < 2) {
      this.results = null;
      this.renderResults();
      return;
    }
    try {
      const res = await call('search', { q });
      if (mine !== this.seq) return;
      this.results = res.results;
    } catch (e) {
      if (mine !== this.seq) return;
      this.results = null;
      this.message = { kind: 'error', text: errorText(e) };
      this.render();
      return;
    }
    this.renderResults();
  }

  render() {
    const input = el('input', { type: 'search', value: this.query, autocomplete: 'off', spellcheck: false, maxLength: 100,
      id: 'q', placeholder: 'Rösrath, Köln, Landkreis Rosenheim …' });
    input.addEventListener('input', () => this.onInput(input.value));
    // No form element: a sandboxed page cannot submit one. Enter searches at once.
    input.addEventListener('keydown', (ev) => {
      if (ev.key !== 'Enter') return;
      ev.preventDefault();
      clearTimeout(this.timer);
      this.query = input.value;
      this.search();
    });
    const field = el('label', { className: 'field', htmlFor: 'q' }, el('span', { className: 'meta', textContent: tr('nina.add.search') }), input);
    this.listBox = el('div', {});
    this.shadowRoot.replaceChildren(el('style', { textContent: style }), ...messageNodes(this.message), field,
      el('p', { className: 'meta', textContent: tr('nina.add.hint') }), this.listBox);
    this.renderResults();
  }

  renderResults() {
    if (!this.listBox) return;
    if (this.results === null) {
      this.listBox.replaceChildren();
      return;
    }
    if (this.results.length === 0) {
      this.listBox.replaceChildren(el('p', { className: 'meta', textContent: tr('nina.add.none') }));
      return;
    }
    const items = this.results.map((r) => {
      const detail = [r.state, r.via ? tr('nina.add.via', { via: r.via }) : ''].filter(Boolean).join(' · ');
      const action = r.added
        ? el('span', { className: 'meta', textContent: tr('nina.add.already') })
        : button(tr('nina.add.submit'), () => this.add(r), 'primary');
      if (!r.added && this.busy === r.ars) action.disabled = true;
      return el('li', {}, el('span', { className: 'grow' }, el('strong', { textContent: r.name }),
        el('span', { className: 'meta', textContent: detail })), action);
    });
    this.listBox.replaceChildren(el('ul', { className: 'results' }, ...items));
  }

  async add(r) {
    this.busy = r.ars;
    this.renderResults();
    try {
      const added = await call('add', { ars: r.ars });
      r.added = true;
      this.message = { kind: 'ok', text: tr('nina.add.success', { name: added.name }) };
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
      if (errorCode(e) === 'duplicate') r.added = true;
    }
    this.busy = null;
    const keep = this.results;
    this.render(); // the message sits above the field
    this.results = keep;
    this.renderResults();
    const input = this.shadowRoot.querySelector('input');
    if (input) input.focus();
  }
}

if (!customElements.get('nina-add-page')) customElements.define('nina-add-page', NinaAddPage);
