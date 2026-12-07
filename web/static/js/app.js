import { html, render, useState, useEffect } from '/vendor/preact-htm.js';
import { AppCtx, RANK, getTheme, setTheme, loadVersion, versionLabel } from '/js/ctx.js';
import { api, setUnauthorizedHandler } from '/js/api.js';
import { initI18n, t, LANGUAGES, currentLang, setLang } from '/js/i18n.js';
import { Icon, BrandMark, Button, Field, Callout, Toasts, ConfirmHost, errorText, fieldErrors, initials } from '/js/ui.js';
import { OverviewPage } from '/js/pages/overview.js';
import { ServersPage } from '/js/pages/servers.js';
import { RoutesPage } from '/js/pages/routes.js';
import { MiddlewaresPage } from '/js/pages/middlewares.js';
import { CertificatesPage } from '/js/pages/certificates.js';
import { SettingsPage } from '/js/pages/settings.js';
import { UsersPage } from '/js/pages/users.js';
import { ConfigPage } from '/js/pages/config.js';
import { AccountPage } from '/js/pages/account.js';
import { ApiPage } from '/js/pages/api.js';

// ---------- hash router ----------
function parseHash() {
  const raw = location.hash.replace(/^#\/?/, '');
  const [path, query = ''] = raw.split('?');
  return { parts: path.split('/').filter(Boolean), query: new URLSearchParams(query) };
}

function useHashRoute() {
  const [route, setRoute] = useState(parseHash());
  useEffect(() => {
    const h = () => setRoute(parseHash());
    window.addEventListener('hashchange', h);
    return () => window.removeEventListener('hashchange', h);
  }, []);
  return route;
}

const PAGES = [
  { id: '', icon: 'gauge', label: 'nav.overview', comp: OverviewPage, group: 'main' },
  { id: 'routes', icon: 'route', label: 'nav.routes', comp: RoutesPage, group: 'main' },
  { id: 'servers', icon: 'server', label: 'nav.servers', comp: ServersPage, group: 'main' },
  { id: 'middlewares', icon: 'layers', label: 'nav.middlewares', comp: MiddlewaresPage, group: 'main' },
  { id: 'certificates', icon: 'shield', label: 'nav.certificates', comp: CertificatesPage, group: 'main' },
  { id: 'config', icon: 'code', label: 'nav.config', comp: ConfigPage, group: 'main' },
  { id: 'settings', icon: 'sliders', label: 'nav.settings', comp: SettingsPage, group: 'admin' },
  { id: 'users', icon: 'users', label: 'nav.users', comp: UsersPage, group: 'admin', role: 'admin' },
  { id: 'api', icon: 'key', label: 'nav.api', comp: ApiPage, group: 'admin' },
  { id: 'account', icon: 'user', label: 'nav.account', comp: AccountPage, group: 'hidden' },
];

// ---------- shell ----------
function Shell({ me, onLogout }) {
  const route = useHashRoute();
  const [counts, setCounts] = useState(null);
  const [theme, setThemeState] = useState(getTheme());
  const can = (role) => RANK[me.role] >= RANK[role];

  useEffect(() => {
    let alive = true;
    const load = () =>
      api.get('/overview').then((o) => alive && setCounts(o)).catch(() => {});
    load();
    const id = setInterval(() => document.visibilityState === 'visible' && load(), 20000);
    return () => {
      alive = false;
      clearInterval(id);
    };
  }, []);

  const page = PAGES.find((p) => p.id === (route.parts[0] || '')) || PAGES[0];
  const allowed = !page.role || can(page.role);
  const Page = allowed ? page.comp : OverviewPage;
  const toggleTheme = () => {
    const next = theme === 'dark' ? 'light' : 'dark';
    setTheme(next);
    setThemeState(next);
  };
  const refreshCounts = () => api.get('/overview').then(setCounts).catch(() => {});
  const navCount = (id) => {
    if (!counts) return null;
    if (id === 'routes') return html`<span class="count">${counts.published}/${counts.routes}</span>`;
    if (id === 'servers') {
      const bad = counts.servers.filter((s) => s.enabled && s.lastError).length;
      return html`<span class=${'count' + (bad ? ' alert' : '')}>${bad ? '! ' : ''}${counts.servers.length}</span>`;
    }
    if (id === 'config' && counts.warnings.length) return html`<span class="count alert">${counts.warnings.length}</span>`;
    return null;
  };
  const link = (p) =>
    (!p.role || can(p.role)) &&
    html`<a href=${'#/' + p.id} class=${page.id === p.id ? 'active' : ''}><${Icon} name=${p.icon} />${t(p.label)}${navCount(p.id)}</a>`;

  return html`<${AppCtx.Provider} value=${{ me, can, counts, refreshCounts, route }}>
    <div class="shell">
      <aside class="sidebar">
        <div class="brand"><${BrandMark} /><div><div class="brand-name">TCM <span class="ver" title=${t('app.version') + ': ' + versionLabel()}>${versionLabel()}</span></div><div class="brand-sub">${t('app.tagline')}</div></div></div>
        <nav class="nav">
          <div class="nav-label">${t('nav.groupMain')}</div>
          ${PAGES.filter((p) => p.group === 'main').map(link)}
          <div class="nav-label">${t('nav.groupAdmin')}</div>
          ${PAGES.filter((p) => p.group === 'admin').map(link)}
        </nav>
        <div class="sidebar-foot">
          <a href="#/account" class="avatar" title=${t('nav.account')}>${initials(me.username)}</a>
          <a href="#/account" class="who" style="color:inherit;text-decoration:none"><b>${me.username}</b><span>${t('roles.' + me.role)}</span></a>
          <${Button} kind="ghost" size="sm" icon=${theme === 'dark' ? 'sun' : 'moon'} title=${t('common.toggleTheme')} aria-label=${t('common.toggleTheme')} onClick=${toggleTheme} />
          <${Button} kind="ghost" size="sm" icon="logout" title=${t('auth.logout')} aria-label=${t('auth.logout')} onClick=${onLogout} />
        </div>
      </aside>
      <main class="main" key=${page.id}><${Page} /></main>
    </div>
  <//>`;
}

// ---------- auth screens ----------
function AuthArt() {
  const wires = [0, 1, 2, 3, 4].map((i) => {
    const y = 140 + i * 90;
    return html`<path d=${`M 120 380 C 300 380, 300 ${y}, 520 ${y}`} class="wire live" style=${{ animationDelay: `${i * -0.2}s` }} />
      <rect x="520" y=${y - 14} width="110" height="28" rx="4" class="node-r" />
      <circle cx="534" cy=${y} r="3.5" fill="var(--ok)" />`;
  });
  return html`<div class="auth-art">
    <svg class="bg topo" viewBox="0 0 700 760" preserveAspectRatio="xMidYMid slice" aria-hidden="true">
      <style>.node-r{fill:var(--panel-2);stroke:var(--line-strong)}</style>
      ${wires}
      <rect x="40" y="350" width="90" height="60" rx="6" fill="var(--panel-2)" stroke="var(--signal)" />
      <text x="85" y="386" text-anchor="middle" fill="var(--signal)" font-family="Chakra Petch" font-weight="700" font-size="16">LB</text>
    </svg>
    <div style="position:relative"><div class="row"><${BrandMark} /><span class="brand-name">TCM</span><span class="ver">${versionLabel()}</span></div></div>
    <div style="position:relative" class="stack">
      <div class="big" dangerouslySetInnerHTML=${{ __html: t('auth.hero') }}></div>
      <p class="lede">${t('auth.lede')}</p>
    </div>
  </div>`;
}

function LangPick() {
  const langs = Object.entries(LANGUAGES);
  if (langs.length < 2) return null;
  return html`<select class="select lang-pick" style="width:auto" value=${currentLang()} onChange=${(e) => setLang(e.currentTarget.value)}>
    ${langs.map(([k, v]) => html`<option value=${k}>${v}</option>`)}
  </select>`;
}

function SetupScreen({ onDone }) {
  const [f, setF] = useState({ token: new URLSearchParams(location.search).get('token') || '', username: 'admin', password: '', confirm: '' });
  const [err, setErr] = useState(null);
  const [busy, setBusy] = useState(false);
  const set = (k) => (e) => setF({ ...f, [k]: e.currentTarget.value });
  const fe = fieldErrors(err);
  const submit = async (e) => {
    e.preventDefault();
    if (f.password !== f.confirm) {
      setErr({ code: 'validation', details: { confirm: t('auth.passwordsMismatch') } });
      return;
    }
    setBusy(true);
    setErr(null);
    try {
      const me = await api.post('/setup', { token: f.token, username: f.username, password: f.password });
      onDone(me);
    } catch (e2) {
      setErr(e2);
    } finally {
      setBusy(false);
    }
  };
  return html`<div class="auth"><${AuthArt} />
    <div class="auth-form" style="position:relative"><${LangPick} />
      <form class="auth-card" onSubmit=${submit}>
        <div><div class="eyebrow mono" style="color:var(--signal);font-size:11px;letter-spacing:.12em;text-transform:uppercase">${t('setup.eyebrow')}</div><h2>${t('setup.title')}</h2></div>
        <${Callout} kind="info"><p>${t('setup.hint')}</p><//>
        ${err && err.code !== 'validation' ? html`<${Callout} kind="bad"><p>${errorText(err)}</p><//>` : null}
        <${Field} label=${t('setup.token')} error=${fe.token}><input class="input mono" value=${f.token} onInput=${set('token')} required autocomplete="off" /><//>
        <${Field} label=${t('auth.username')} error=${fe.username}><input class="input" value=${f.username} onInput=${set('username')} required autocomplete="username" /><//>
        <${Field} label=${t('auth.password')} error=${fe.password} help=${t('auth.passwordHelp')}><input class="input" type="password" value=${f.password} onInput=${set('password')} required autocomplete="new-password" /><//>
        <${Field} label=${t('auth.confirmPassword')} error=${fe.confirm}><input class="input" type="password" value=${f.confirm} onInput=${set('confirm')} required autocomplete="new-password" /><//>
        <${Button} kind="primary" type="submit" loading=${busy}>${t('setup.submit')}<//>
      </form>
      <div class="auth-version">TCM ${versionLabel()}</div>
    </div>
  </div>`;
}

function LoginScreen({ onDone }) {
  const [f, setF] = useState({ username: '', password: '' });
  const [err, setErr] = useState(null);
  const [busy, setBusy] = useState(false);
  const submit = async (e) => {
    e.preventDefault();
    setBusy(true);
    setErr(null);
    try {
      onDone(await api.post('/auth/login', f));
    } catch (e2) {
      setErr(e2);
    } finally {
      setBusy(false);
    }
  };
  return html`<div class="auth"><${AuthArt} />
    <div class="auth-form" style="position:relative"><${LangPick} />
      <form class="auth-card" onSubmit=${submit}>
        <div><div class="mono" style="color:var(--signal);font-size:11px;letter-spacing:.12em;text-transform:uppercase">${t('auth.eyebrow')}</div><h2>${t('auth.title')}</h2></div>
        ${err ? html`<${Callout} kind="bad"><p>${errorText(err)}</p><//>` : null}
        <${Field} label=${t('auth.username')}><input class="input" value=${f.username} onInput=${(e) => setF({ ...f, username: e.currentTarget.value })} required autofocus autocomplete="username" /><//>
        <${Field} label=${t('auth.password')}><input class="input" type="password" value=${f.password} onInput=${(e) => setF({ ...f, password: e.currentTarget.value })} required autocomplete="current-password" /><//>
        <${Button} kind="primary" type="submit" loading=${busy}>${t('auth.submit')}<//>
      </form>
      <div class="auth-version">TCM ${versionLabel()}</div>
    </div>
  </div>`;
}

// ---------- root ----------
function Root() {
  const [state, setState] = useState({ phase: 'loading', me: null });

  useEffect(() => {
    setUnauthorizedHandler(() => setState({ phase: 'login', me: null }));
    (async () => {
      try {
        const st = await api.get('/setup/status');
        if (st.needsSetup) return setState({ phase: 'setup', me: null });
        const me = await api.get('/auth/me');
        setState({ phase: 'app', me });
      } catch {
        setState({ phase: 'login', me: null });
      }
    })();
  }, []);

  const logout = async () => {
    await api.post('/auth/logout').catch(() => {});
    setState({ phase: 'login', me: null });
  };

  let body = null;
  if (state.phase === 'setup') body = html`<${SetupScreen} onDone=${(me) => setState({ phase: 'app', me })} />`;
  else if (state.phase === 'login') body = html`<${LoginScreen} onDone=${(me) => setState({ phase: 'app', me })} />`;
  else if (state.phase === 'app') body = html`<${Shell} me=${state.me} onLogout=${logout} />`;
  return html`${body}<${Toasts} /><${ConfirmHost} />`;
}

setTheme(getTheme());
Promise.all([initI18n(), loadVersion()]).then(() => render(html`<${Root} />`, document.getElementById('app')));
