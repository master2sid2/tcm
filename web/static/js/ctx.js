// Shared application context: current user, permissions, navigation and page header.
import { html, useEffect, createContext, useContext } from '/vendor/preact-htm.js';

export const AppCtx = createContext(null);
export const useApp = () => useContext(AppCtx);
export const RANK = { viewer: 1, editor: 2, admin: 3 };

// Application version, loaded once at startup (shown on the login screen and in the sidebar).
let version = '';
export const appVersion = () => version;
export async function loadVersion() {
  try {
    const res = await fetch('/api/v1/version');
    version = (await res.json()).version || '';
  } catch {
    version = '';
  }
}
export const versionLabel = () => (/^\d/.test(version) ? 'v' + version : version);

export function navigate(path) {
  location.hash = '#/' + path.replace(/^\//, '');
}

/** Page header with eyebrow, title and actions. */
export function PageHead({ eyebrow, title, children }) {
  useEffect(() => {
    document.title = `${title} · TCM`;
  }, [title]);
  return html`<header class="topbar"><div>${eyebrow ? html`<div class="eyebrow">${eyebrow}</div>` : null}<h1>${title}</h1></div>
    <div class="actions">${children}</div></header>`;
}

export function getTheme() {
  return localStorage.getItem('tcm.theme') || 'dark';
}

export function setTheme(v) {
  localStorage.setItem('tcm.theme', v);
  document.documentElement.dataset.theme = v;
}
