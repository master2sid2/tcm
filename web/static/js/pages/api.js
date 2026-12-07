// API page: personal API tokens, quick-start snippets and the endpoint reference.
import { html, useState } from '/vendor/preact-htm.js';
import { api, API_BASE } from '/js/api.js';
import { t, relTime, fmtDate } from '/js/i18n.js';
import { PageHead, useApp, RANK } from '/js/ctx.js';
import { Button, Field, Seg, Modal, Panel, Badge, Callout, CodeBlock, Empty, useAsync, Loading, ErrorBox, toast, confirmDialog, errorText, fieldErrors } from '/js/ui.js';

const ROLES = ['viewer', 'editor', 'admin'];
const EXPIRY = [0, 30, 90, 365];

export function ApiPage() {
  const { me } = useApp();
  const isAdmin = me.role === 'admin';
  const [scope, setScope] = useState('mine');
  const tokens = useAsync(() => api.get('/tokens' + (scope === 'all' ? '?all=1' : '')), [scope]);
  const [creating, setCreating] = useState(false);

  const revoke = async (tk) => {
    if (!(await confirmDialog(t('api.revokeConfirm', { name: tk.name }), { okLabel: t('api.revoke') }))) return;
    try {
      await api.del('/tokens/' + tk.id);
      toast(t('api.revoked'));
      tokens.reload(true);
    } catch (e) {
      toast(errorText(e), 'bad');
    }
  };

  return html`<${PageHead} eyebrow=${t('api.eyebrow')} title=${t('nav.api')}>
      <a class="btn" href=${API_BASE + '/openapi.json'} target="_blank" rel="noopener">${t('api.openapi')}</a>
      <${Button} kind="primary" icon="plus" onClick=${() => setCreating(true)}>${t('api.create')}<//>
    <//>
    <div class="content">
      <${Callout} kind="info"><p dangerouslySetInnerHTML=${{ __html: t('api.intro', { base: location.origin + API_BASE }) }}></p><//>
      <${Panel} title=${t('api.tokens')} bodyClass="" actions=${isAdmin && html`<${Seg} value=${scope} onChange=${setScope} options=${[{ value: 'mine', label: t('api.mine') }, { value: 'all', label: t('api.allUsers') }]} />`}>
        ${tokens.error ? html`<div class="panel-body"><${ErrorBox} error=${tokens.error} onRetry=${tokens.reload} /></div>` : null}
        ${tokens.loading && !tokens.data ? html`<${Loading} />` : null}
        ${tokens.data && !tokens.data.length
          ? html`<${Empty} icon="key" title=${t('api.emptyTitle')} text=${t('api.emptyText')}><${Button} kind="primary" icon="plus" onClick=${() => setCreating(true)}>${t('api.create')}<//><//>`
          : null}
        ${tokens.data?.length
          ? html`<div class="table-wrap"><table class="table">
              <thead><tr>
                <th>${t('api.name')}</th>${scope === 'all' ? html`<th>${t('api.owner')}</th>` : null}<th>${t('api.token')}</th><th>${t('users.role')}</th>
                <th>${t('api.expires')}</th><th>${t('api.lastUsed')}</th><th class="w-0"></th>
              </tr></thead>
              <tbody>${tokens.data.map(
                (tk) => html`<tr key=${tk.id} class=${tk.expired ? 'dim' : ''}>
                  <td><b>${tk.name}</b><div class="muted" style="font-size:12px">${t('api.created', { when: fmtDate(tk.createdAt) })}</div></td>
                  ${scope === 'all' ? html`<td>${tk.username}</td>` : null}
                  <td class="mono">${tk.prefix}…</td>
                  <td><${Badge} kind=${tk.role === 'admin' ? 'warn' : tk.role === 'editor' ? 'flow' : ''}>${t('roles.' + tk.role)}<//></td>
                  <td>${tk.expired ? html`<${Badge} kind="bad">${t('api.expired')}<//>` : tk.expiresAt ? fmtDate(tk.expiresAt) : html`<span class="muted">${t('api.never')}</span>`}</td>
                  <td class="muted">${tk.lastUsedAt ? html`${relTime(tk.lastUsedAt)}<div class="mono" style="font-size:11.5px">${tk.lastUsedIp}</div>` : t('common.never')}</td>
                  <td><${Button} size="sm" kind="ghost" icon="trash" title=${t('api.revoke')} aria-label=${t('api.revoke')} onClick=${() => revoke(tk)} /></td>
                </tr>`,
              )}</tbody>
            </table></div>`
          : null}
      <//>
      <div class="grid cols-2">
        <${QuickStart} />
        <${Endpoints} />
      </div>
    </div>
    ${creating && html`<${CreateToken} myRole=${me.role} onClose=${() => setCreating(false)} onCreated=${() => tokens.reload(true)} />`}`;
}

function CreateToken({ myRole, onClose, onCreated }) {
  const [f, setF] = useState({ name: '', role: myRole, expiresInDays: 90 });
  const [err, setErr] = useState(null);
  const [busy, setBusy] = useState(false);
  const [secret, setSecret] = useState('');
  const fe = fieldErrors(err);
  const roles = ROLES.filter((r) => RANK[r] <= RANK[myRole]);

  const create = async () => {
    setBusy(true);
    setErr(null);
    try {
      const res = await api.post('/tokens', f);
      setSecret(res.secret);
      onCreated();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };

  if (secret) {
    return html`<${Modal} title=${t('api.createdTitle', { name: f.name })} onClose=${onClose} footer=${html`<${Button} kind="primary" onClick=${onClose}>${t('api.done')}<//>`}>
      <div class="stack">
        <${Callout} kind="warn"><p>${t('api.secretOnce')}</p><//>
        <${CodeBlock} text=${secret} />
        <p class="muted" style="font-size:12.5px">${t('api.secretUse')}</p>
        <${CodeBlock} lang="sh" text=${`curl -H "Authorization: Bearer ${secret}" ${location.origin}${API_BASE}/servers`} />
      </div>
    <//>`;
  }

  return html`<${Modal} size="sm" title=${t('api.createTitle')} onClose=${onClose}
    footer=${html`<${Button} onClick=${onClose}>${t('common.cancel')}<//><${Button} kind="primary" loading=${busy} onClick=${create}>${t('api.create')}<//>`}>
    <form class="form" onSubmit=${(e) => { e.preventDefault(); create(); }}>
      ${err && err.code !== 'validation' ? html`<${Callout} kind="bad"><p>${errorText(err)}</p><//>` : null}
      <${Field} label=${t('api.name')} error=${fe.name} help=${t('api.nameHelp')}>
        <input class="input" value=${f.name} onInput=${(e) => setF({ ...f, name: e.currentTarget.value })} placeholder="ansible" autofocus required maxlength="64" />
      <//>
      <${Field} label=${t('users.role')} error=${fe.role} help=${t('api.roleHelp')}>
        <${Seg} value=${f.role} onChange=${(v) => setF({ ...f, role: v })} options=${roles.map((r) => ({ value: r, label: t('roles.' + r) }))} />
      <//>
      <${Field} label=${t('api.expiry')} error=${fe.expiresInDays}>
        <${Seg} value=${f.expiresInDays} onChange=${(v) => setF({ ...f, expiresInDays: v })}
          options=${EXPIRY.map((d) => ({ value: d, label: d ? t('api.days', { n: d }) : t('api.never') }))} />
      <//>
    </form>
  <//>`;
}

function QuickStart() {
  const [tab, setTab] = useState('curl');
  const base = location.origin + API_BASE;
  const snippets = {
    curl: {
      lang: 'sh',
      text: `export TCM=${base}
export TCM_TOKEN=tcm_…   # API page → Create token

# list app servers
curl -s -H "Authorization: Bearer $TCM_TOKEN" $TCM/servers

# add or update a server by name (idempotent)
curl -s -X PUT -H "Authorization: Bearer $TCM_TOKEN" \\
  -d '{"apiUrl": "http://10.0.0.5:8080"}' $TCM/servers/app-01

# publish a manual route
curl -s -X PUT -H "Authorization: Bearer $TCM_TOKEN" \\
  -d '{"rule": "Host(\`nas.lan\`)", "upstreams": ["http://10.0.0.9:5000"]}' \\
  $TCM/routes/nas

# disable a discovered route
ID=$(curl -s -H "Authorization: Bearer $TCM_TOKEN" \\
  "$TCM/routes?server=app-01&name=whoami" | jq '.routes[0].id')
curl -s -X PATCH -H "Authorization: Bearer $TCM_TOKEN" -d '{"enabled": false}' $TCM/routes/$ID`,
    },
    ansible: {
      lang: 'yaml',
      text: `- name: Register the app server in TCM
  ansible.builtin.uri:
    url: "${base}/servers/{{ inventory_hostname }}"
    method: PUT
    headers:
      Authorization: "Bearer {{ tcm_token }}"
    body_format: json
    body:
      apiUrl: "http://{{ ansible_host }}:8080"
      autoPublish: true
    status_code: [200, 201]
  delegate_to: localhost`,
    },
    terraform: {
      lang: '',
      text: `# Community provider Mastercard/restapi: PUT by name is an idempotent upsert.
provider "restapi" {
  uri                  = "${base}"
  headers              = { Authorization = "Bearer \${var.tcm_token}" }
  id_attribute         = "name"
  create_method        = "PUT"
  update_method        = "PUT"
  write_returns_object = true
}

resource "restapi_object" "app01" {
  path        = "/servers"
  create_path = "/servers/{id}"
  object_id   = "app-01"
  data = jsonencode({
    name   = "app-01"
    apiUrl = "http://10.0.0.5:8080"
  })
}`,
    },
  };
  const s = snippets[tab];
  return html`<${Panel} title=${t('api.quickStart')} actions=${html`<${Seg} value=${tab} onChange=${setTab} options=${[{ value: 'curl', label: 'curl' }, { value: 'ansible', label: 'Ansible' }, { value: 'terraform', label: 'Terraform' }]} />`}>
    <div class="stack">
      <p class="muted" style="font-size:12.5px;margin:0">${t('api.quickStartHint')}</p>
      <${CodeBlock} lang=${s.lang} text=${s.text} maxHeight="420px" />
    </div>
  <//>`;
}

const METHOD_KIND = { get: 'ok', post: 'flow', put: 'warn', patch: 'warn', delete: 'bad' };

function Endpoints() {
  const doc = useAsync(() => fetch(API_BASE + '/openapi.json').then((r) => r.json()), []);
  const [open, setOpen] = useState('');
  if (doc.error) return html`<${Panel} title=${t('api.endpoints')}><${ErrorBox} error=${doc.error} onRetry=${doc.reload} /><//>`;
  if (!doc.data) return html`<${Panel} title=${t('api.endpoints')}><${Loading} /><//>`;

  const groups = {};
  for (const [path, item] of Object.entries(doc.data.paths || {})) {
    for (const [method, op] of Object.entries(item)) {
      if (!METHOD_KIND[method]) continue;
      const tag = op.tags?.[0] || 'other';
      (groups[tag] ||= []).push({ method, path, summary: op.summary });
    }
  }
  return html`<${Panel} title=${t('api.endpoints')} bodyClass="">
    <div class="endpoints">
      ${(doc.data.tags || []).map((tag) => groups[tag.name] && html`<details key=${tag.name} open=${open === tag.name} onToggle=${(e) => e.currentTarget.open && setOpen(tag.name)}>
        <summary><b>${tag.name}</b><span class="muted">${groups[tag.name].length}</span></summary>
        <ul>${groups[tag.name].map((op) => html`<li>
          <${Badge} kind=${METHOD_KIND[op.method]}>${op.method.toUpperCase()}<//>
          <code>${op.path}</code><span class="muted">${op.summary}</span>
        </li>`)}</ul>
      </details>`)}
    </div>
  <//>`;
}
