import { html } from '/vendor/preact-htm.js';
import { api } from '/js/api.js';
import { t, relTime } from '/js/i18n.js';
import { PageHead, useApp } from '/js/ctx.js';
import { Button, Panel, Callout, Badge, Icon, useAsync, Loading, ErrorBox, toast } from '/js/ui.js';

function Stat({ label, value, total, hint, kind = '' }) {
  const pct = total ? Math.round((value / total) * 100) : 0;
  return html`<div class=${'panel stat ' + kind}>
    <div class="label">${label}</div>
    <div class="value">${value}${total != null ? html`<small> / ${total}</small>` : null}</div>
    ${hint ? html`<div class="hint">${hint}</div>` : null}
    ${total != null ? html`<div class="bar"><i style=${{ width: pct + '%' }}></i></div>` : null}
  </div>`;
}

/** SVG topology: Internet → LB → app servers (+ manual routes). */
function Topology({ data }) {
  const servers = data.servers;
  const nodes = [...servers.map((s) => ({ ...s, kind: 'server' }))];
  if (data.manual > 0) nodes.push({ id: 'manual', name: t('overview.manualRoutes'), kind: 'manual', published: data.manual, enabled: true });
  const rowH = 64;
  const h = Math.max(150, nodes.length * rowH + 40);
  const lbY = h / 2;
  const W = 920;
  const lbX = 330;
  const srvX = 640;

  const state = (n) => {
    if (n.kind === 'manual') return 'live';
    if (!n.enabled) return 'off';
    if (n.lastError) return 'dead';
    return n.published > 0 ? 'live' : 'off';
  };
  const led = (n) => ({ live: 'var(--ok)', dead: 'var(--bad)', off: 'var(--text-faint)' })[state(n)];

  return html`<svg class="topo" viewBox=${`0 0 ${W} ${h}`} role="img" aria-label=${t('overview.topology')}>
    <path class="wire live" d=${`M 150 ${lbY} L ${lbX} ${lbY}`} />
    ${nodes.map((n, i) => {
      const y = 20 + i * rowH + rowH / 2;
      return html`<path class=${'wire ' + state(n)} d=${`M ${lbX + 120} ${lbY} C ${lbX + 220} ${lbY}, ${srvX - 100} ${y}, ${srvX} ${y}`} style=${{ animationDelay: `${-i * 0.15}s` }} />
        <text class="edge-label" x=${srvX - 14} y=${y - 6} text-anchor="end">${n.published}</text>`;
    })}
    <g class="node"><rect x="20" y=${lbY - 24} width="130" height="48" rx="6" />
      <text x="40" y=${lbY - 2}>${t('overview.internet')}</text><text class="sub" x="40" y=${lbY + 14}>:80 / :443</text></g>
    <g class="node lb"><rect x=${lbX} y=${lbY - 32} width="120" height="64" rx="6" />
      <text x=${lbX + 16} y=${lbY - 6} style="fill:var(--signal)">LB TRAEFIK</text>
      <text class="sub" x=${lbX + 16} y=${lbY + 12}>${t('overview.routersCount', { n: data.routers })}</text>
      <circle class="led" cx=${lbX + 104} cy=${lbY - 18} r="4" fill=${data.provider ? 'var(--ok)' : 'var(--warn)'} /></g>
    ${nodes.map((n, i) => {
      const y = 20 + i * rowH + rowH / 2;
      const body = html`<g class="node"><rect x=${srvX} y=${y - 24} width="260" height="48" rx="6" />
        <circle class="led" cx=${srvX + 16} cy=${y} r="4" fill=${led(n)} />
        <text x=${srvX + 30} y=${y - 3}>${n.name}</text>
        <text class="sub" x=${srvX + 30} y=${y + 13}>${n.kind === 'manual' ? t('overview.directUpstreams') : n.lastError ? t('overview.unreachable') : (n.version ? 'traefik ' + n.version : '') + ' · ' + t('overview.publishedOf', { a: n.published, b: n.routes })}</text></g>`;
      // Both kinds of node open the route list filtered to that source.
      return html`<a href=${n.kind === 'server' ? `#/routes?server=${n.id}` : '#/routes?source=manual'}>${body}</a>`;
    })}
  </svg>`;
}

export function OverviewPage() {
  const { can } = useApp();
  const { data, error, loading, reload } = useAsync(() => api.get('/overview'), [], 10000);

  const syncAll = async () => {
    await api.post('/sync');
    toast(t('overview.syncStarted'));
    setTimeout(() => reload(true), 2000);
  };

  return html`<${PageHead} eyebrow=${t('overview.eyebrow')} title=${t('nav.overview')}>
      ${can('editor') && html`<${Button} icon="refresh" onClick=${syncAll}>${t('overview.syncAll')}<//>`}
    <//>
    <div class="content">
      ${error ? html`<${ErrorBox} error=${error} onRetry=${reload} />` : null}
      ${loading && !data ? html`<${Loading} />` : null}
      ${data && html`<${Body} data=${data} />`}
    </div>`;
}

function Body({ data }) {
  const ok = data.servers.filter((s) => s.enabled && !s.lastError && s.lastOkAt).length;
  const enabled = data.servers.filter((s) => s.enabled).length;
  const warns = data.warnings.filter((w) => w.severity === 'warn');
  return html`
    <div class="grid cols-4">
      <${Stat} label=${t('overview.published')} value=${data.published} total=${data.routes} hint=${t('overview.publishedHint', { d: data.disabled, m: data.missing })} />
      <${Stat} kind="ok" label=${t('overview.serversOnline')} value=${ok} total=${enabled} hint=${t('overview.serversHint', { n: data.servers.length })} />
      <${Stat} kind="flow" label=${t('overview.tlsRoutes')} value=${data.tls} total=${data.published} hint=${t('overview.tlsHint', { n: data.certs })} />
      <${Stat} kind=${warns.length ? 'bad' : ''} label=${t('overview.warnings')} value=${warns.length} hint=${t('overview.warningsHint', { n: data.warnings.length - warns.length })} />
    </div>

    <${Panel} class="corner" title=${t('overview.topology')} actions=${html`<${ProviderBadge} provider=${data.provider} />`}>
      ${data.servers.length === 0 && data.manual === 0
        ? html`<${Callout} kind="info" title=${t('overview.emptyTitle')}><p>${t('overview.emptyText')}</p>
            <div style="margin-top:10px"><a class="btn sm" href="#/servers"><${Icon} name="plus" />${t('servers.add')}</a></div><//>`
        : html`<${Topology} data=${data} />`}
    <//>

    <div class="grid cols-2">
      <${Panel} title=${t('overview.provider')}>
        ${data.provider
          ? html`<dl class="kv">
              <dt>${t('overview.lastPull')}</dt><dd>${relTime(data.provider.at)}</dd>
              <dt>${t('overview.from')}</dt><dd>${data.provider.remoteIp}</dd>
              <dt>${t('overview.agent')}</dt><dd>${data.provider.agent || '—'}</dd>
            </dl>`
          : html`<${Callout} kind="warn" title=${t('overview.noPullTitle')}><p>${t('overview.noPullText')}</p>
              <div style="margin-top:8px"><a href="#/settings">${t('overview.openSettings')} →</a></div><//>`}
      <//>
      <${Panel} title=${t('overview.ca')}>
        ${data.ca.configured
          ? html`<dl class="kv">
              <dt>${t('certs.subject')}</dt><dd>${data.ca.subject}</dd>
              <dt>${t('certs.validUntil')}</dt><dd>${new Date(data.ca.notAfter).toLocaleDateString()}</dd>
              <dt>${t('certs.issued')}</dt><dd>${data.certs}</dd>
            </dl>`
          : html`<p class="muted" style="margin:0">${t('overview.noCa')} <a href="#/certificates">${t('overview.configureCa')} →</a></p>`}
      <//>
    </div>

    ${data.warnings.length > 0 &&
    html`<${Panel} title=${t('overview.warningsTitle')}>
      <${WarningList} warnings=${data.warnings} limit=${10} />
    <//>`}`;
}

function ProviderBadge({ provider }) {
  if (!provider) return html`<${Badge} kind="warn" icon="alert">${t('overview.lbNotConnected')}<//>`;
  const fresh = Date.now() - new Date(provider.at).getTime() < 60000;
  return html`<${Badge} kind=${fresh ? 'ok' : 'warn'} icon="zap">${fresh ? t('overview.lbConnected') : t('overview.lbStale')}<//>`;
}

export function WarningList({ warnings, limit }) {
  const list = limit ? warnings.slice(0, limit) : warnings;
  return html`<div class="warn-list">
    ${list.map(
      (w) => html`<div class=${'warn-item ' + w.severity}>
        <span style="flex:1">${w.message}</span>
        ${w.routeId ? html`<a href=${'#/routes/' + w.routeId}>#${w.routeId}</a>` : null}
      </div>`,
    )}
    ${limit && warnings.length > limit ? html`<a href="#/config" class="muted">${t('overview.moreWarnings', { n: warnings.length - limit })}</a>` : null}
  </div>`;
}
