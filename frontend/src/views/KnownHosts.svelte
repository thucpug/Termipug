<script lang="ts">
  import Confirm from '../components/Confirm.svelte';
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { fmtDate, keyTypeName } from '../lib/text';
  import type { KnownHostView } from '../lib/types';

  let rows = $state<KnownHostView[] | null>(null);
  let error = $state('');
  let del = $state<KnownHostView | null>(null);

  async function load() {
    try {
      rows = (await api.KnownHosts()) ?? [];
      error = '';
    } catch (e) {
      error = errText(e);
    }
  }
  $effect(() => {
    void load();
  });
</script>

<main class="page">
  <h1>{t('Known Hosts')}</h1>
  <p class="lead intro">{t('Dấu vân tay của các VPS bạn đã tin. Nếu một VPS đổi key, Termipug sẽ chặn và báo cho bạn.')}</p>
  <p class="err" role="alert">{error}</p>
  {#if rows && rows.length}
    <div class="scroll">
      <table class="tbl">
        <thead>
          <tr>
            <th scope="col" style:width="24%">VPS</th>
            <th scope="col" style:width="12%">{t('Loại key')}</th>
            <th scope="col" style:width="40%">Fingerprint</th>
            <th scope="col" style:width="14%">{t('Tin từ')}</th>
            <th scope="col" style:width="10%"><span class="sr-only">{t('Thao tác')}</span></th>
          </tr>
        </thead>
        <tbody>
          {#each rows as r (r.id)}
            <tr>
              <th scope="row" class="vps">{r.hostName || r.addr}<div class="mono addr">{r.addr}</div></th>
              <td>{keyTypeName(r.type)}</td>
              <td class="mono fp">{r.fingerprint}</td>
              <td class="muted">{fmtDate(r.addedAt)}</td>
              <td><button class="ghost warn del" type="button" aria-label={t('Xóa key của {0}', r.hostName || r.addr)} onclick={() => (del = r)}>{t('Xóa')}</button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {:else if rows}
    <div class="empty"><strong>{t('Chưa tin VPS nào')}</strong><span>{t('Lần đầu kết nối một VPS, Termipug hỏi bạn và ghi dấu vân tay vào đây.')}</span></div>
  {/if}
</main>

{#if del}
  {@const r = del}
  <Confirm
    title={t('Xóa key của {0}?', r.hostName || r.addr)}
    text={t('Lần kết nối sau, Termipug sẽ hỏi lại như lần đầu.')}
    action={t('Xóa')}
    run={async () => {
      await api.DeleteKnownHost(r.id);
      await load();
    }}
    onclose={() => (del = null)}
  />
{/if}

<style>
  .intro { max-width: 640px; }
  .scroll { overflow-x: auto; }
  table { min-width: 820px; }
  .vps { font-weight: 600; }
  .addr { font-size: 12.5px; font-weight: 400; color: var(--text-3); }
  .fp { font-size: 12.5px; overflow-wrap: anywhere; user-select: text; }
  .muted { color: var(--text-3); }
  .del { height: 34px; padding: 0 10px; }
  .empty { display: flex; flex-direction: column; gap: 6px; padding: 24px; border: 1px dashed var(--line-mid); border-radius: var(--r-card); }
  .empty span { color: var(--text-3); }
</style>
