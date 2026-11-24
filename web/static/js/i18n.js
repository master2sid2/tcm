// Minimal i18n: dictionaries live in /i18n/<lang>.json, keys are dot paths, params use {name}.
// To add a language, drop a JSON file next to en.json and register it in LANGUAGES.

export const LANGUAGES = { en: 'English' };

const FALLBACK = 'en';
let lang = FALLBACK;
let dict = {};
let fallbackDict = {};

async function load(code) {
  const res = await fetch(`/i18n/${code}.json`, { cache: 'no-cache' });
  if (!res.ok) throw new Error(`cannot load language ${code}`);
  return res.json();
}

/** Loads the preferred language (stored choice, then browser language, then English). */
export async function initI18n() {
  const stored = localStorage.getItem('tcm.lang');
  const browser = (navigator.language || '').slice(0, 2);
  lang = [stored, browser].find((l) => l && LANGUAGES[l]) || FALLBACK;
  fallbackDict = await load(FALLBACK);
  dict = lang === FALLBACK ? fallbackDict : await load(lang).catch(() => fallbackDict);
  document.documentElement.lang = lang;
}

export function currentLang() {
  return lang;
}

export function setLang(code) {
  localStorage.setItem('tcm.lang', code);
  location.reload();
}

function lookup(d, key) {
  return key.split('.').reduce((o, k) => (o == null ? undefined : o[k]), d);
}

/** Translates key; returns the key itself when missing so gaps are visible. */
export function t(key, params) {
  let s = lookup(dict, key);
  if (typeof s !== 'string') s = lookup(fallbackDict, key);
  if (typeof s !== 'string') return key;
  if (params) s = s.replace(/\{(\w+)\}/g, (_, k) => (params[k] ?? ''));
  return s;
}

/** Like t, but returns fallback (instead of the key) when the key is missing. */
export function tOr(key, fallback, params) {
  const s = t(key, params);
  return s === key ? fallback : s;
}

export function relTime(value) {
  if (!value) return t('common.never');
  const diff = (new Date(value).getTime() - Date.now()) / 1000;
  const abs = Math.abs(diff);
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: 'auto' });
  if (abs < 45) return rtf.format(Math.round(diff), 'second');
  if (abs < 2700) return rtf.format(Math.round(diff / 60), 'minute');
  if (abs < 64800) return rtf.format(Math.round(diff / 3600), 'hour');
  return rtf.format(Math.round(diff / 86400), 'day');
}

export function fmtDate(value) {
  if (!value) return '—';
  return new Intl.DateTimeFormat(lang, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(value));
}
