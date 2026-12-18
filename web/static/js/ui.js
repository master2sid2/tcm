// Shared UI components and hooks.
import { html, useState, useEffect, useRef, useCallback } from '/vendor/preact-htm.js';
import { t, tOr } from '/js/i18n.js';

// ---------- icons (24px stroke icons) ----------
const ICONS = {
  gauge: '<path d="m12 14 4-4"/><path d="M3.34 19a10 10 0 1 1 17.32 0"/>',
  server: '<rect x="2" y="2" width="20" height="8" rx="2"/><rect x="2" y="14" width="20" height="8" rx="2"/><path d="M6 6h.01M6 18h.01"/>',
  route: '<circle cx="6" cy="19" r="3"/><path d="M9 19h8.5a3.5 3.5 0 0 0 0-7h-11a3.5 3.5 0 0 1 0-7H15"/><circle cx="18" cy="5" r="3"/>',
  layers: '<path d="m12 2 10 5-10 5L2 7z"/><path d="m2 17 10 5 10-5"/><path d="m2 12 10 5 10-5"/>',
  shield: '<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/>',
  sliders: '<path d="M4 21v-7M4 10V3M12 21v-9M12 8V3M20 21v-5M20 12V3M1 14h6M9 8h6M17 16h6"/>',
  users: '<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75"/>',
  code: '<polyline points="16 18 22 12 16 6"/><polyline points="8 6 2 12 8 18"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  refresh: '<path d="M21 12a9 9 0 1 1-3-6.7L21 8"/><path d="M21 3v5h-5"/>',
  trash: '<path d="M3 6h18M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/>',
  edit: '<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/>',
  lock: '<rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
  unlock: '<rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 9.9-1"/>',
  arrow: '<path d="M5 12h14"/><path d="m12 5 7 7-7 7"/>',
  check: '<polyline points="20 6 9 17 4 12"/>',
  x: '<path d="M18 6 6 18M6 6l12 12"/>',
  alert: '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z"/><path d="M12 9v4M12 17h.01"/>',
  info: '<circle cx="12" cy="12" r="10"/><path d="M12 16v-4M12 8h.01"/>',
  search: '<circle cx="11" cy="11" r="8"/><path d="m21 21-4.35-4.35"/>',
  copy: '<rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>',
  download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><path d="M12 15V3"/>',
  logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><polyline points="16 17 21 12 16 7"/><path d="M21 12H9"/>',
  moon: '<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"/>',
  eye: '<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/>',
  eyeOff: '<path d="M9.9 4.24A9.1 9.1 0 0 1 12 4c6.5 0 10 8 10 8a17.6 17.6 0 0 1-2.16 3.19M6.6 6.6A17.3 17.3 0 0 0 2 12s3.5 7 10 7a9.7 9.7 0 0 0 5.4-1.6"/><path d="M14.12 14.12A3 3 0 1 1 9.88 9.88"/><path d="m2 2 20 20"/>',
  key: '<circle cx="7.5" cy="15.5" r="5.5"/><path d="m21 2-9.6 9.6M15.5 7.5l3 3L22 7l-3-3"/>',
  user: '<circle cx="12" cy="8" r="4"/><path d="M4 21v-1a6 6 0 0 1 6-6h4a6 6 0 0 1 6 6v1"/>',
  globe: '<circle cx="12" cy="12" r="10"/><path d="M2 12h20M12 2a15 15 0 0 1 0 20 15 15 0 0 1 0-20"/>',
  zap: '<path d="M13 2 3 14h9l-1 8 10-12h-9l1-8z"/>',
  loader: '<path d="M21 12a9 9 0 1 1-6.22-8.56"/>',
  power: '<path d="M12 2v10"/><path d="M18.4 6.6a9 9 0 1 1-12.77.04"/>',
  redirect: '<path d="M4 12h12"/><path d="m12 6 6 6-6 6"/><path d="M20 4v16"/>',
  external: '<path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>',
  chevL: '<path d="m15 18-6-6 6-6"/>',
  chevR: '<path d="m9 18 6-6-6-6"/>',
  plug: '<path d="M12 22v-5M9 8V2M15 8V2M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z"/>',
};

export function Icon({ name, class: cls }) {
  return html`<svg class=${cls} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75"
    stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" dangerouslySetInnerHTML=${{ __html: ICONS[name] || '' }}></svg>`;
}

export function BrandMark() {
  return html`<svg class="brand-mark" viewBox="0 0 32 32" fill="none" aria-hidden="true">
    <rect x="1.5" y="1.5" width="29" height="29" rx="6" stroke="var(--signal)" stroke-width="1.5"/>
    <circle cx="9" cy="16" r="3" fill="var(--signal)"/>
    <path d="M12 16h3c3 0 3-7 6-7h1M12 16h10M12 16h3c3 0 3 7 6 7h1" stroke="var(--flow)" stroke-width="1.5" stroke-linecap="round"/>
    <circle cx="23.5" cy="9" r="1.8" fill="var(--text)"/><circle cx="23.5" cy="16" r="1.8" fill="var(--text)"/><circle cx="23.5" cy="23" r="1.8" fill="var(--text)"/>
  </svg>`;
}

// ---------- basic controls ----------
export function Button({ kind = '', size = '', icon, loading, children, class: cls = '', ...props }) {
  const classes = ['btn', kind, size, !children ? 'icon' : '', cls].filter(Boolean).join(' ');
  return html`<button type="button" class=${classes} disabled=${loading || props.disabled} ...${props}>
    ${loading ? html`<${Icon} name="loader" class="spin" />` : icon ? html`<${Icon} name=${icon} />` : null}
    ${children}
  </button>`;
}

export function Field({ label, help, error, children, class: cls = '' }) {
  return html`<div class=${'field ' + cls}>
    ${label ? html`<label>${label}</label>` : null}
    ${children}
    ${error ? html`<div class="err">${error}</div>` : help ? html`<div class="help">${help}</div>` : null}
  </div>`;
}

// PasswordInput is a password field that warns when Caps Lock is on or a non-Latin keyboard layout
// is active (the key typed differs from the Latin letter of the physical key), and can reveal the value.
export function PasswordInput({ value, onInput, class: cls = '', reveal = true, ...rest }) {
  const [caps, setCaps] = useState(false);
  const [layout, setLayout] = useState(false);
  const [shown, setShown] = useState(false);
  const check = (e) => {
    if (e.getModifierState) setCaps(e.getModifierState('CapsLock'));
    // e.code names the physical key (KeyA..KeyZ); e.key is what the layout produces.
    if (e.type === 'keydown' && /^Key[A-Z]$/.test(e.code || '') && e.key?.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
      setLayout(!/^[a-z]$/i.test(e.key));
    }
  };
  const clear = () => {
    setCaps(false);
    setLayout(false);
  };
  const warn = [caps && t('auth.capsLock'), layout && t('auth.layout')].filter(Boolean);
  return html`<div class="pw">
    <div class="pw-box">
      <input ...${rest} class=${'input ' + cls} type=${shown ? 'text' : 'password'} value=${value} onInput=${onInput}
        onKeyDown=${check} onKeyUp=${check} onMouseDown=${check} onBlur=${clear} spellcheck=${false} autocapitalize="off" />
      ${reveal &&
      html`<button type="button" class="pw-eye" onClick=${() => setShown(!shown)} aria-pressed=${shown}
        aria-label=${shown ? t('auth.hidePassword') : t('auth.showPassword')} title=${shown ? t('auth.hidePassword') : t('auth.showPassword')}>
        <${Icon} name=${shown ? 'eyeOff' : 'eye'} />
      </button>`}
    </div>
    <div class="pw-warn" role="status" aria-live="polite">${warn.map((w) => html`<span><${Icon} name="alert" />${w}</span>`)}</div>
  </div>`;
}

export function Switch({ checked, onChange, label, hint, disabled }) {
  return html`<label class="switch">
    <input type="checkbox" checked=${!!checked} disabled=${disabled} onChange=${(e) => onChange?.(e.currentTarget.checked)} />
    <span class="track"></span>
    ${label ? html`<span class="text">${label}${hint ? html`<small>${hint}</small>` : null}</span>` : null}
  </label>`;
}

/** Segmented control. options: [{value, label}] */
export function Seg({ value, options, onChange, disabled }) {
  return html`<div class="seg" role="radiogroup">
    ${options.map(
      (o) => html`<button type="button" role="radio" aria-checked=${value === o.value} class=${value === o.value ? 'on' : ''}
        disabled=${disabled} onClick=${() => onChange(o.value)}>${o.label}</button>`,
    )}
  </div>`;
}

/** Tag input for string lists. Enter/comma adds; Backspace on empty removes the last tag. */
export function Tags({ value = [], onChange, placeholder, suggestions = [], disabled }) {
  const [text, setText] = useState('');
  const add = (v) => {
    const s = v.trim();
    if (s && !value.includes(s)) onChange([...value, s]);
    setText('');
  };
  const onKey = (e) => {
    if (e.key === 'Enter' || e.key === ',') {
      e.preventDefault();
      add(text);
    } else if (e.key === 'Backspace' && !text && value.length) {
      onChange(value.slice(0, -1));
    }
  };
  const rest = suggestions.filter((s) => !value.includes(s));
  return html`<div class="stack" style="gap:6px">
    <div class="tags">
      ${value.map(
        (v) => html`<span class="tag">${v}${!disabled && html`<button type="button" aria-label=${t('common.remove')}
          onClick=${() => onChange(value.filter((x) => x !== v))}>×</button>`}</span>`,
      )}
      ${!disabled &&
      html`<input value=${text} placeholder=${value.length ? '' : placeholder} onInput=${(e) => setText(e.currentTarget.value)}
        onKeyDown=${onKey} onBlur=${() => text && add(text)} />`}
    </div>
    ${!disabled && rest.length > 0 && html`<div class="suggest">${rest.map((s) => html`<button type="button" onClick=${() => add(s)}>+ ${s}</button>`)}</div>`}
  </div>`;
}

export function Badge({ kind = '', icon, children, title }) {
  return html`<span class=${'badge ' + kind} title=${title}>${icon ? html`<${Icon} name=${icon} />` : null}${children}</span>`;
}

export function Empty({ icon = 'layers', title, text, children }) {
  return html`<div class="empty"><${Icon} name=${icon} /><h3>${title}</h3>${text ? html`<p class="muted" style="margin:0;max-width:52ch">${text}</p>` : null}${children}</div>`;
}

export function Callout({ kind = 'info', title, children }) {
  const icon = kind === 'warn' || kind === 'bad' ? 'alert' : kind === 'ok' ? 'check' : 'info';
  return html`<div class=${'callout ' + kind}><${Icon} name=${icon} /><div>${title ? html`<p class="title">${title}</p>` : null}${children}</div></div>`;
}

export function Panel({ title, actions, children, class: cls = '', bodyClass = 'panel-body' }) {
  return html`<section class=${'panel ' + cls}>
    ${title || actions ? html`<div class="panel-head"><h3>${title}</h3><div class="spacer"></div>${actions}</div>` : null}
    <div class=${bodyClass}>${children}</div>
  </section>`;
}

// ---------- overlays ----------
// Stack of open overlays: Escape closes only the topmost one.
const overlayStack = [];

function useEscape(onClose) {
  const ref = useRef(onClose);
  ref.current = onClose;
  useEffect(() => {
    const entry = () => ref.current?.();
    overlayStack.push(entry);
    const h = (e) => {
      if (e.key === 'Escape' && overlayStack[overlayStack.length - 1] === entry) entry();
    };
    window.addEventListener('keydown', h);
    return () => {
      window.removeEventListener('keydown', h);
      overlayStack.splice(overlayStack.indexOf(entry), 1);
    };
  }, []);
}

export function Modal({ title, onClose, children, footer, size = '' }) {
  useEscape(onClose);
  return html`<div class="overlay" onClick=${onClose}></div>
    <div class=${'modal ' + size} role="dialog" aria-modal="true" aria-label=${title}>
      <div class="modal-head"><h2>${title}</h2><${Button} kind="ghost" class="x" icon="x" aria-label=${t('common.close')} onClick=${onClose} /></div>
      <div class="modal-body">${children}</div>
      ${footer ? html`<div class="modal-foot">${footer}</div>` : null}
    </div>`;
}

export function Drawer({ title, subtitle, onClose, children, footer }) {
  useEscape(onClose);
  return html`<div class="overlay" onClick=${onClose}></div>
    <aside class="drawer" role="dialog" aria-modal="true" aria-label=${title}>
      <div class="drawer-head">
        <div style="min-width:0"><h2 style="word-break:break-all">${title}</h2>${subtitle ? html`<div class="faint mono">${subtitle}</div>` : null}</div>
        <${Button} kind="ghost" class="x" icon="x" aria-label=${t('common.close')} onClick=${onClose} />
      </div>
      <div class="drawer-body">${children}</div>
      ${footer ? html`<div class="drawer-foot">${footer}</div>` : null}
    </aside>`;
}

// ---------- toasts & confirm (tiny global stores) ----------
let toastSubs = [];
let toastSeq = 0;
export function toast(message, kind = 'ok') {
  const item = { id: ++toastSeq, message, kind };
  toastSubs.forEach((fn) => fn((list) => [...list, item]));
  setTimeout(() => toastSubs.forEach((fn) => fn((list) => list.filter((x) => x.id !== item.id))), 4200);
}

export function Toasts() {
  const [list, setList] = useState([]);
  useEffect(() => {
    toastSubs.push(setList);
    return () => (toastSubs = toastSubs.filter((f) => f !== setList));
  }, []);
  return html`<div class="toasts" role="status" aria-live="polite">${list.map((x) => html`<div key=${x.id} class=${'toast ' + x.kind}>${x.message}</div>`)}</div>`;
}

let confirmSub = null;
/** Opens a confirmation dialog; resolves to true when confirmed. */
export function confirmDialog(message, { title, danger = true, okLabel } = {}) {
  return new Promise((resolve) => confirmSub?.({ message, title, danger, okLabel, resolve }));
}

export function ConfirmHost() {
  const [req, setReq] = useState(null);
  useEffect(() => {
    confirmSub = setReq;
    return () => (confirmSub = null);
  }, []);
  if (!req) return null;
  const done = (v) => {
    req.resolve(v);
    setReq(null);
  };
  return html`<${Modal} size="sm" title=${req.title || t('common.confirm')} onClose=${() => done(false)}
    footer=${html`<${Button} onClick=${() => done(false)}>${t('common.cancel')}<//>
      <${Button} kind=${req.danger ? 'danger' : 'primary'} onClick=${() => done(true)}>${req.okLabel || t('common.confirm')}<//>`}>
    <p style="margin:0">${req.message}</p>
  <//>`;
}

// ---------- code block with light highlighting ----------
function escapeHtml(s) {
  return s.replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);
}

function highlight(text, lang) {
  const esc = escapeHtml(text);
  if (lang === 'json') {
    return esc
      .replace(/(&quot;(?:[^&]|&(?!quot;))*?&quot;)(\s*:)/g, '<span class="k">$1</span>$2')
      .replace(/(:\s*)(&quot;(?:[^&]|&(?!quot;))*?&quot;)/g, '$1<span class="s">$2</span>')
      .replace(/\b(true|false|null|-?\d+(?:\.\d+)?)\b/g, '<span class="n">$1</span>');
  }
  if (lang === 'yaml') {
    return esc
      .split('\n')
      .map((l) => /^\s*#/.test(l) ? `<span class="c">${l}</span>` : l.replace(/^(\s*-?\s*)([\w.\-@/]+)(:)/, '$1<span class="k">$2</span>$3').replace(/(:\s+)(true|false|null|\d+)$/, '$1<span class="n">$2</span>'))
      .join('\n');
  }
  return esc;
}

export async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const ta = document.createElement('textarea');
    ta.value = text;
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    ta.remove();
  }
  toast(t('common.copied'));
}

export function CodeBlock({ text, lang = '', maxHeight }) {
  return html`<div class="code-wrap">
    <pre class="code" style=${maxHeight ? { maxHeight } : null} dangerouslySetInnerHTML=${{ __html: highlight(text || '', lang) }}></pre>
    <${Button} size="sm" class="copy" icon="copy" onClick=${() => copyText(text)}>${t('common.copy')}<//>
  </div>`;
}

// ---------- hooks & helpers ----------
/** Loads data with fn; reload() refetches. Optional interval (ms) for polling. */
export function useAsync(fn, deps = [], interval = 0) {
  const [state, setState] = useState({ data: null, error: null, loading: true });
  const fnRef = useRef(fn);
  fnRef.current = fn;
  const reload = useCallback(async (silent = false) => {
    if (!silent) setState((s) => ({ ...s, loading: true }));
    try {
      const data = await fnRef.current();
      setState({ data, error: null, loading: false });
    } catch (error) {
      setState((s) => ({ ...s, error, loading: false }));
    }
  }, []);
  useEffect(() => {
    reload();
    if (!interval) return;
    const id = setInterval(() => document.visibilityState === 'visible' && reload(true), interval);
    return () => clearInterval(id);
  }, deps);
  return { ...state, reload };
}

/** Human readable text for an API error, translated by its code when possible. */
export function errorText(err) {
  if (!err) return '';
  return tOr('errors.' + err.code, err.message, err.details);
}

/** Translates validation details into per-field messages. */
export function fieldErrors(err) {
  if (!err || err.code !== 'validation') return {};
  return err.details || {};
}

export function Loading() {
  return html`<div class="stack" style="padding:18px"><div class="skeleton" style="width:40%"></div><div class="skeleton" style="width:75%"></div><div class="skeleton" style="width:60%"></div></div>`;
}

export function ErrorBox({ error, onRetry }) {
  return html`<${Callout} kind="bad" title=${t('common.loadFailed')}>
    <p>${errorText(error)}</p>
    ${onRetry ? html`<div style="margin-top:8px"><${Button} size="sm" icon="refresh" onClick=${() => onRetry()}>${t('common.retry')}<//></div>` : null}
  <//>`;
}

/** Formats seconds as a compact interval: 45s, 5m, 1h 30m. */
export function fmtInterval(sec) {
  if (!sec) return '—';
  if (sec < 60 || sec % 60) return sec + 's';
  const m = sec / 60;
  if (m < 60) return m + 'm';
  return Math.floor(m / 60) + 'h' + (m % 60 ? ' ' + (m % 60) + 'm' : '');
}

export function initials(name = '') {
  return name.slice(0, 2).toUpperCase();
}

// ---------- pagination ----------
const PAGE_SIZES = [10, 25, 50, 100];

/** Page state for a list: page size is remembered in localStorage under key (10-100, default 50). */
export function usePager(key, total, resetDeps = []) {
  const read = () => {
    const n = Number(localStorage.getItem(key));
    return PAGE_SIZES.includes(n) ? n : 50;
  };
  const [size, setSizeState] = useState(read);
  const [page, setPage] = useState(1);
  const pages = Math.max(1, Math.ceil(total / size));
  useEffect(() => setPage(1), resetDeps);
  const current = Math.min(page, pages);
  const setSize = (n) => {
    localStorage.setItem(key, String(n));
    setSizeState(n);
    setPage(1);
  };
  return { page: current, pages, size, total, setPage, setSize, slice: (rows) => rows.slice((current - 1) * size, current * size) };
}

/** Pager renders the page navigation and the page size select of usePager. */
export function Pager({ pager }) {
  const { page, pages, size, total, setPage, setSize } = pager;
  if (total === 0) return null;
  const from = (page - 1) * size + 1;
  const to = Math.min(total, page * size);
  return html`<div class="pager">
    <span class="faint">${t('common.pageRange', { from, to, total })}</span>
    <span style="flex:1"></span>
    <label class="pager-size"><span class="faint">${t('common.perPage')}</span>
      <select class="select" value=${String(size)} onChange=${(e) => setSize(Number(e.currentTarget.value))}>
        ${PAGE_SIZES.map((n) => html`<option value=${String(n)}>${n}</option>`)}
      </select></label>
    <${Button} size="sm" kind="ghost" icon="chevL" disabled=${page <= 1} aria-label=${t('common.prevPage')} title=${t('common.prevPage')} onClick=${() => setPage(page - 1)} />
    <span class="mono pager-pos">${page} / ${pages}</span>
    <${Button} size="sm" kind="ghost" icon="chevR" disabled=${page >= pages} aria-label=${t('common.nextPage')} title=${t('common.nextPage')} onClick=${() => setPage(page + 1)} />
  </div>`;
}
