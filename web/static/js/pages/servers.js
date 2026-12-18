import { html, useState } from '/vendor/preact-htm.js';
import { api } from '/js/api.js';
import { t, relTime } from '/js/i18n.js';
import { PageHead, useApp } from '/js/ctx.js';
import {
  Button, Field, Switch, Seg, Tags, Modal, Badge, Empty, Callout, Icon, useAsync, Loading, ErrorBox,
  toast, confirmDialog, errorText, fieldErrors, fmtInterval, PasswordInput
} from '/js/ui.js';

const EMPTY = {
  name: '', apiUrl: 'http://', authType: 'none', authUsername: '', authPassword: '', authToken: '', apiSkipVerify: false,
  upstreamHost: '', upstreamMode: 'auto', upstreamScheme: 'http', upstreamPort: 80, upstreamVerify: false,
  autoPublish: true, providers: ['docker'], exclude: [], enabled: true, pollInterval: 0, missingAction: '', notes: '',
};

function status(sv) {
  if (!sv.enabled) return { led: '', label: t('servers.disabled'), kind: '' };
  if (sv.lastError) return { led: 'bad', label: t('servers.error'), kind: 'bad' };
  if (!sv.lastOkAt) return { led: 'warn', label: t('servers.pending'), kind: 'warn' };
  return { led: 'ok', label: t('servers.online'), kind: 'ok' };
}

export function ServersPage() {
  const { can, refreshCounts } = useApp();
  const { data, error, loading, reload } = useAsync(() => api.get('/servers'), [], 10000);
  // Global polling default, shown as placeholder in the server form.
  const defaults = useAsync(() => Promise.all([api.get('/settings'), api.get('/system')]), []);
  const globalInterval = defaults.data ? defaults.data[0].settings.pollInterval || defaults.data[1].defaultPollInterval : 0;
  const globalMissing = defaults.data?.[0].settings.missingAction;
  const [edit, setEdit] = useState(null);
  const [busy, setBusy] = useState({});

  const sync = async (sv) => {
    setBusy({ ...busy, [sv.id]: true });
    try {
      const st = await api.post(`/servers/${sv.id}/sync`);
      toast(t(st.deleted ? 'servers.syncedDeleted' : 'servers.synced', { name: sv.name, a: st.added, u: st.updated, m: st.missing, d: st.deleted }));
    } catch (e) {
      toast(errorText(e), 'bad');
    } finally {
      setBusy((b) => ({ ...b, [sv.id]: false }));
      reload(true);
      refreshCounts();
    }
  };
  const remove = async (sv) => {
    if (!(await confirmDialog(t('servers.deleteConfirm', { name: sv.name })))) return;
    try {
      await api.del(`/servers/${sv.id}`);
      toast(t('servers.deleted'));
      reload(true);
      refreshCounts();
    } catch (e) {
      toast(errorText(e), 'bad');
    }
  };

  return html`<${PageHead} eyebrow=${t('servers.eyebrow')} title=${t('nav.servers')}>
      ${can('editor') && html`<${Button} kind="primary" icon="plus" onClick=${() => setEdit({ ...EMPTY })}>${t('servers.add')}<//>`}
    <//>
    <div class="content">
      ${error ? html`<${ErrorBox} error=${error} onRetry=${reload} />` : null}
      ${loading && !data ? html`<${Loading} />` : null}
      ${data && data.length === 0
        ? html`<div class="panel"><${Empty} icon="server" title=${t('servers.emptyTitle')} text=${t('servers.emptyText')}>
            ${can('editor') && html`<${Button} kind="primary" icon="plus" onClick=${() => setEdit({ ...EMPTY })}>${t('servers.add')}<//>`}
          <//></div>`
        : null}
      ${data && data.length > 0 &&
      html`<div class="cards">
        ${data.map((sv) => {
          const st = status(sv);
          return html`<article class="panel card" key=${sv.id}>
            <div class="card-top">
              <span class=${'led ' + st.led} style="margin-top:8px"></span>
              <div style="flex:1;min-width:0"><h3>${sv.name}</h3><div class="url">${sv.apiUrl}</div></div>
              <${Badge} kind=${st.kind}>${st.label}<//>
            </div>
            <div class="between">
              <div class="meter"><b>${sv.publishedCount}</b><span>/ ${sv.routeCount} ${t('servers.routesPublished')}</span></div>
              ${sv.autoPublish ? html`<${Badge} kind="flow" icon="zap">${t('servers.autoPublish')}<//>` : html`<${Badge} kind="outline">${t('servers.manualApprove')}<//>`}
            </div>
            <dl class="meta">
              <dt>${t('servers.version')}</dt><dd>${sv.traefikVersion || '—'}</dd>
              <dt>${t('servers.upstream')}</dt><dd>${sv.upstreamMode === 'fixed' ? `${sv.upstreamScheme}://${sv.upstreamHost || hostOf(sv.apiUrl)}:${sv.upstreamPort}` : `${t('servers.autoBy')} → ${sv.upstreamHost || hostOf(sv.apiUrl)}`}</dd>
              <dt>${t('servers.entryPoints')}</dt><dd>${(sv.entryPoints || []).map((e) => `${e.name}${e.port ? ':' + e.port : ''}`).join(', ') || '—'}</dd>
              <dt>${t('servers.providers')}</dt><dd>${sv.providers.length ? sv.providers.join(', ') : t('servers.allProviders')}</dd>
              <dt>${t('servers.polling')}</dt><dd class="parts">${sv.enabled
                ? html`<span>${t('servers.pollEvery', { every: fmtInterval(sv.effectiveInterval) })}${sv.pollInterval ? '' : html` <span class="faint">(${t('servers.global')})</span>`}</span>
                    <span>${t('servers.pollNext', { next: relTime(sv.nextSyncAt) })}</span>
                    <span>${t('servers.pollTook', { ms: sv.lastDurationMs })}</span>`
                : t('servers.pollingOff')}</dd>
              <dt>${t('servers.lastSync')}</dt><dd>${relTime(sv.lastSyncAt)}</dd>
            </dl>
            ${sv.lastError ? html`<div class="err-box">${sv.lastError}</div>` : null}
            ${can('editor') &&
            html`<div class="foot">
              <${Button} size="sm" icon="refresh" loading=${busy[sv.id]} disabled=${!sv.enabled} onClick=${() => sync(sv)}>${t('servers.syncNow')}<//>
              <a class="btn sm ghost" href=${'#/routes?server=' + sv.id}><${Icon} name="route" />${t('nav.routes')}</a>
              <span style="flex:1"></span>
              <${Button} size="sm" kind="ghost" icon="edit" title=${t('common.edit')} aria-label=${t('common.edit')} onClick=${() => setEdit({ ...sv, authPassword: '', authToken: '' })} />
              <${Button} size="sm" kind="ghost" icon="trash" title=${t('common.delete')} aria-label=${t('common.delete')} onClick=${() => remove(sv)} />
            </div>`}
          </article>`;
        })}
      </div>`}
    </div>
    ${edit && html`<${ServerForm} initial=${edit} globalInterval=${globalInterval} globalMissing=${globalMissing} onClose=${() => setEdit(null)} onSaved=${() => { setEdit(null); reload(true); refreshCounts(); setTimeout(() => reload(true), 2500); }} />`}`;
}

function hostOf(u) {
  try {
    return new URL(u).hostname;
  } catch {
    return '';
  }
}

function ServerForm({ initial, globalInterval, globalMissing, onClose, onSaved }) {
  const [f, setF] = useState(initial);
  const [err, setErr] = useState(null);
  const [busy, setBusy] = useState(false);
  const [test, setTest] = useState(null);
  const [testing, setTesting] = useState(false);
  const fe = fieldErrors(err);
  const set = (k, v) => setF((x) => ({ ...x, [k]: v }));
  const inp = (k) => (e) => set(k, e.currentTarget.value);
  const isNew = !initial.id;

  const payload = () => ({ ...f, upstreamPort: Number(f.upstreamPort) || 0, pollInterval: Number(f.pollInterval) || 0 });
  const save = async () => {
    setBusy(true);
    setErr(null);
    try {
      if (isNew) await api.post('/servers', payload());
      else await api.put(`/servers/${f.id}`, payload());
      toast(t('common.saved'));
      onSaved();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  const runTest = async () => {
    setTesting(true);
    setErr(null);
    try {
      setTest(await api.post('/servers/test', { ...payload(), id: f.id || 0 }));
    } catch (e) {
      // Validation problems belong to the form fields; anything else is shown in the result dialog.
      if (e.code === 'validation') setErr(e);
      else setTest({ ok: false, error: errorText(e), apiUrl: f.apiUrl });
    } finally {
      setTesting(false);
    }
  };

  return html`<${Modal} title=${isNew ? t('servers.addTitle') : t('servers.editTitle', { name: initial.name })} onClose=${onClose}
    footer=${html`<div class="left"><${Button} icon="plug" loading=${testing} onClick=${runTest}>${t('servers.test')}<//></div>
      <${Button} onClick=${onClose}>${t('common.cancel')}<//>
      <${Button} kind="primary" loading=${busy} onClick=${save}>${t('common.save')}<//>`}>
    <div class="form">
      ${err && err.code !== 'validation' ? html`<${Callout} kind="bad"><p>${errorText(err)}</p><//>` : null}
      <div class="form-row">
        <${Field} label=${t('servers.name')} error=${fe.name}><input class="input" value=${f.name} onInput=${inp('name')} placeholder="app-01" /><//>
        <${Field} label=${t('servers.apiUrl')} error=${fe.apiUrl} help=${t('servers.apiUrlHelp')}><input class="input mono" value=${f.apiUrl} onInput=${inp('apiUrl')} placeholder="http://10.0.0.5:8080" /><//>
      </div>

      <div class="form-section"><h4>${t('servers.secApi')}</h4>
        <${Field} label=${t('servers.authType')}>
          <${Seg} value=${f.authType} onChange=${(v) => set('authType', v)} options=${[
            { value: 'none', label: t('servers.authNone') }, { value: 'basic', label: 'Basic' }, { value: 'bearer', label: 'Bearer' }]} />
        <//>
        ${f.authType === 'basic' &&
        html`<div class="form-row">
          <${Field} label=${t('auth.username')} error=${fe.authUsername}><input class="input" value=${f.authUsername} onInput=${inp('authUsername')} autocomplete="off" /><//>
          <${Field} label=${t('auth.password')} help=${initial.authPasswordSet ? t('servers.keepSecret') : ''}><${PasswordInput} value=${f.authPassword} onInput=${inp('authPassword')} autocomplete="new-password" /><//>
        </div>`}
        ${f.authType === 'bearer' &&
        html`<${Field} label=${t('servers.token')} error=${fe.authToken} help=${initial.authTokenSet ? t('servers.keepSecret') : ''}><${PasswordInput} class="mono" value=${f.authToken} onInput=${inp('authToken')} autocomplete="off" /><//>`}
        <${Switch} checked=${f.apiSkipVerify} onChange=${(v) => set('apiSkipVerify', v)} label=${t('servers.skipVerify')} hint=${t('servers.skipVerifyHint')} />
      </div>

      <div class="form-section"><h4>${t('servers.secUpstream')}</h4>
        <div class="form-row">
          <${Field} label=${t('servers.upstreamHost')} help=${t('servers.upstreamHostHelp')}><input class="input mono" value=${f.upstreamHost} onInput=${inp('upstreamHost')} placeholder=${hostOf(f.apiUrl) || '10.0.0.5'} /><//>
          <${Field} label=${t('servers.upstreamMode')}>
            <${Seg} value=${f.upstreamMode} onChange=${(v) => set('upstreamMode', v)} options=${[{ value: 'auto', label: t('common.auto') }, { value: 'fixed', label: t('servers.fixed') }]} />
          <//>
        </div>
        ${f.upstreamMode === 'auto'
          ? html`<p class="help faint" style="margin:0;font-size:12.5px">${t('servers.autoHelp')}</p>`
          : html`<div class="form-row">
              <${Field} label=${t('servers.scheme')} error=${fe.upstreamScheme}>
                <${Seg} value=${f.upstreamScheme} onChange=${(v) => setF((x) => ({ ...x, upstreamScheme: v, upstreamPort: v === 'https' ? 443 : 80 }))} options=${[{ value: 'http', label: 'HTTP' }, { value: 'https', label: 'HTTPS' }]} />
              <//>
              <${Field} label=${t('servers.port')} error=${fe.upstreamPort}><input class="input mono" type="number" min="1" max="65535" value=${f.upstreamPort} onInput=${inp('upstreamPort')} /><//>
            </div>`}
        <${Switch} checked=${f.upstreamVerify} onChange=${(v) => set('upstreamVerify', v)} label=${t('servers.upstreamVerify')} hint=${t('servers.upstreamVerifyHint')} />
      </div>

      <div class="form-section"><h4>${t('servers.secDiscovery')}</h4>
        <${Switch} checked=${f.autoPublish} onChange=${(v) => set('autoPublish', v)} label=${t('servers.autoPublish')} hint=${t('servers.autoPublishHint')} />
        <${Field} label=${t('servers.providers')} help=${t('servers.providersHelp')}>
          <${Tags} value=${f.providers} onChange=${(v) => set('providers', v)} placeholder="docker" suggestions=${['docker', 'file', 'swarm', 'kubernetescrd', 'consulcatalog']} />
        <//>
        <${Field} label=${t('servers.exclude')} help=${t('servers.excludeHelp')}>
          <${Tags} value=${f.exclude} onChange=${(v) => set('exclude', v)} placeholder="traefik-*" />
        <//>
        <${Field} label=${t('servers.missingAction')} error=${fe.missingAction} help=${t('servers.missingActionHelp', { d: t('settings.missing_' + (globalMissing || 'keep')) })}>
          <${Seg} value=${f.missingAction || ''} onChange=${(v) => set('missingAction', v)} options=${[
            { value: '', label: t('servers.global') }, { value: 'keep', label: t('settings.missing_keep') },
            { value: 'disable', label: t('settings.missing_disable') }, { value: 'delete', label: t('settings.missing_delete') }]} />
        <//>
        ${f.missingAction === 'delete' ? html`<${Callout} kind="warn"><p>${t('settings.missingDeleteWarn')}</p><//>` : null}
        <${Switch} checked=${f.enabled} onChange=${(v) => set('enabled', v)} label=${t('servers.enabled')} hint=${t('servers.enabledHint')} />
        <${Field} label=${t('servers.pollInterval')} error=${fe.pollInterval} help=${t('servers.pollIntervalHelp', { d: fmtInterval(globalInterval) })}>
          <input class="input mono" style="max-width:200px" type="number" min="0" max="86400" value=${f.pollInterval || ''}
            placeholder=${String(globalInterval || '')} onInput=${inp('pollInterval')} />
        <//>
        <${Field} label=${t('common.notes')}><textarea class="textarea" style="min-height:60px;font-family:var(--font-body)" value=${f.notes} onInput=${inp('notes')}></textarea><//>
      </div>
    </div>
  <//>
  ${test && html`<${TestModal} res=${test} onClose=${() => setTest(null)} />`}`;
}

// ProtoBadge shows how an app router will be published: TLS, passthrough or plain, per protocol.
function ProtoBadge({ r }) {
  const proto = (r.protocol || 'http').toUpperCase();
  if (r.protocol === 'udp') return html`<${Badge} kind="outline">UDP<//>`;
  if (r.passthrough) return html`<${Badge} kind="flow" icon="lock">${proto} · ${t('routes.passthrough')}<//>`;
  if (r.tls) return html`<${Badge} kind="flow" icon="lock">${r.protocol === 'tcp' ? 'TCP+TLS' : 'TLS'}<//>`;
  return html`<${Badge} kind="outline">${proto}<//>`;
}

function TestModal({ res, onClose }) {
  const routers = res.routers || [];
  const included = routers.filter((r) => r.included && r.conflict !== 'rule');
  const duplicates = routers.filter((r) => r.included && r.conflict === 'rule');
  const ignored = routers.filter((r) => !r.included);
  const dup = res.duplicate;
  return html`<${Modal} title=${t('servers.testTitle')} onClose=${onClose}
    footer=${html`<${Button} kind="primary" onClick=${onClose}>${t('common.ok')}<//>`}>
    <div class="form">
      ${dup &&
      html`<${Callout} kind="bad" title=${t('servers.dupTitle', { name: dup.serverName })}>
        <p>${t('servers.dupReason_' + dup.reason)}</p><p class="muted" style="margin-top:6px">${t('servers.dupHint')}</p><//>`}
      ${res.ok
        ? html`<${Callout} kind=${dup ? 'warn' : 'ok'} title=${t('servers.testOkTitle', { v: res.version })}>
            <p class="mono" style="font-size:12px">${res.apiUrl} · ${res.durationMs} ms</p><//>`
        : html`<${Callout} kind="bad" title=${t('servers.testFailed')}>
            <p class="mono" style="font-size:12px;word-break:break-word">${res.error}</p>
            <p class="muted" style="margin-top:6px">${t('servers.testFailedHint')}</p><//>`}
      ${res.ok &&
      html`<div class="mini-stats">
          <div><b>${included.length}</b><span>${t('servers.willImport')}</span></div>
          <div><b>${duplicates.length + ignored.length}</b><span>${t('servers.notPublished')}</span></div>
          <div><b>${res.middlewares}</b><span>${t('nav.middlewares')}</span></div>
        </div>
        <dl class="kv"><dt>${t('servers.entryPoints')}</dt>
          <dd>${res.entryPoints.map((e) => `${e.name}${e.port ? ':' + e.port : ''}`).join(', ') || '—'}</dd></dl>

        <div class="list-title">${t('servers.willImport')} (${included.length})</div>
        ${included.length === 0
          ? html`<p class="faint" style="margin:0">${t('servers.nothingToImport')}</p>`
          : html`<div class="mw-list">${included.map(
              (r) => html`<div class="mw-item"><${Icon} name="check" class="ok" />
                <div class="grow"><span class="name">${r.name}</span><span class="note mono">${r.rule || (r.protocol === 'udp' ? 'UDP' : '')}</span></div>
                ${r.conflict === 'host' ? html`<${Badge} kind="warn" icon="alert" title=${r.conflictWith}>${t('servers.sharedHost')}<//>` : null}
                <${ProtoBadge} r=${r} />
              </div>
              ${r.conflict === 'host' ? html`<div class="mw-item" style="padding-top:0;border-top:0"><span style="width:16px"></span>
                <span class="note">${t('servers.sharedHostNote', { with: r.conflictWith })}</span></div>` : null}`,
            )}</div>`}

        ${duplicates.length > 0 &&
        html`<div class="list-title">${t('servers.duplicates')} (${duplicates.length})</div>
          <div class="mw-list">${duplicates.map(
            (r) => html`<div class="mw-item"><${Icon} name="x" class="bad" />
              <div class="grow"><span class="name">${r.name}</span><span class="note">${t('servers.duplicateOf', { with: r.conflictWith })}</span></div>
              <${Badge} kind="bad">${t('servers.duplicate')}<//>
            </div>`,
          )}</div>`}

        ${ignored.length > 0 &&
        html`<div class="list-title">${t('servers.ignored')} (${ignored.length})</div>
          <div class="mw-list">${ignored.map(
            (r) => html`<div class="mw-item" style="opacity:.75"><${Icon} name="x" class="no" />
              <div class="grow"><span class="name">${r.name}</span><span class="note mono">${r.rule || (r.protocol === 'udp' ? 'UDP' : '')}</span></div>
              <${Badge} kind=${r.reason === 'excluded' ? 'warn' : ''}>${t('servers.reason_' + r.reason, { d: r.detail })}<//>
            </div>`,
          )}</div>`}`}
    </div>
  <//>`;
}
