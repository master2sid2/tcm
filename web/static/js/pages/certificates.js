import { html, useState } from '/vendor/preact-htm.js';
import { api } from '/js/api.js';
import { t, fmtDate, relTime } from '/js/i18n.js';
import { PageHead, useApp } from '/js/ctx.js';
import { Icon, Button, Field, Modal, Panel, Badge, Empty, Callout, Seg, useAsync, Loading, ErrorBox, toast, confirmDialog, errorText, fieldErrors } from '/js/ui.js';

export function CertificatesPage() {
  const { can } = useApp();
  const { data, error, loading, reload } = useAsync(() => Promise.all([api.get('/ca'), api.get('/certs')]), []);
  const [setup, setSetup] = useState(false);
  const [ca, certs] = data || [];

  const remove = async (c) => {
    const unused = c.routes.length === 0;
    if (!(await confirmDialog(t(unused ? 'certs.deleteUnusedConfirm' : 'certs.deleteConfirm', { d: c.domains })))) return;
    try {
      await api.del('/certs/' + c.id);
      toast(t(unused ? 'certs.deletedUnused' : 'certs.deleted'));
    } catch (e) {
      toast(errorText(e), 'bad');
    }
    reload(true);
  };
  const unusedCount = certs?.filter((c) => c.routes.length === 0).length || 0;
  const purge = async () => {
    if (!(await confirmDialog(t('certs.purgeConfirm', { n: unusedCount })))) return;
    try {
      const res = await api.post('/certs/purge-unused');
      toast(t('certs.purged', { n: res.deleted }));
    } catch (e) {
      toast(errorText(e), 'bad');
    }
    reload(true);
  };
  const usage = ca?.usage;
  const caBusy = usage && (usage.routes.length > 0 || usage.defaultCertMode);
  const deleteCA = async () => {
    if (!(await confirmDialog(t('certs.deleteCaConfirm', { n: certs.length }), { title: t('certs.deleteCa'), okLabel: t('common.delete') }))) return;
    try {
      await api.del('/ca');
      toast(t('certs.caDeleted'));
    } catch (e) {
      toast(errorText(e), 'bad');
    }
    reload(true);
  };

  return html`<${PageHead} eyebrow=${t('certs.eyebrow')} title=${t('nav.certificates')}>
      ${ca?.configured && html`<a class="btn" href="/api/v1/ca/cert.pem" download="tcm-ca.pem"><${Icon} name="download" />${t('certs.downloadCa')}</a>`}
      ${can('admin') && html`<${Button} kind=${ca?.configured ? '' : 'primary'} icon="key" onClick=${() => setSetup(true)}>${ca?.configured ? t('certs.replaceCa') : t('certs.setupCa')}<//>`}
    <//>
    <div class="content">
      ${error ? html`<${ErrorBox} error=${error} onRetry=${reload} />` : null}
      ${loading && !data ? html`<${Loading} />` : null}
      ${data &&
      html`<div class="grid cols-2">
          <${Panel} class="corner" title=${t('certs.caTitle')}>
            ${ca.configured
              ? html`<dl class="kv">
                  <dt>${t('certs.subject')}</dt><dd>${ca.subject}</dd>
                  <dt>${t('certs.origin')}</dt><dd>${ca.imported ? t('certs.imported') : t('certs.generated')}</dd>
                  <dt>${t('certs.keyType')}</dt><dd>${ca.keyType}</dd>
                  <dt>${t('certs.validFrom')}</dt><dd>${fmtDate(ca.notBefore)}</dd>
                  <dt>${t('certs.validUntil')}</dt><dd>${fmtDate(ca.notAfter)}</dd>
                  <dt>SHA-256</dt><dd style="font-size:11px">${ca.fingerprint.match(/.{2}/g).join(':')}</dd>
                  <dt>${t('certs.usedBy')}</dt><dd><${CAUsage} usage=${usage} /></dd>
                </dl>
                ${can('admin') &&
                html`<div class="row" style="margin-top:14px;justify-content:flex-end">
                  ${caBusy ? html`<span class="faint" style="font-size:12px;flex:1">${t('certs.deleteCaBlocked')}</span>` : null}
                  <${Button} size="sm" kind="danger" icon="trash" disabled=${caBusy} title=${caBusy ? t('certs.deleteCaBlocked') : ''} onClick=${deleteCA}>${t('certs.deleteCa')}<//>
                </div>`}`
              : html`<${Empty} icon="shield" title=${t('certs.noCaTitle')} text=${t('certs.noCaText')} />`}
          <//>
          <${Panel} title=${t('certs.howTitle')}>
            <div class="stack" style="font-size:13px">
              <p style="margin:0">${t('certs.how1')}</p>
              <p style="margin:0">${t('certs.how2')}</p>
              <p style="margin:0">${t('certs.how4')}</p>
              <p style="margin:0" class="muted">${t('certs.how3')}</p>
            </div>
          <//>
        </div>
        <${Panel} title=${t('certs.issuedTitle')} bodyClass=""
          actions=${can('editor') && unusedCount > 0 && html`<${Button} size="sm" kind="danger" icon="trash" onClick=${purge}>${t('certs.purge', { n: unusedCount })}<//>`}>
          ${certs.length === 0
            ? html`<${Empty} icon="lock" title=${t('certs.noCerts')} text=${t('certs.noCertsText')} />`
            : html`<div class="table-wrap"><table class="table"><thead><tr>
                <th>${t('certs.domains')}</th><th>${t('certs.usedBy')}</th><th>${t('certs.validUntil')}</th><th>${t('certs.status')}</th><th class="w-0"></th></tr></thead>
                <tbody>${certs.map((c) => {
                  const days = (new Date(c.notAfter) - Date.now()) / 86400000;
                  const unused = c.routes.length === 0;
                  return html`<tr key=${c.id} class=${unused ? 'dim' : ''}>
                    <td class="mono">${c.domains.split(',').join(', ')}</td>
                    <td><${RouteLinks} routes=${c.routes} /></td>
                    <td>${fmtDate(c.notAfter)} <span class="faint">(${relTime(c.notAfter)})</span></td>
                    <td>${unused
                      ? html`<${Badge} kind="outline" title=${t('certs.unusedHint')}>${t('certs.unused')}<//>`
                      : html`<${Badge} kind=${days < 30 ? 'warn' : 'ok'}>${days < 30 ? t('certs.renewSoon') : t('certs.valid')}<//>`}</td>
                    <td>${can('editor') && (unused
                      ? html`<${Button} size="sm" kind="ghost" icon="trash" title=${t('common.delete')} aria-label=${t('common.delete')} onClick=${() => remove(c)} />`
                      : html`<${Button} size="sm" kind="ghost" icon="refresh" title=${t('certs.reissue')} aria-label=${t('certs.reissue')} onClick=${() => remove(c)} />`)}</td>
                  </tr>`;
                })}</tbody></table></div>`}
        <//>`}
    </div>
    ${setup && html`<${CASetup} replacing=${ca?.configured} onClose=${() => setSetup(false)} onDone=${() => { setSetup(false); reload(true); }} />`}`;
}

// RouteLinks lists routes as links to their settings.
function RouteLinks({ routes }) {
  if (!routes?.length) return html`<span class="faint">—</span>`;
  return html`<span class="chips">${routes.map((r) => html`<a class="chip-link mono" href=${'#/routes/' + r.id}>${r.name}</a>`)}</span>`;
}

// CAUsage tells what relies on the CA: routes and the default certificate mode.
function CAUsage({ usage }) {
  if (!usage) return '—';
  if (!usage.routes.length && !usage.defaultCertMode) return html`<span class="faint">${t('certs.caUnused')}</span>`;
  return html`<div class="stack" style="gap:4px">
    ${usage.routes.length > 0 && html`<${RouteLinks} routes=${usage.routes} />`}
    ${usage.defaultCertMode && html`<a href="#/settings">${t('certs.caDefaultMode')}</a>`}
  </div>`;
}

function CASetup({ replacing, onClose, onDone }) {
  const [mode, setMode] = useState('generate');
  const [f, setF] = useState({ commonName: 'TCM Private CA', years: 10, certPem: '', keyPem: '' });
  const [err, setErr] = useState(null);
  const [busy, setBusy] = useState(false);
  const fe = fieldErrors(err);
  const submit = async () => {
    if (replacing && !(await confirmDialog(t('certs.replaceConfirm')))) return;
    setBusy(true);
    setErr(null);
    try {
      if (mode === 'generate') await api.post('/ca/generate', { commonName: f.commonName, years: Number(f.years) });
      else await api.post('/ca/import', { certPem: f.certPem, keyPem: f.keyPem });
      toast(t('certs.caReady'));
      onDone();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  const readFile = (k) => (e) => {
    const file = e.currentTarget.files?.[0];
    if (file) file.text().then((txt) => setF((x) => ({ ...x, [k]: txt })));
  };
  return html`<${Modal} title=${t('certs.setupTitle')} onClose=${onClose}
    footer=${html`<${Button} onClick=${onClose}>${t('common.cancel')}<//><${Button} kind="primary" loading=${busy} onClick=${submit}>${mode === 'generate' ? t('certs.generate') : t('certs.import')}<//>`}>
    <div class="form">
      <${Seg} value=${mode} onChange=${setMode} options=${[{ value: 'generate', label: t('certs.modeGenerate') }, { value: 'import', label: t('certs.modeImport') }]} />
      ${replacing ? html`<${Callout} kind="warn"><p>${t('certs.replaceWarn')}</p><//>` : null}
      ${err && err.code !== 'validation' ? html`<${Callout} kind="bad"><p>${errorText(err)}</p><//>` : null}
      ${mode === 'generate'
        ? html`<div class="form-row">
            <${Field} label=${t('certs.commonName')}><input class="input" value=${f.commonName} onInput=${(e) => setF({ ...f, commonName: e.currentTarget.value })} /><//>
            <${Field} label=${t('certs.years')}><input class="input mono" type="number" min="1" max="30" value=${f.years} onInput=${(e) => setF({ ...f, years: e.currentTarget.value })} /><//>
          </div>`
        : html`<${Field} label=${t('certs.caCert')} error=${fe.certPem}>
              <textarea class="textarea" spellcheck="false" placeholder="-----BEGIN CERTIFICATE-----" value=${f.certPem} onInput=${(e) => setF({ ...f, certPem: e.currentTarget.value })}></textarea>
              <input type="file" accept=".pem,.crt,.cer" onChange=${readFile('certPem')} />
            <//>
            <${Field} label=${t('certs.caKey')} help=${t('certs.caKeyHelp')}>
              <textarea class="textarea" spellcheck="false" placeholder="-----BEGIN PRIVATE KEY-----" value=${f.keyPem} onInput=${(e) => setF({ ...f, keyPem: e.currentTarget.value })}></textarea>
              <input type="file" accept=".pem,.key" onChange=${readFile('keyPem')} />
            <//>`}
    </div>
  <//>`;
}
