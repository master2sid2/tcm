import { html, useState, useEffect } from '/vendor/preact-htm.js';
import { api } from '/js/api.js';
import { t } from '/js/i18n.js';
import { PageHead, useApp } from '/js/ctx.js';
import { Button, Field, Switch, Seg, Tags, Panel, Callout, Badge, CodeBlock, useAsync, Loading, ErrorBox, toast, confirmDialog, errorText, fieldErrors, copyText, fmtInterval } from '/js/ui.js';

export function SettingsPage() {
  const { data, error, loading, reload } = useAsync(() => Promise.all([api.get('/settings'), api.get('/middlewares'), api.get('/system')]), []);
  return html`<${PageHead} eyebrow=${t('settings.eyebrow')} title=${t('nav.settings')} />
    <div class="content">
      ${error ? html`<${ErrorBox} error=${error} onRetry=${reload} />` : null}
      ${loading && !data ? html`<${Loading} />` : null}
      ${data && html`<${SettingsForm} meta=${data[0]} mws=${data[1]} sys=${data[2]} reload=${reload} />`}
    </div>`;
}

function SettingsForm({ meta, mws, sys, reload }) {
  const { can } = useApp();
  const admin = can('admin');
  const [f, setF] = useState(meta.settings);
  const [err, setErr] = useState(null);
  const [busy, setBusy] = useState(false);
  const [mapRows, setMapRows] = useState(Object.entries(meta.settings.resolverMap || {}));
  useEffect(() => setF(meta.settings), [meta]);
  const fe = fieldErrors(err);
  const set = (k, v) => setF((x) => ({ ...x, [k]: v }));
  const st = meta.static;
  const detectedEPs = (st?.entryPoints || []).map((e) => e.name);
  const detectedRes = st?.resolvers || [];
  const allRes = [...new Set([...f.resolvers, ...detectedRes])].sort();

  const save = async () => {
    setBusy(true);
    setErr(null);
    try {
      const resolverMap = Object.fromEntries(mapRows.filter(([a, b]) => a.trim() && b.trim()));
      await api.put('/settings', { ...f, resolverMap, pollInterval: Number(f.pollInterval) || 0 });
      toast(t('common.saved'));
      reload(true);
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };

  return html`
    ${admin
      ? html`<div class="row" style="justify-content:flex-end;margin-bottom:-8px"><${Button} kind="primary" icon="check" loading=${busy} onClick=${save}>${t('common.saveChanges')}<//></div>`
      : html`<${Callout} kind="info"><p>${t('settings.readOnly')}</p><//>`}
    ${err && err.code !== 'validation' ? html`<${Callout} kind="bad"><p>${errorText(err)}</p><//>` : null}

    <${ProviderPanel} meta=${meta} admin=${admin} reload=${reload} />

    <div class="grid cols-2">
      <${Panel} title=${t('settings.entryPoints')}>
        <div class="form">
          <${Field} label=${t('settings.httpEp')} error=${fe.httpEntryPoint}><input class="input mono" value=${f.httpEntryPoint} disabled=${!admin} onInput=${(e) => set('httpEntryPoint', e.currentTarget.value)} /><//>
          <${Field} label=${t('settings.httpsEp')} error=${fe.httpsEntryPoint}><input class="input mono" value=${f.httpsEntryPoint} disabled=${!admin} onInput=${(e) => set('httpsEntryPoint', e.currentTarget.value)} /><//>
          ${detectedEPs.length > 0 && html`<div class="faint" style="font-size:12px">${t('settings.detected')}: ${st.entryPoints.map((e) => `${e.name} (${e.address}${e.redirect ? ' → ' + e.redirect : ''})`).join(', ')}</div>`}
          ${st?.entryPoints?.some((e) => e.redirect) ? html`<${Callout} kind="info"><p>${t('settings.epRedirectNote')}</p><//>` : null}
        </div>
      <//>

      <${Panel} title=${t('settings.staticTitle')}>
        ${!st
          ? html`<${Callout} kind="info"><p>${t('settings.staticNone')}</p><//>`
          : html`<dl class="kv">
              <dt>${t('settings.path')}</dt><dd>${st.path}</dd>
              <dt>${t('settings.resolvers')}</dt><dd>${st.resolvers.join(', ') || '—'}</dd>
              <dt>${t('settings.entryPoints')}</dt><dd>${detectedEPs.join(', ') || '—'}</dd>
              <dt>${t('settings.httpProvider')}</dt><dd>${st.httpProvider ? html`<${Badge} kind="ok">${t('common.yes')}<//>` : html`<${Badge} kind="warn">${t('common.no')}<//>`}</dd>
            </dl>
            ${st.error ? html`<div style="margin-top:12px"><${Callout} kind="bad"><p class="mono" style="font-size:12px">${st.error}</p><//></div>` : null}`}
      <//>
    </div>

    <${Panel} title=${t('settings.discovery')}>
      <div class="form">
        <p class="muted" style="margin:0">${t('settings.discoveryIntro')}</p>
        <div class="form-row">
          <${Field} label=${t('settings.pollInterval')} error=${fe.pollInterval}
            help=${t('settings.pollIntervalHelp', { d: fmtInterval(sys.defaultPollInterval) })}>
            <input class="input mono" type="number" min="0" max="86400" value=${f.pollInterval || ''} disabled=${!admin}
              placeholder=${String(sys.defaultPollInterval)} onInput=${(e) => set('pollInterval', e.currentTarget.value)} />
          <//>
          <${Field} label=${t('settings.pollTimeout')} help=${t('settings.pollTimeoutHelp')}>
            <input class="input mono" readonly value=${fmtInterval(sys.pollTimeout)} />
          <//>
        </div>
        <${Field} label=${t('settings.missingAction')} help=${t('settings.missingActionHelp')} error=${fe.missingAction}>
          <${Seg} value=${f.missingAction || 'keep'} disabled=${!admin} onChange=${(v) => set('missingAction', v)} options=${[
            { value: 'keep', label: t('settings.missing_keep') }, { value: 'disable', label: t('settings.missing_disable') }, { value: 'delete', label: t('settings.missing_delete') }]} />
        <//>
        <p class="faint" style="margin:0;font-size:12.5px">${t('settings.missingHint_' + (f.missingAction || 'keep'))}</p>
        ${f.missingAction === 'delete' ? html`<${Callout} kind="warn"><p>${t('settings.missingDeleteWarn')}</p><//>` : null}
      </div>
    <//>

    <${Panel} title=${t('settings.certificates')}>
      <div class="form">
        <${ResolversInfo} meta=${meta} names=${allRes} />
        <${Field} label=${t('settings.resolvers')} help=${t('settings.resolversHelp')}>
          <${Tags} value=${f.resolvers} disabled=${!admin} onChange=${(v) => set('resolvers', v)} placeholder="letsencrypt" suggestions=${detectedRes} />
        <//>
        <div class="form-row">
          <${Field} label=${t('settings.defaultCertMode')} help=${t('settings.defaultCertModeHelp')} error=${fe.defaultCertMode}>
            <${Seg} value=${f.defaultCertMode} disabled=${!admin} onChange=${(v) => set('defaultCertMode', v)} options=${[
              { value: 'none', label: t('settings.certNone') }, { value: 'resolver', label: t('settings.certResolver') }, { value: 'ca', label: t('settings.certCA') }]} />
          <//>
          <${Field} label=${t('settings.defaultResolver')} help=${t('settings.defaultResolverHelp')} error=${fe.defaultResolver}>
            <select class="select" value=${f.defaultResolver} disabled=${!admin} onChange=${(e) => set('defaultResolver', e.currentTarget.value)}>
              <option value="">—</option>${allRes.map((r) => html`<option value=${r}>${r}</option>`)}
            </select>
          <//>
        </div>
        <${Field} label=${t('settings.resolverMap')} help=${t('settings.resolverMapHelp')}>
          <div class="stack" style="gap:6px">
            ${mapRows.map(
              ([a, b], i) => html`<div class="row" style="flex-wrap:nowrap">
                <input class="input mono" placeholder=${t('settings.appResolver')} value=${a} disabled=${!admin} onInput=${(e) => setMapRows(mapRows.map((r, j) => (j === i ? [e.currentTarget.value, r[1]] : r)))} />
                <span class="faint">→</span>
                <select class="select" value=${b} disabled=${!admin} onChange=${(e) => setMapRows(mapRows.map((r, j) => (j === i ? [r[0], e.currentTarget.value] : r)))}>
                  <option value="">—</option>${allRes.map((r) => html`<option value=${r}>${r}</option>`)}
                </select>
                ${admin && html`<${Button} kind="ghost" icon="x" aria-label=${t('common.remove')} onClick=${() => setMapRows(mapRows.filter((_, j) => j !== i))} />`}
              </div>`,
            )}
            ${admin && html`<div><${Button} size="sm" icon="plus" onClick=${() => setMapRows([...mapRows, ['', '']])}>${t('settings.addMapping')}<//></div>`}
          </div>
        <//>
      </div>
    <//>

    <${Panel} title=${t('settings.behaviour')}>
      <div class="form">
        <div class="grid cols-2">
          <${Switch} checked=${f.redirectDefault} disabled=${!admin} onChange=${(v) => set('redirectDefault', v)} label=${t('settings.redirectDefault')} hint=${t('settings.redirectDefaultHint')} />
          <${Switch} checked=${f.redirectPermanent} disabled=${!admin} onChange=${(v) => set('redirectPermanent', v)} label=${t('settings.redirectPermanent')} hint=${t('settings.redirectPermanentHint')} />
          <${Switch} checked=${f.plainRoutesTls} disabled=${!admin} onChange=${(v) => set('plainRoutesTls', v)} label=${t('settings.plainTls')} hint=${t('settings.plainTlsHint')} />
          <${Switch} checked=${f.copyMiddlewares} disabled=${!admin} onChange=${(v) => set('copyMiddlewares', v)} label=${t('settings.copyMw')} hint=${t('settings.copyMwHint')} />
        </div>
        <div class="form-row">
          <${Field} label=${t('settings.globalMw')} help=${t('settings.globalMwHelp')}>
            <${Tags} value=${f.globalMiddlewares} disabled=${!admin} onChange=${(v) => set('globalMiddlewares', v)} placeholder="secure-headers" suggestions=${mws.custom.map((m) => m.name)} />
          <//>
          <${Field} label=${t('settings.prefix')} help=${t('settings.prefixHelp')} error=${fe.routerPrefix}>
            <input class="input mono" value=${f.routerPrefix} disabled=${!admin} onInput=${(e) => set('routerPrefix', e.currentTarget.value)} placeholder="tcm-" />
          <//>
        </div>
      </div>
    <//>

    <${SystemPanel} sys=${sys} />`;
}

const RESOLVER_EXAMPLE = `# LB Traefik static configuration (traefik.yml)
certificatesResolvers:
  letsencrypt:                    # the resolver name used by TCM
    acme:
      email: admin@example.com
      storage: /letsencrypt/acme.json
      httpChallenge:
        entryPoint: web           # port 80 must reach the LB from the Internet
  letsencrypt-dns:                # DNS-01: wildcards, hosts not reachable from outside
    acme:
      email: admin@example.com
      storage: /letsencrypt/acme-dns.json
      dnsChallenge:
        provider: cloudflare      # API credentials go into the LB environment,
                                  # e.g. CF_DNS_API_TOKEN`;

// ResolversInfo explains where certificate resolvers come from and lists the known ones with their use.
function ResolversInfo({ meta, names }) {
  const details = Object.fromEntries((meta.static?.resolverInfo || []).map((r) => [r.name, r]));
  const usage = meta.resolverUsage || {};
  const challenge = (r) => {
    if (!r) return html`<span class="faint">${t('settings.resNotDetected')}</span>`;
    const parts = {
      http: t('settings.resHttp', { ep: r.entryPoint || '?' }),
      tls: t('settings.resTls'),
      dns: t('settings.resDns', { p: r.dnsProvider || '?' }),
    };
    return html`${parts[r.challenge] || html`<span class="faint">${t('settings.resNoChallenge')}</span>`}
      ${r.caServer && /staging/i.test(r.caServer) ? html` <${Badge} kind="warn">staging<//>` : null}`;
  };
  return html`<div class="stack" style="gap:10px">
    <${Callout} kind="info" title=${t('settings.resHowTitle')}>
      <p>${t('settings.resHow1')}</p>
      <p style="margin-top:6px">${t('settings.resHow2')}</p>
      <p style="margin-top:6px">${t('settings.resHow3')}</p>
    <//>
    ${names.length > 0 &&
    html`<div class="table-wrap"><table class="table">
      <thead><tr><th>${t('settings.resName')}</th><th>${t('settings.resChallenge')}</th><th>${t('settings.resEmail')}</th><th class="w-0">${t('settings.resRoutes')}</th></tr></thead>
      <tbody>${names.map((n) => {
        const r = details[n];
        return html`<tr key=${n}>
          <td class="mono">${n}</td>
          <td>${challenge(r)}</td>
          <td class="mono" style="font-size:12px">${r?.email || '—'}</td>
          <td class="mono">${usage[n] ? html`<a href=${'#/routes?q=' + encodeURIComponent(n)}>${usage[n]}</a>` : html`<span class="faint">0</span>`}</td>
        </tr>`;
      })}</tbody>
    </table></div>`}
    ${Object.keys(usage).filter((n) => !names.includes(n)).map((n) => html`<${Callout} kind="warn"><p>${t('settings.resUndeclared', { n, c: usage[n] })}</p><//>`)}
    <details class="disclosure"><summary>${t('settings.resExample')}</summary>
      <${CodeBlock} lang="yaml" text=${RESOLVER_EXAMPLE} />
    </details>
  </div>`;
}

function ProviderPanel({ meta, admin, reload }) {
  const [show, setShow] = useState(false);
  const base = meta.baseUrl || location.origin;
  const endpoint = base + meta.providerPath;
  const token = meta.providerToken;
  const shown = token ? (show ? token : '•'.repeat(24)) : t('settings.tokenAdminOnly');
  const snippet = `# LB Traefik static configuration (traefik.yml)
providers:
  http:
    endpoint: "${endpoint}"
    pollInterval: "5s"
    headers:
      X-TCM-Token: "${token || '<provider token>'}"
    # Traefik versions without "headers" support:
    # endpoint: "${endpoint}?token=${token || '<provider token>'}"`;

  const rotate = async () => {
    if (!(await confirmDialog(t('settings.rotateConfirm')))) return;
    await api.post('/settings/provider-token');
    toast(t('settings.rotated'));
    reload(true);
  };
  return html`<${Panel} class="corner" title=${t('settings.provider')}>
    <div class="form">
      <p class="muted" style="margin:0">${t('settings.providerIntro')}</p>
      <div class="form-row">
        <${Field} label=${t('settings.endpoint')}><div class="row" style="flex-wrap:nowrap"><input class="input mono" readonly value=${endpoint} /><${Button} icon="copy" aria-label=${t('common.copy')} onClick=${() => copyText(endpoint)} /></div><//>
        <${Field} label=${t('settings.token')}>
          <div class="row" style="flex-wrap:nowrap">
            <input class="input mono" readonly value=${shown} />
            ${token && html`<${Button} onClick=${() => setShow(!show)}>${show ? t('common.hide') : t('common.show')}<//>`}
            ${token && html`<${Button} icon="copy" aria-label=${t('common.copy')} onClick=${() => copyText(token)} />`}
            ${admin && !meta.providerTokenFixed && html`<${Button} kind="danger" icon="refresh" onClick=${rotate}>${t('settings.rotate')}<//>`}
          </div>
        <//>
      </div>
      ${token && html`<${CodeBlock} lang="yaml" text=${snippet} />`}
    </div>
  <//>`;
}

function SystemPanel({ sys }) {
  const log = (l) => `${l.output}${l.output === 'file' || l.output === 'combined' ? ' → ' + l.file : ''} (${l.format}${l.level ? ', ' + l.level : ''})`;
  return html`<${Panel} title=${t('settings.system')}>
    <div class="grid cols-2">
      <div class="stack">
        <p class="muted" style="margin:0">${t('settings.stateIntro')}</p>
        <ul class="muted" style="margin:0;padding-left:18px;font-size:13px;display:flex;flex-direction:column;gap:4px">
          <li>${t('settings.state1')}</li>
          <li>${t('settings.state2')}</li>
          <li>${t('settings.state3')}</li>
          <li>${t('settings.state4')}</li>
        </ul>
        <p class="faint" style="margin:0;font-size:12.5px">${t('settings.envHint')}</p>
      </div>
      <dl class="kv">
        <dt>${t('settings.version')}</dt><dd>${sys.version}</dd>
        <dt>${t('settings.database')}</dt><dd>${sys.dbPath}</dd>
        <dt>${t('settings.dataDir')}</dt><dd>${sys.dataDir}</dd>
        <dt>TCM_POLL_INTERVAL</dt><dd>${fmtInterval(sys.defaultPollInterval)}</dd>
        <dt>TCM_POLL_TIMEOUT</dt><dd>${fmtInterval(sys.pollTimeout)}</dd>
        <dt>${t('settings.staticTitle')}</dt><dd>${sys.staticConfig || '—'}</dd>
        <dt>${t('settings.appLog')}</dt><dd>${log(sys.appLog)}</dd>
        <dt>${t('settings.accessLog')}</dt><dd>${log(sys.accessLog)}</dd>
        <dt>${t('settings.session')}</dt><dd>${sys.sessionTtlHours}h${sys.secureCookies ? ' · Secure' : ''}</dd>
      </dl>
    </div>
  <//>`;
}
