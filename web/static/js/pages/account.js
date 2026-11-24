import { html, useState } from '/vendor/preact-htm.js';
import { api } from '/js/api.js';
import { t, LANGUAGES, currentLang, setLang, fmtDate } from '/js/i18n.js';
import { PageHead, useApp, getTheme, setTheme } from '/js/ctx.js';
import { Button, Field, Seg, Panel, Callout, toast, errorText, fieldErrors } from '/js/ui.js';

export function AccountPage() {
  const { me } = useApp();
  const [f, setF] = useState({ current: '', new: '', confirm: '' });
  const [err, setErr] = useState(null);
  const [busy, setBusy] = useState(false);
  const [theme, setThemeState] = useState(getTheme());
  const fe = fieldErrors(err);

  const change = async (e) => {
    e.preventDefault();
    if (f.new !== f.confirm) {
      setErr({ code: 'validation', details: { confirm: t('auth.passwordsMismatch') } });
      return;
    }
    setBusy(true);
    setErr(null);
    try {
      await api.post('/auth/password', { current: f.current, new: f.new });
      setF({ current: '', new: '', confirm: '' });
      toast(t('account.passwordChanged'));
    } catch (e2) {
      setErr(e2);
    } finally {
      setBusy(false);
    }
  };

  return html`<${PageHead} eyebrow=${t('account.eyebrow')} title=${me.username} />
    <div class="content">
      <div class="grid cols-2">
        <${Panel} title=${t('account.profile')}>
          <dl class="kv">
            <dt>${t('auth.username')}</dt><dd>${me.username}</dd>
            <dt>${t('users.role')}</dt><dd>${t('roles.' + me.role)}</dd>
            <dt>${t('account.created')}</dt><dd>${fmtDate(me.createdAt)}</dd>
            <dt>${t('users.lastLogin')}</dt><dd>${fmtDate(me.lastLoginAt)}</dd>
          </dl>
        <//>
        <${Panel} title=${t('account.preferences')}>
          <div class="form">
            <${Field} label=${t('account.theme')}>
              <${Seg} value=${theme} onChange=${(v) => { setTheme(v); setThemeState(v); }} options=${[{ value: 'dark', label: t('account.dark') }, { value: 'light', label: t('account.light') }]} />
            <//>
            <${Field} label=${t('account.language')} help=${t('account.languageHelp')}>
              <select class="select" value=${currentLang()} onChange=${(e) => setLang(e.currentTarget.value)}>
                ${Object.entries(LANGUAGES).map(([k, v]) => html`<option value=${k}>${v}</option>`)}
              </select>
            <//>
          </div>
        <//>
      </div>
      <${Panel} title=${t('account.changePassword')}>
        <form class="form" style="max-width:420px" onSubmit=${change}>
          ${err && err.code !== 'validation' ? html`<${Callout} kind="bad"><p>${errorText(err)}</p><//>` : null}
          <${Field} label=${t('account.currentPassword')} error=${fe.current}><input class="input" type="password" value=${f.current} onInput=${(e) => setF({ ...f, current: e.currentTarget.value })} autocomplete="current-password" required /><//>
          <${Field} label=${t('users.newPassword')} error=${fe.new} help=${t('auth.passwordHelp')}><input class="input" type="password" value=${f.new} onInput=${(e) => setF({ ...f, new: e.currentTarget.value })} autocomplete="new-password" required /><//>
          <${Field} label=${t('auth.confirmPassword')} error=${fe.confirm}><input class="input" type="password" value=${f.confirm} onInput=${(e) => setF({ ...f, confirm: e.currentTarget.value })} autocomplete="new-password" required /><//>
          <div><${Button} kind="primary" type="submit" loading=${busy}>${t('account.update')}<//></div>
        </form>
      <//>
    </div>`;
}
