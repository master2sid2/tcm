import { html, useState } from '/vendor/preact-htm.js';
import { api } from '/js/api.js';
import { t } from '/js/i18n.js';
import { PageHead, useApp } from '/js/ctx.js';
import { Button, Field, Modal, Panel, Badge, Empty, Callout, useAsync, Loading, ErrorBox, toast, confirmDialog, errorText, fieldErrors, CodeBlock } from '/js/ui.js';

// Starter configurations for common middleware types (Traefik v3 names).
const TEMPLATES = {
  headers: { stsSeconds: 31536000, stsIncludeSubdomains: true, contentTypeNosniff: true, browserXssFilter: true, referrerPolicy: 'strict-origin-when-cross-origin', customFrameOptionsValue: 'SAMEORIGIN' },
  basicAuth: { users: ['admin:$apr1$replace$withHtpasswdHash'], realm: 'Restricted' },
  ipAllowList: { sourceRange: ['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16'] },
  rateLimit: { average: 100, burst: 50 },
  inFlightReq: { amount: 20 },
  compress: {},
  redirectScheme: { scheme: 'https', permanent: true },
  redirectRegex: { regex: '^https://www\\.(.*)', replacement: 'https://${1}', permanent: true },
  forwardAuth: { address: 'http://auth.internal:9091/api/verify', trustForwardHeader: true, authResponseHeaders: ['Remote-User', 'Remote-Groups'] },
  retry: { attempts: 3, initialInterval: '100ms' },
  buffering: { maxRequestBodyBytes: 10485760 },
  chain: { middlewares: [] },
  stripPrefix: { prefixes: ['/api'] },
  circuitBreaker: { expression: 'NetworkErrorRatio() > 0.30' },
  plugin: { pluginName: {} },
};

export function MiddlewaresPage() {
  const { can } = useApp();
  const { data, error, loading, reload } = useAsync(() => Promise.all([api.get('/middlewares'), api.get('/servers')]), []);
  const [edit, setEdit] = useState(null);
  const [view, setView] = useState(null);
  const [mws, servers] = data || [];

  const remove = async (m) => {
    if (!(await confirmDialog(t('mw.deleteConfirm', { name: m.name })))) return;
    try {
      await api.del('/middlewares/' + m.id);
      toast(t('mw.deleted'));
      reload(true);
    } catch (e) {
      toast(errorText(e), 'bad');
    }
  };
  const clone = (d) => {
    const short = d.name.split('@')[0].replace(/[^A-Za-z0-9_-]+/g, '-');
    setEdit({ name: short, type: d.type, config: d.config, description: t('mw.clonedFrom', { name: d.name }) });
  };
  const grouped = (servers || []).map((s) => ({ server: s, items: (mws?.discovered || []).filter((d) => d.serverId === s.id) })).filter((g) => g.items.length);

  return html`<${PageHead} eyebrow=${t('mw.eyebrow')} title=${t('nav.middlewares')}>
      ${can('editor') && html`<${Button} kind="primary" icon="plus" onClick=${() => setEdit({ name: '', type: 'headers', config: TEMPLATES.headers, description: '' })}>${t('mw.add')}<//>`}
    <//>
    <div class="content">
      ${error ? html`<${ErrorBox} error=${error} onRetry=${reload} />` : null}
      ${loading && !data ? html`<${Loading} />` : null}
      ${data &&
      html`<${Callout} kind="info"><p>${t('mw.intro')}</p><//>
        <${Panel} title=${t('mw.lbTitle')} bodyClass="">
          ${mws.custom.length === 0
            ? html`<${Empty} icon="layers" title=${t('mw.emptyTitle')} text=${t('mw.emptyText')} />`
            : html`<div class="table-wrap"><table class="table"><thead><tr>
                <th>${t('mw.name')}</th><th>${t('mw.type')}</th><th>${t('mw.reference')}</th><th>${t('mw.description')}</th><th class="w-0"></th></tr></thead>
                <tbody>${mws.custom.map(
                  (m) => html`<tr key=${m.id}>
                    <td class="mono">${m.name}</td>
                    <td><${Badge} kind="flow">${m.type}<//></td>
                    <td class="mono faint" style="font-size:12px">${m.name}</td>
                    <td class="muted">${m.description}</td>
                    <td><div class="row" style="flex-wrap:nowrap;gap:4px">
                      ${can('editor')
                        ? html`<${Button} size="sm" kind="ghost" icon="edit" aria-label=${t('common.edit')} onClick=${() => setEdit(m)} />
                          <${Button} size="sm" kind="ghost" icon="trash" aria-label=${t('common.delete')} onClick=${() => remove(m)} />`
                        : html`<${Button} size="sm" kind="ghost" icon="code" aria-label=${t('common.view')} onClick=${() => setView(m)} />`}
                    </div></td>
                  </tr>`,
                )}</tbody></table></div>`}
        <//>

        <${Panel} title=${t('mw.discoveredTitle')} bodyClass="">
          ${grouped.length === 0
            ? html`<${Empty} icon="server" title=${t('mw.noDiscovered')} text=${t('mw.noDiscoveredText')} />`
            : html`<div class="table-wrap"><table class="table"><thead><tr>
                <th>${t('mw.server')}</th><th>${t('mw.name')}</th><th>${t('mw.type')}</th><th class="w-0"></th></tr></thead>
                <tbody>${grouped.flatMap((g) =>
                  g.items.map(
                    (d) => html`<tr key=${g.server.id + d.name}>
                      <td class="mono" style="font-size:12px">${g.server.name}</td>
                      <td class="mono">${d.name}</td>
                      <td><${Badge}>${d.type}<//></td>
                      <td><div class="row" style="flex-wrap:nowrap;gap:4px">
                        <${Button} size="sm" kind="ghost" icon="code" aria-label=${t('common.view')} onClick=${() => setView(d)} />
                        ${can('editor') && html`<${Button} size="sm" icon="copy" onClick=${() => clone(d)}>${t('mw.clone')}<//>`}
                      </div></td>
                    </tr>`,
                  ),
                )}</tbody></table></div>`}
        <//>`}
    </div>
    ${edit && html`<${MwForm} initial=${edit} onClose=${() => setEdit(null)} onSaved=${() => { setEdit(null); reload(true); }} />`}
    ${view && html`<${Modal} title=${view.name} onClose=${() => setView(null)}><${CodeBlock} lang="json" text=${JSON.stringify({ [view.type]: view.config }, null, 2)} /><//>`}`;
}

function MwForm({ initial, onClose, onSaved }) {
  const [f, setF] = useState({ ...initial, json: JSON.stringify(initial.config ?? {}, null, 2) });
  const [jsonErr, setJsonErr] = useState('');
  const [err, setErr] = useState(null);
  const [busy, setBusy] = useState(false);
  const fe = fieldErrors(err);
  const isNew = !initial.id;
  const knownType = Object.prototype.hasOwnProperty.call(TEMPLATES, f.type);

  const pickType = (type) => {
    const untouched = f.json.trim() === JSON.stringify(TEMPLATES[f.type] ?? {}, null, 2) || f.json.trim() === '{}' || !f.json.trim();
    setF({ ...f, type, json: untouched && TEMPLATES[type] ? JSON.stringify(TEMPLATES[type], null, 2) : f.json });
  };
  const save = async () => {
    let config;
    try {
      config = JSON.parse(f.json || '{}');
      if (typeof config !== 'object' || Array.isArray(config) || config === null) throw new Error(t('mw.jsonObject'));
    } catch (e) {
      setJsonErr(e.message);
      return;
    }
    setJsonErr('');
    setBusy(true);
    setErr(null);
    const body = { name: f.name, type: f.type, config, description: f.description };
    try {
      if (isNew) await api.post('/middlewares', body);
      else await api.put('/middlewares/' + f.id, body);
      toast(t('common.saved'));
      onSaved();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };

  return html`<${Modal} title=${isNew ? t('mw.addTitle') : t('mw.editTitle', { name: initial.name })} onClose=${onClose}
    footer=${html`<${Button} onClick=${onClose}>${t('common.cancel')}<//><${Button} kind="primary" loading=${busy} onClick=${save}>${t('common.save')}<//>`}>
    <div class="form">
      ${err && err.code !== 'validation' ? html`<${Callout} kind="bad"><p>${errorText(err)}</p><//>` : null}
      <div class="form-row">
        <${Field} label=${t('mw.name')} error=${fe.name} help=${t('mw.nameHelp')}><input class="input mono" value=${f.name} onInput=${(e) => setF({ ...f, name: e.currentTarget.value })} placeholder="secure-headers" /><//>
        <${Field} label=${t('mw.type')} error=${fe.type}>
          <select class="select" value=${knownType ? f.type : '__custom'} onChange=${(e) => pickType(e.currentTarget.value === '__custom' ? '' : e.currentTarget.value)}>
            ${Object.keys(TEMPLATES).map((k) => html`<option value=${k}>${k}</option>`)}
            <option value="__custom">${t('mw.otherType')}</option>
          </select>
        <//>
      </div>
      ${!knownType && html`<${Field} label=${t('mw.customType')} help=${t('mw.customTypeHelp')}><input class="input mono" value=${f.type} onInput=${(e) => setF({ ...f, type: e.currentTarget.value })} placeholder="contentType" /><//>`}
      <${Field} label=${t('mw.description')}><input class="input" value=${f.description} onInput=${(e) => setF({ ...f, description: e.currentTarget.value })} /><//>
      <${Field} label=${t('mw.config', { type: f.type || '…' })} error=${jsonErr} help=${t('mw.configHelp')}>
        <textarea class=${'textarea' + (jsonErr ? ' invalid' : '')} style="min-height:240px" spellcheck="false" value=${f.json} onInput=${(e) => setF({ ...f, json: e.currentTarget.value })}></textarea>
      <//>
    </div>
  <//>`;
}
