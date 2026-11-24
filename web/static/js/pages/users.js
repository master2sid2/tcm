import { html, useState } from '/vendor/preact-htm.js';
import { api } from '/js/api.js';
import { t, relTime } from '/js/i18n.js';
import { PageHead, useApp } from '/js/ctx.js';
import { Button, Field, Switch, Seg, Modal, Panel, Badge, Callout, useAsync, Loading, ErrorBox, toast, confirmDialog, errorText, fieldErrors, initials } from '/js/ui.js';

const ROLES = ['admin', 'editor', 'viewer'];

export function UsersPage() {
  const { me } = useApp();
  const { data, error, loading, reload } = useAsync(() => api.get('/users'), []);
  const [edit, setEdit] = useState(null);

  const remove = async (u) => {
    if (!(await confirmDialog(t('users.deleteConfirm', { name: u.username })))) return;
    try {
      await api.del('/users/' + u.id);
      toast(t('users.deleted'));
      reload(true);
    } catch (e) {
      toast(errorText(e), 'bad');
    }
  };

  return html`<${PageHead} eyebrow=${t('users.eyebrow')} title=${t('nav.users')}>
      <${Button} kind="primary" icon="plus" onClick=${() => setEdit({ username: '', password: '', role: 'viewer', disabled: false })}>${t('users.add')}<//>
    <//>
    <div class="content">
      ${error ? html`<${ErrorBox} error=${error} onRetry=${reload} />` : null}
      ${loading && !data ? html`<${Loading} />` : null}
      ${data &&
      html`<${Panel} bodyClass="">
        <div class="table-wrap"><table class="table">
          <thead><tr><th>${t('users.user')}</th><th>${t('users.role')}</th><th>${t('users.status')}</th><th>${t('users.lastLogin')}</th><th class="w-0"></th></tr></thead>
          <tbody>${data.map(
            (u) => html`<tr key=${u.id} class=${u.disabled ? 'dim' : ''}>
              <td><div class="row" style="flex-wrap:nowrap"><span class="avatar">${initials(u.username)}</span><b>${u.username}</b>${u.id === me.id ? html`<${Badge} kind="flow">${t('users.you')}<//>` : null}</div></td>
              <td><${Badge} kind=${u.role === 'admin' ? 'warn' : ''}>${t('roles.' + u.role)}<//></td>
              <td>${u.disabled ? html`<${Badge} kind="bad">${t('users.disabled')}<//>` : html`<${Badge} kind="ok">${t('users.active')}<//>`}</td>
              <td class="muted">${relTime(u.lastLoginAt)}</td>
              <td><div class="row" style="flex-wrap:nowrap;gap:4px">
                <${Button} size="sm" kind="ghost" icon="edit" aria-label=${t('common.edit')} onClick=${() => setEdit({ ...u, password: '' })} />
                ${u.id !== me.id && html`<${Button} size="sm" kind="ghost" icon="trash" aria-label=${t('common.delete')} onClick=${() => remove(u)} />`}
              </div></td>
            </tr>`,
          )}</tbody>
        </table></div>
        <div class="panel-body" style="border-top:1px solid var(--line)">
          <div class="grid cols-3" style="font-size:12.5px">${ROLES.map((r) => html`<div><b>${t('roles.' + r)}</b><div class="muted">${t('roles.' + r + 'Desc')}</div></div>`)}</div>
        </div>
      <//>`}
    </div>
    ${edit && html`<${UserForm} initial=${edit} self=${edit.id === me.id} onClose=${() => setEdit(null)} onSaved=${() => { setEdit(null); reload(true); }} />`}`;
}

function UserForm({ initial, self, onClose, onSaved }) {
  const [f, setF] = useState(initial);
  const [err, setErr] = useState(null);
  const [busy, setBusy] = useState(false);
  const fe = fieldErrors(err);
  const isNew = !initial.id;
  const save = async () => {
    setBusy(true);
    setErr(null);
    try {
      if (isNew) await api.post('/users', f);
      else await api.put('/users/' + f.id, f);
      toast(t('common.saved'));
      onSaved();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  return html`<${Modal} size="sm" title=${isNew ? t('users.addTitle') : t('users.editTitle', { name: initial.username })} onClose=${onClose}
    footer=${html`<${Button} onClick=${onClose}>${t('common.cancel')}<//><${Button} kind="primary" loading=${busy} onClick=${save}>${t('common.save')}<//>`}>
    <div class="form">
      ${err && err.code !== 'validation' ? html`<${Callout} kind="bad"><p>${errorText(err)}</p><//>` : null}
      <${Field} label=${t('auth.username')} error=${fe.username}><input class="input" value=${f.username} disabled=${!isNew} onInput=${(e) => setF({ ...f, username: e.currentTarget.value })} autocomplete="off" /><//>
      <${Field} label=${isNew ? t('auth.password') : t('users.newPassword')} error=${fe.password} help=${isNew ? t('auth.passwordHelp') : t('users.keepPassword')}>
        <input class="input" type="password" value=${f.password} onInput=${(e) => setF({ ...f, password: e.currentTarget.value })} autocomplete="new-password" />
      <//>
      <${Field} label=${t('users.role')} error=${fe.role}>
        <${Seg} value=${f.role} disabled=${self} onChange=${(v) => setF({ ...f, role: v })} options=${ROLES.map((r) => ({ value: r, label: t('roles.' + r) }))} />
      <//>
      ${!self && html`<${Switch} checked=${f.disabled} onChange=${(v) => setF({ ...f, disabled: v })} label=${t('users.disableAccount')} hint=${t('users.disableHint')} />`}
    </div>
  <//>`;
}
