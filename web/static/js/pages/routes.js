import { html, useState, useMemo, useEffect } from '/vendor/preact-htm.js';
import { api } from '/js/api.js';
import { t, relTime } from '/js/i18n.js';
import { PageHead, useApp, navigate } from '/js/ctx.js';
import {
  Button, Field, Switch, Seg, Tags, Drawer, Badge, Empty, Callout, Icon, useAsync, Loading, ErrorBox,
  toast, confirmDialog, errorText, fieldErrors, Pager, usePager,
} from '/js/ui.js';

function routeLabel(r) {
  return r.source === 'manual' ? r.name : r.sourceName;
}

function statusOf(r, plan, warnCount) {
  if (r.missing) return { kind: 'bad', label: t('routes.stMissing') };
  if (!r.enabled) return { kind: '', label: t('routes.stDisabled') };
  if (plan?.duplicateOf) return { kind: 'bad', label: t('routes.stDuplicate') };
  if (!plan?.published) return { kind: 'bad', label: t('routes.stError') };
  if (warnCount) return { kind: 'warn', label: t('routes.stWarn') };
  return { kind: 'ok', label: t('routes.stLive') };
}

function protoOf(r) {
  return r.protocol || 'http';
}

function TlsBadge({ plan }) {
  if (!plan?.published) return html`<span class="faint">—</span>`;
  if (plan.protocol === 'udp') return html`<span class="faint">—</span>`;
  if (plan.passthrough) return html`<${Badge} kind="flow" icon="lock" title=${t('routes.passthroughHint')}>${t('routes.passthrough')}<//>`;
  if (!plan.tls) return html`<${Badge} kind="outline" icon="unlock">${plan.protocol === 'tcp' ? 'TCP' : 'HTTP'}<//>`;
  const src = plan.certSource === 'resolver' ? plan.certResolver : plan.certSource === 'ca' ? t('routes.certCA') : t('routes.certDefault');
  return html`<div class="chips"><${Badge} kind="flow" icon="lock">${src}<//>${plan.redirect ? html`<${Badge} kind="outline" icon="redirect" title=${t('routes.redirect')}>301<//>` : null}</div>`;
}

export function RoutesPage() {
  const { can, route, refreshCounts } = useApp();
  const q = route.query;
  const { data, error, loading, reload } = useAsync(
    () => Promise.all([api.get('/routes'), api.get('/servers'), api.get('/settings'), api.get('/middlewares')]),
    [],
    15000,
  );
  const [search, setSearch] = useState(q.get('q') || '');
  const [server, setServer] = useState(q.get('server') || (q.get('source') === 'manual' ? 'manual' : 'all'));
  const [status, setStatus] = useState('all');
  const [proto, setProto] = useState(q.get('protocol') || 'all');
  const [sel, setSel] = useState([]);
  const openId = route.parts[1];
  // Links like #/routes?server=3 (topology, server cards) set the filter even when the page is already open.
  const qs = q.toString();
  useEffect(() => {
    if (q.has('server') || q.has('source')) setServer(q.get('server') || (q.get('source') === 'manual' ? 'manual' : 'all'));
    if (q.has('protocol')) setProto(q.get('protocol'));
    if (q.has('q')) setSearch(q.get('q'));
  }, [qs]);

  const [routesRes, servers, settings, mws] = data || [];
  const warnsBy = useMemo(() => {
    const m = {};
    (routesRes?.warnings || []).forEach((w) => w.routeId && (m[w.routeId] = (m[w.routeId] || 0) + (w.severity === 'warn' ? 1 : 0)));
    return m;
  }, [routesRes]);
  const serverName = (id) => servers?.find((s) => s.id === id)?.name || '?';

  const rows = useMemo(() => {
    if (!routesRes) return [];
    const s = search.trim().toLowerCase();
    return routesRes.routes.filter((r) => {
      const plan = routesRes.plans[r.id];
      if (server === 'manual' && r.source !== 'manual') return false;
      if (server !== 'all' && server !== 'manual' && String(r.serverId) !== server) return false;
      if (proto !== 'all' && protoOf(r) !== proto) return false;
      if (status === 'published' && !plan?.published) return false;
      if (status === 'unpublished' && plan?.published) return false;
      if (status === 'missing' && !r.missing) return false;
      if (status === 'warnings' && !warnsBy[r.id] && !plan?.duplicateOf) return false;
      if (s && !`${r.rule} ${r.ruleOverride} ${r.sourceName} ${r.name} ${(plan?.upstreams || []).join(' ')} ${plan?.certResolver || ''}`.toLowerCase().includes(s)) return false;
      return true;
    });
  }, [routesRes, search, server, status, proto, warnsBy]);
  const hasStreams = routesRes?.routes.some((r) => protoOf(r) !== 'http');
  const pager = usePager('tcm.routes.pageSize', rows.length, [search, server, status, proto]);
  const pageRows = pager.slice(rows);

  const toggle = async (r, enabled) => {
    try {
      await api.post('/routes/bulk', { ids: [r.id], enabled });
      reload(true);
      refreshCounts();
    } catch (e) {
      toast(errorText(e), 'bad');
    }
  };
  const bulk = async (enabled) => {
    await api.post('/routes/bulk', { ids: sel, enabled });
    toast(t('routes.bulkDone', { n: sel.length }));
    setSel([]);
    reload(true);
    refreshCounts();
  };
  const purge = async () => {
    if (!(await confirmDialog(t('routes.purgeConfirm')))) return;
    const res = await api.post('/routes/purge-missing');
    toast(t('routes.purged', { n: res.deleted }));
    reload(true);
    refreshCounts();
  };
  const missingCount = routesRes?.routes.filter((r) => r.missing).length || 0;
  const allSelected = pageRows.length > 0 && pageRows.every((r) => sel.includes(r.id));

  return html`<${PageHead} eyebrow=${t('routes.eyebrow')} title=${t('nav.routes')}>
      ${can('editor') && missingCount > 0 && html`<${Button} kind="danger" icon="trash" onClick=${purge}>${t('routes.purge', { n: missingCount })}<//>`}
      ${can('editor') && html`<${Button} kind="primary" icon="plus" onClick=${() => navigate('routes/new')}>${t('routes.addManual')}<//>`}
    <//>
    <div class="content">
      ${error ? html`<${ErrorBox} error=${error} onRetry=${reload} />` : null}
      ${loading && !data ? html`<${Loading} />` : null}
      ${data &&
      html`<div class="toolbar">
          <div class="search"><${Icon} name="search" /><input class="input" placeholder=${t('routes.search')} value=${search} onInput=${(e) => setSearch(e.currentTarget.value)} /></div>
          <select class="select" value=${server} onChange=${(e) => setServer(e.currentTarget.value)}>
            <option value="all">${t('routes.allSources')}</option>
            ${servers.map((s) => html`<option value=${String(s.id)}>${s.name}</option>`)}
            <option value="manual">${t('routes.manual')}</option>
          </select>
          ${(hasStreams || proto !== 'all') &&
          html`<select class="select" value=${proto} onChange=${(e) => setProto(e.currentTarget.value)} aria-label=${t('routes.protocol')}>
            <option value="all">${t('routes.allProtocols')}</option>
            <option value="http">HTTP</option><option value="tcp">TCP</option><option value="udp">UDP</option>
          </select>`}
          <${Seg} value=${status} onChange=${setStatus} options=${[
            { value: 'all', label: t('routes.fAll') }, { value: 'published', label: t('routes.fPublished') },
            { value: 'unpublished', label: t('routes.fUnpublished') }, { value: 'missing', label: t('routes.fMissing') },
            { value: 'warnings', label: t('routes.fWarnings') }]} />
          ${sel.length > 0 && can('editor') &&
          html`<div class="row" style="margin-left:auto">
            <span class="faint">${t('routes.selected', { n: sel.length })}</span>
            <${Button} size="sm" icon="power" onClick=${() => bulk(true)}>${t('routes.publish')}<//>
            <${Button} size="sm" onClick=${() => bulk(false)}>${t('routes.unpublish')}<//>
          </div>`}
        </div>

        <section class="panel">
          ${rows.length === 0
            ? html`<${Empty} icon="route" title=${t('routes.emptyTitle')} text=${routesRes.routes.length ? t('routes.emptyFiltered') : t('routes.emptyText')} />`
            : html`<div class="table-wrap"><table class="table">
              <thead><tr>
                ${can('editor') && html`<th class="w-0"><input type="checkbox" checked=${allSelected} aria-label=${t('routes.selectAll')}
                  onChange=${(e) => {
                    const ids = pageRows.map((r) => r.id);
                    setSel(e.currentTarget.checked ? [...new Set([...sel, ...ids])] : sel.filter((x) => !ids.includes(x)));
                  }} /></th>`}
                <th class="w-0">${t('routes.colOn')}</th>
                <th>${t('routes.colRoute')}</th>
                <th>${t('routes.colSource')}</th>
                <th>${t('routes.colTls')}</th>
                <th>${t('routes.colUpstream')}</th>
                <th class="w-0">${t('routes.colMw')}</th>
                <th class="w-0">${t('routes.colStatus')}</th>
              </tr></thead>
              <tbody>
                ${pageRows.map((r) => {
                  const plan = routesRes.plans[r.id];
                  const st = statusOf(r, plan, warnsBy[r.id]);
                  const applied = (plan?.middlewares || []).filter((m) => m.status === 'applied').length;
                  return html`<tr key=${r.id} class=${'clickable' + (r.enabled && !r.missing ? '' : ' dim')} onClick=${() => navigate('routes/' + r.id)}>
                    ${can('editor') && html`<td onClick=${(e) => e.stopPropagation()}><input type="checkbox" checked=${sel.includes(r.id)}
                      onChange=${(e) => setSel(e.currentTarget.checked ? [...sel, r.id] : sel.filter((x) => x !== r.id))} /></td>`}
                    <td onClick=${(e) => e.stopPropagation()}><${Switch} checked=${r.enabled} disabled=${!can('editor')} onChange=${(v) => toggle(r, v)} /></td>
                    <td><div class="hosts">
                      <b>${protoOf(r) !== 'http' ? html`<span class="proto">${protoOf(r).toUpperCase()}</span>` : null}<${RouteTitle} r=${r} plan=${plan} /></b>
                      <span>${routeLabel(r)}${r.ruleOverride ? ' · ' + t('routes.overridden') : ''}</span>
                    </div></td>
                    <td>${r.source === 'manual' ? html`<${Badge} kind="warn">${t('routes.manual')}<//>` : html`<span class="mono" style="font-size:12px">${serverName(r.serverId)}</span>`}</td>
                    <td><${TlsBadge} plan=${plan} /></td>
                    <td><span class="path">${(plan?.upstreams || [])[0] || '—'}${plan?.upstreams?.length > 1 ? ` +${plan.upstreams.length - 1}` : ''}</span></td>
                    <td class="mono" style="font-size:12px">${applied || '—'}</td>
                    <td><${Badge} kind=${st.kind}>${st.label}<//></td>
                  </tr>`;
                })}
              </tbody>
            </table></div>
            <${Pager} pager=${pager} />`}
        </section>`}
    </div>
    ${data && openId &&
    html`<${RouteDrawer} key=${openId} id=${openId} data=${routesRes} servers=${servers} settings=${settings} mws=${mws}
      onClose=${() => navigate('routes')} onSaved=${() => { reload(true); refreshCounts(); }} />`}`;
}

// RouteTitle shows the hosts of an HTTP route as links that open the site in a new tab
// (the rest of the table row opens the route settings).
function RouteTitle({ r, plan }) {
  if (protoOf(r) !== 'http' || !plan?.hosts?.length) return routeTitle(r, plan);
  const scheme = plan.tls || plan.passthrough ? 'https' : 'http';
  const rule = r.ruleOverride || r.rule || '';
  const path = (rule.match(/PathPrefix\(\s*[`"]([^`"]+)[`"]\s*\)/) || [])[1] || '/';
  return plan.hosts.map((h, i) => html`${i ? ', ' : ''}<a class="host-link" href=${`${scheme}://${h}${path}`} target="_blank" rel="noopener noreferrer"
    title=${t('routes.openSite', { url: `${scheme}://${h}${path}` })} onClick=${(e) => e.stopPropagation()}>${h}</a>`);
}

// routeTitle is the main line of a route in the table: hosts, else the rule, else (UDP) the entry points.
function routeTitle(r, plan) {
  if (plan?.hosts?.length) return plan.hosts.join(', ');
  if (protoOf(r) === 'udp' || NormalizeSNI(r.ruleOverride || r.rule) === '*') {
    const eps = plan?.entryPoints?.length ? plan.entryPoints : r.lbEntryPoints?.length ? r.lbEntryPoints : r.appEntryPoints;
    return eps?.length ? eps.map((e) => ':' + e).join(', ') : '—';
  }
  return r.ruleOverride || r.rule;
}

// NormalizeSNI returns "*" for the HostSNI catch-all rule.
function NormalizeSNI(rule) {
  return /^\s*HostSNI\(\s*`\*`\s*\)\s*$/.test(rule || '') ? '*' : '';
}

// ---------- rule builder for manual routes ----------
function buildSNI(hosts) {
  return hosts.length ? hosts.map((h) => `HostSNI(\`${h}\`)`).join(' || ') : 'HostSNI(`*`)';
}

function parseSNI(rule) {
  const hosts = [...rule.matchAll(/HostSNI\(`([^`]+)`\)/g)].map((m) => m[1]).filter((h) => h !== '*');
  return buildSNI(hosts) === rule ? { hosts, path: '' } : null;
}

function buildRule(hosts, path) {
  const hs = hosts.map((h) => `Host(\`${h}\`)`);
  let rule = hs.length > 1 ? `(${hs.join(' || ')})` : hs[0] || '';
  if (path && path !== '/') rule = rule ? `${rule} && PathPrefix(\`${path}\`)` : `PathPrefix(\`${path}\`)`;
  return rule;
}

function parseRule(rule) {
  const hosts = [...rule.matchAll(/Host\(`([^`]+)`\)/g)].map((m) => m[1]);
  const path = (rule.match(/PathPrefix\(`([^`]+)`\)/) || [])[1] || '';
  return buildRule(hosts, path) === rule ? { hosts, path } : null;
}

const NEW_MANUAL = {
  id: 0, source: 'manual', protocol: 'http', name: '', enabled: true, rule: '', ruleOverride: '', priority: 0, serverId: null,
  tlsMode: 'on', certMode: 'auto', certResolver: '', redirect: 'auto', mwMode: 'replace', mwDisabled: [], mwExtra: [],
  upstreams: [], lbEntryPoints: [], passHostHeader: true, notes: '', appMiddlewares: [], appEntryPoints: [],
};

// Default TLS mode of a new manual route per protocol: plain TCP needs no SNI.
const NEW_TLS = { http: 'on', tcp: 'off', udp: 'auto' };

function RouteDrawer({ id, data, servers, settings, mws, onClose, onSaved }) {
  const { can } = useApp();
  const isNew = id === 'new';
  const initial = isNew ? NEW_MANUAL : data.routes.find((r) => String(r.id) === id);
  const [f, setF] = useState(initial ? { ...initial, protocol: protoOf(initial) } : null);
  const parse = (r) => (protoOf(r) === 'tcp' ? parseSNI : parseRule)(r.rule);
  const parsed = initial?.source === 'manual' ? (initial.rule ? parse(initial) : { hosts: [], path: '' }) : null;
  const [builder, setBuilder] = useState(parsed || { hosts: [], path: '' });
  const [rawRule, setRawRule] = useState(initial?.source === 'manual' && !parsed);
  const [err, setErr] = useState(null);
  const [busy, setBusy] = useState(false);
  const [helper, setHelper] = useState({ server: '', scheme: 'http', port: '' });
  const editable = can('editor');

  useEffect(() => {
    if (!initial) onClose();
  }, []);
  if (!f) return null;

  const plan = isNew ? null : data.plans[f.id];
  const warnings = isNew ? [] : data.warnings.filter((w) => w.routeId === f.id);
  const manual = f.source === 'manual';
  const fe = fieldErrors(err);
  const set = (k, v) => setF((x) => ({ ...x, [k]: v }));
  const sv = servers.find((s) => s.id === f.serverId);
  const resolvers = settings.effectiveResolvers || [];
  const customNames = mws.custom.map((m) => m.name);
  const proto = f.protocol;
  const http = proto === 'http';
  const passthrough = f.tlsMode === 'passthrough';
  const rule = proto === 'udp' ? '' : manual && !rawRule ? (http ? buildRule(builder.hosts, builder.path) : buildSNI(builder.hosts)) : f.rule;
  const lbEps = (settings.static?.entryPoints || [])
    .filter((e) => /\/udp$/i.test(e.address || '') === (proto === 'udp'))
    .map((e) => e.name);
  const setProto = (p) => setF((x) => ({ ...x, protocol: p, tlsMode: NEW_TLS[p], upstreams: [] }));

  const save = async () => {
    setBusy(true);
    setErr(null);
    const body = { ...f, rule, priority: Number(f.priority) || 0 };
    try {
      if (isNew) {
        const created = await api.post('/routes', body);
        toast(t('common.saved'));
        onSaved();
        navigate('routes/' + created.id);
      } else {
        await api.put('/routes/' + f.id, body);
        toast(t('common.saved'));
        onSaved();
        onClose();
      }
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  const remove = async () => {
    if (!(await confirmDialog(t('routes.deleteConfirm')))) return;
    try {
      await api.del('/routes/' + f.id);
      toast(t('routes.deleted'));
      onSaved();
      onClose();
    } catch (e) {
      toast(errorText(e), 'bad');
    }
  };
  const addUpstream = () => {
    const s = servers.find((x) => String(x.id) === helper.server);
    let host = s ? s.upstreamHost || new URL(s.apiUrl).hostname : '';
    if (!host || !helper.port) return;
    if (host.includes(':') && !host.startsWith('[')) host = `[${host}]`;
    const url = http ? `${helper.scheme}://${host}:${helper.port}` : `${host}:${helper.port}`;
    setF((x) => ({ ...x, upstreams: x.upstreams.includes(url) ? x.upstreams : [...x.upstreams, url], serverId: x.serverId ?? (s ? s.id : null) }));
  };

  const tlsHint = () => {
    if (passthrough) return http ? t('routes.passthroughHttpHelp') : t('routes.passthroughHint');
    if (!http && f.tlsMode === 'off') return t('routes.tcpPlainHelp');
    if (!plan) return '';
    return plan.passthrough ? t('routes.effPassthrough') : plan.tls ? t('routes.effTlsOn') : t('routes.effTlsOff');
  };
  const appTlsText = f.appTls
    ? f.appTls.passthrough ? t('routes.passthrough') : f.appTls.certResolver ? t('routes.appTlsResolver', { r: f.appTls.certResolver }) : t('routes.appTlsDefault')
    : t('routes.appTlsNone');
  const tlsOptions = http
    ? [{ value: 'auto', label: t('common.auto') }, { value: 'on', label: t('common.on') }, { value: 'off', label: t('common.off') }, { value: 'passthrough', label: t('routes.passthrough') }]
    : [{ value: 'auto', label: t('common.auto') }, { value: 'passthrough', label: t('routes.passthrough') }, { value: 'on', label: t('routes.terminate') }, { value: 'off', label: t('common.off') }];
  const certShown = http ? !passthrough && f.tlsMode !== 'off' : f.tlsMode === 'on';

  const title = isNew ? t('routes.newTitle') : manual ? f.name : f.sourceName;
  const protoTag = http ? '' : proto.toUpperCase() + ' · ';
  const subtitle = isNew ? '' : protoTag + (manual ? t('routes.manual') : `${sv?.name || '?'} · ${t('routes.lastSeen')} ${relTime(f.lastSeenAt)}`);

  return html`<${Drawer} title=${title} subtitle=${subtitle} onClose=${onClose}
    footer=${editable && html`<div class="left">${!isNew && (manual || f.missing) ? html`<${Button} kind="danger" icon="trash" onClick=${remove}>${t('common.delete')}<//>` : null}</div>
      <${Button} onClick=${onClose}>${t('common.cancel')}<//>
      <${Button} kind="primary" loading=${busy} onClick=${save}>${isNew ? t('common.create') : t('common.save')}<//>`}>

    ${err && err.code !== 'validation' ? html`<${Callout} kind="bad"><p>${errorText(err)}</p><//>` : null}
    ${Object.keys(fe).length ? html`<${Callout} kind="bad" title=${t('common.fixErrors')}><p>${Object.entries(fe).map(([k, v]) => `${k}: ${v}`).join('; ')}</p><//>` : null}
    ${f.missing ? html`<${Callout} kind="warn" title=${t('routes.missingTitle')}><p>${t('routes.missingText')}</p><//>` : null}

    ${plan && html`<${FlowView} plan=${plan} route=${f} sv=${sv} />`}
    ${warnings.length > 0 && html`<div class="warn-list">${warnings.map((w) => html`<div class=${'warn-item ' + w.severity}>${w.message}</div>`)}</div>`}

    ${isNew &&
    html`<${Field} label=${t('routes.protocol')} help=${t('routes.protocolHelp_' + proto)}>
      <${Seg} value=${proto} onChange=${setProto} options=${[{ value: 'http', label: 'HTTP' }, { value: 'tcp', label: 'TCP' }, { value: 'udp', label: 'UDP' }]} />
    <//>`}

    <${Switch} checked=${f.enabled} disabled=${!editable} onChange=${(v) => set('enabled', v)} label=${t('routes.published')} hint=${t('routes.publishedHint')} />

    <div class="form-section"><h4>${t('routes.secRule')}</h4>
      ${manual
        ? html`
          <div class="form-row">
            <${Field} label=${t('routes.name')} error=${fe.name} help=${t('routes.nameHelp')}><input class="input mono" value=${f.name} disabled=${!editable} onInput=${(e) => set('name', e.currentTarget.value)} placeholder="nas" /><//>
            ${proto !== 'udp' && html`<${Field} label=${t('routes.priority')} help=${t('routes.priorityHelp')}><input class="input mono" type="number" value=${f.priority} disabled=${!editable} onInput=${(e) => set('priority', e.currentTarget.value)} /><//>`}
          </div>
          ${proto !== 'udp' &&
          html`<div class="between"><span class="field-label">${t('routes.rule')}</span>
            <${Seg} value=${rawRule ? 'raw' : 'builder'} disabled=${!editable} onChange=${(v) => { if (v === 'raw') set('rule', rule); setRawRule(v === 'raw'); }}
              options=${[{ value: 'builder', label: t('routes.builder') }, { value: 'raw', label: t('routes.raw') }]} /></div>
          ${rawRule
            ? html`<${Field} error=${fe.rule}><textarea class="textarea" style="min-height:60px" value=${f.rule} disabled=${!editable} onInput=${(e) => set('rule', e.currentTarget.value)} placeholder=${http ? 'Host(`nas.example.com`)' : 'HostSNI(`*`)'}></textarea><//>`
            : html`<${Field} label=${http ? t('routes.hosts') : t('routes.sniHosts')} error=${fe.rule} help=${http ? '' : t('routes.sniHostsHelp')}><${Tags} value=${builder.hosts} disabled=${!editable} onChange=${(v) => setBuilder({ ...builder, hosts: v })} placeholder=${http ? 'nas.example.com' : 'db.example.com'} /><//>
                ${http && html`<${Field} label=${t('routes.pathPrefix')} help=${t('routes.pathPrefixHelp')}><input class="input mono" value=${builder.path} disabled=${!editable} onInput=${(e) => setBuilder({ ...builder, path: e.currentTarget.value })} placeholder="/" /><//>`}
                <div class="mono faint" style="font-size:12px">${rule || '—'}</div>`}`}
          ${!http && html`<${LBEntryPoints} f=${f} set=${set} fe=${fe} lbEps=${lbEps} editable=${editable} required />`}`
        : html`
          ${proto !== 'udp' &&
          html`<${Field} label=${t('routes.appRule')}><div class="code" style="padding:9px 11px;white-space:pre-wrap">${f.rule}</div><//>
          <${Field} label=${t('routes.ruleOverride')} help=${t('routes.ruleOverrideHelp')}>
            <textarea class="textarea" style="min-height:56px" value=${f.ruleOverride} disabled=${!editable} onInput=${(e) => set('ruleOverride', e.currentTarget.value)} placeholder=${f.rule}></textarea>
          <//>`}
          ${!http && html`<${LBEntryPoints} f=${f} set=${set} fe=${fe} lbEps=${lbEps} editable=${editable} />`}
          <dl class="kv"><dt>${t('routes.appEntryPoints')}</dt><dd>${f.appEntryPoints.join(', ') || '—'}</dd>
            <dt>${t('routes.appService')}</dt><dd>${f.appService || '—'}</dd>
            <dt>${t('routes.appTls')}</dt><dd>${appTlsText}</dd>
            ${f.appStatus ? html`<dt>${t('routes.appStatus')}</dt><dd>${f.appStatus}</dd>` : null}</dl>`}
    </div>

    ${proto !== 'udp' &&
    html`<div class="form-section"><h4>${http ? t('routes.secTls') : t('routes.secTlsTcp')}</h4>
      <${Field} label=${http ? t('routes.tls') : t('routes.tlsTcp')} help=${tlsHint()} error=${fe.tlsMode}>
        <${Seg} value=${f.tlsMode} disabled=${!editable} onChange=${(v) => set('tlsMode', v)} options=${tlsOptions} />
      <//>
      ${http &&
      html`<${Field} label=${t('routes.redirect')} help=${t('routes.redirectHelp', { d: settings.settings.redirectDefault ? t('common.on') : t('common.off') })}>
        <${Seg} value=${f.redirect} disabled=${!editable} onChange=${(v) => set('redirect', v)} options=${[
          { value: 'auto', label: t('common.auto') }, { value: 'on', label: t('common.on') }, { value: 'off', label: t('common.off') }]} />
      <//>`}
      ${certShown &&
      html`<div class="form-row">
        <${Field} label=${t('routes.certMode')} error=${fe.certMode}>
          <select class="select" value=${f.certMode} disabled=${!editable} onChange=${(e) => set('certMode', e.currentTarget.value)}>
            <option value="auto">${t('routes.certAuto')}</option>
            <option value="resolver">${t('routes.certResolverOpt')}</option>
            <option value="ca">${t('routes.certCAOpt')}</option>
            <option value="none">${t('routes.certNoneOpt')}</option>
          </select>
        <//>
        ${f.certMode === 'resolver' &&
        html`<${Field} label=${t('routes.resolver')} error=${fe.certResolver}>
          <select class="select" value=${f.certResolver} disabled=${!editable} onChange=${(e) => set('certResolver', e.currentTarget.value)}>
            <option value="">—</option>
            ${resolvers.map((r) => html`<option value=${r}>${r}</option>`)}
            ${f.certResolver && !resolvers.includes(f.certResolver) ? html`<option value=${f.certResolver}>${f.certResolver}</option>` : null}
          </select>
        <//>`}
      </div>`}
      ${certShown && resolvers.length === 0 && f.certMode === 'resolver' ? html`<${Callout} kind="warn"><p>${t('routes.noResolvers')}</p><//>` : null}
    </div>`}

    ${proto !== 'udp' &&
    html`<div class="form-section"><h4>${t('routes.secMw')}</h4>
      ${http && passthrough ? html`<${Callout} kind="info"><p>${t('routes.passthroughMw')}</p><//>` : null}
      ${!manual &&
      html`<${Field} label=${t('routes.mwMode')} help=${f.mwMode === 'inherit' ? t('routes.mwInheritHelp') : t('routes.mwReplaceHelp')}>
        <${Seg} value=${f.mwMode} disabled=${!editable} onChange=${(v) => set('mwMode', v)} options=${[{ value: 'inherit', label: t('routes.inherit') }, { value: 'replace', label: t('routes.replace') }]} />
      <//>`}
      ${!manual && f.appMiddlewares.length > 0 &&
      html`<div class="mw-list">${f.appMiddlewares.map((m) => {
        const p = plan?.middlewares?.find((x) => x.name === m && x.origin === 'inherited');
        const on = !f.mwDisabled.includes(m);
        const kind = { applied: 'ok', skipped: 'warn', missing: 'bad', disabled: '' }[p?.status] ?? '';
        return html`<div class="mw-item">
          <${Switch} checked=${on && f.mwMode === 'inherit'} disabled=${!editable || f.mwMode !== 'inherit'}
            onChange=${(v) => set('mwDisabled', v ? f.mwDisabled.filter((x) => x !== m) : [...f.mwDisabled, m])} />
          <div class="grow"><span class="name">${m}</span>${p?.note ? html`<span class="note">${p.note}</span>` : null}</div>
          ${p ? html`<${Badge} kind=${kind}>${t('routes.mw_' + p.status)}<//>` : null}
        </div>`;
      })}</div>`}
      ${!manual && f.appMiddlewares.length === 0 ? html`<p class="faint" style="margin:0">${t('routes.noAppMw')}</p>` : null}
      <${Field} label=${t('routes.extraMw')} help=${http ? t('routes.extraMwHelp') : t('routes.extraMwTcpHelp')}>
        <${Tags} value=${f.mwExtra} disabled=${!editable} onChange=${(v) => set('mwExtra', v)} placeholder=${http ? 'secure-headers' : 'ip-allow@file'} suggestions=${http ? customNames : []} />
      <//>
    </div>`}

    <div class="form-section"><h4>${t('routes.secUpstream')}</h4>
      ${!manual && html`<p class="faint" style="margin:0;font-size:12.5px">${http ? t('routes.upstreamAutoHelp') : t('routes.upstreamAutoStreamHelp')}</p>`}
      <${Field} label=${manual ? (http ? t('routes.upstreams') : t('routes.addresses')) : t('routes.upstreamOverride')} error=${fe.upstreams} help=${http ? t('routes.upstreamsHelp') : t('routes.addressesHelp')}>
        <${Tags} value=${f.upstreams} disabled=${!editable} onChange=${(v) => set('upstreams', v)} placeholder=${http ? 'http://10.0.0.9:8096' : proto === 'udp' ? '10.0.0.53:53' : '10.0.0.9:5432'} />
      <//>
      ${manual && editable &&
      html`<div class="row" style="align-items:flex-end">
        <${Field} label=${t('routes.helperServer')}><select class="select" value=${helper.server} onChange=${(e) => setHelper({ ...helper, server: e.currentTarget.value })}>
          <option value="">—</option>${servers.map((s) => html`<option value=${String(s.id)}>${s.name}</option>`)}</select><//>
        ${http && html`<${Seg} value=${helper.scheme} onChange=${(v) => setHelper({ ...helper, scheme: v })} options=${[{ value: 'http', label: 'HTTP' }, { value: 'https', label: 'HTTPS' }]} />`}
        <${Field} label=${t('servers.port')}><input class="input mono" style="width:100px" type="number" value=${helper.port} onInput=${(e) => setHelper({ ...helper, port: e.currentTarget.value })} placeholder="8096" /><//>
        <${Button} icon="plus" onClick=${addUpstream} disabled=${!helper.server || !helper.port}>${t('routes.addTarget')}<//>
      </div>`}
      ${manual &&
      html`<${Field} label=${t('routes.groupServer')} help=${t('routes.groupServerHelp')}>
        <select class="select" value=${f.serverId ?? ''} disabled=${!editable} onChange=${(e) => set('serverId', e.currentTarget.value ? Number(e.currentTarget.value) : null)}>
          <option value="">—</option>${servers.map((s) => html`<option value=${s.id}>${s.name}</option>`)}
        </select>
      <//>`}
      ${http && !passthrough && html`<${Switch} checked=${f.passHostHeader} disabled=${!editable} onChange=${(v) => set('passHostHeader', v)} label=${t('routes.passHost')} hint=${t('routes.passHostHint')} />`}
    </div>

    <div class="form-section"><h4>${t('common.notes')}</h4>
      <textarea class="textarea" style="min-height:60px;font-family:var(--font-body)" value=${f.notes} disabled=${!editable} onInput=${(e) => set('notes', e.currentTarget.value)}></textarea>
    </div>
  <//>`;
}

function FlowView({ plan, route, sv }) {
  if (!plan.published) {
    return html`<${Callout} kind=${route.enabled ? 'bad' : 'info'} title=${plan.duplicateOf ? t('routes.duplicateTitle') : t('routes.notPublished')}>
      <p>${plan.reason}</p>
      ${plan.duplicateOf ? html`<p class="muted" style="margin-top:6px">${t('routes.duplicateHint')} <a href=${'#/routes/' + plan.duplicateOf}>#${plan.duplicateOf} →</a></p>` : null}
    <//>`;
  }
  const eps = plan.entryPoints?.length ? ' :' + plan.entryPoints.join(', :') : '';
  const kind = plan.protocol === 'udp' ? 'UDP' + eps
    : plan.passthrough ? (plan.protocol === 'tcp' ? 'TCP' + eps : 'TCP') + ' · ' + t('routes.passthrough')
    : plan.protocol === 'tcp' ? (plan.tls ? 'TCP+TLS' : 'TCP') + eps
    : plan.tls ? 'HTTPS' : 'HTTP';
  return html`<div class="route-flow">
    <div class="hop"><small>${t('routes.client')}</small><b>${plan.hosts.join(', ') || plan.rule || (plan.protocol === 'udp' ? 'UDP' : '')}</b></div>
    <span class="arrow"><${Icon} name="arrow" /></span>
    <div class="hop lb"><small>LB · ${kind}${plan.redirect ? ' + 301' : ''}</small><b>${plan.routers[0]}</b></div>
    <span class="arrow"><${Icon} name="arrow" /></span>
    <div class="hop"><small>${route.source === 'manual' ? t('routes.upstreams') : sv?.name || t('routes.upstream')}</small>${plan.upstreams.map((u) => html`<b>${u}</b>`)}</div>
    ${route.source !== 'manual' &&
    html`<span class="arrow"><${Icon} name="arrow" /></span>
      <div class="hop"><small>${t('routes.appRouter')}</small><b>${route.sourceName}</b></div>`}
  </div>`;
}

// LBEntryPoints edits the LB entry points of a TCP/UDP route, suggesting those of the LB static config.
function LBEntryPoints({ f, set, fe, lbEps, editable, required }) {
  const help = required ? t('routes.lbEntryPointsHelp') : t('routes.lbEntryPointsAutoHelp', { eps: (f.appEntryPoints || []).join(', ') || '—' });
  return html`<${Field} label=${t('routes.lbEntryPoints')} error=${fe.lbEntryPoints} help=${help}>
    <${Tags} value=${f.lbEntryPoints || []} disabled=${!editable} onChange=${(v) => set('lbEntryPoints', v)}
      placeholder=${f.protocol === 'udp' ? 'dns' : 'postgres'} suggestions=${lbEps} />
  <//>`;
}
