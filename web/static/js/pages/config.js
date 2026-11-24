import { html, useState } from '/vendor/preact-htm.js';
import { api } from '/js/api.js';
import { t } from '/js/i18n.js';
import { PageHead } from '/js/ctx.js';
import { Button, Panel, Seg, CodeBlock, useAsync, Loading, ErrorBox } from '/js/ui.js';
import { WarningList } from '/js/pages/overview.js';

export function ConfigPage() {
  const [format, setFormat] = useState('yaml');
  const { data, error, loading, reload } = useAsync(() => api.get('/config?format=' + format), [format]);
  return html`<${PageHead} eyebrow=${t('config.eyebrow')} title=${t('nav.config')}>
      <${Seg} value=${format} onChange=${setFormat} options=${[{ value: 'yaml', label: 'YAML' }, { value: 'json', label: 'JSON' }]} />
      <${Button} icon="refresh" onClick=${() => reload()}>${t('common.refresh')}<//>
    <//>
    <div class="content">
      ${error ? html`<${ErrorBox} error=${error} onRetry=${reload} />` : null}
      ${loading && !data ? html`<${Loading} />` : null}
      ${data &&
      html`${data.warnings.length > 0 && html`<${Panel} title=${t('config.warnings', { n: data.warnings.length })}><${WarningList} warnings=${data.warnings} /><//>`}
        <${Panel} title=${t('config.generated')}>
          <p class="muted" style="margin:0 0 12px">${t('config.hint')}</p>
          <${CodeBlock} lang=${format} text=${data.text} />
        <//>`}
    </div>`;
}
