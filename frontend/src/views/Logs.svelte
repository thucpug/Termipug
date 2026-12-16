<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import { api, copyText, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { toast } from '../lib/state.svelte';
  import { fmtWhen } from '../lib/text';
  import type { LogView } from '../lib/types';

  type Filter = 'all' | 'session' | 'error' | 'sync';
  const FILTERS = (): { id: Filter; label: string }[] => [
    { id: 'all', label: t('Tất cả') },
    { id: 'session', label: t('Phiên kết nối') },
    { id: 'error', label: t('Lỗi') },
    { id: 'sync', label: t('Đồng bộ và chia sẻ') },
  ];

  let all = $state<LogView[] | null>(null);
  let error = $state('');
  let filter = $state<Filter>('all');
  let selId = $state('');
  let text = $state('');
  let textErr = $state('');
  let loadingText = $state(false);
  let exporting = $state(false);

  const rows = $derived(
    (all ?? []).filter((r) => {
      if (filter === 'session') return r.kind === 'session';
      if (filter === 'error') return !r.ok;
      if (filter === 'sync') return r.kind === 'sync' || r.kind === 'share';
      return true;
    }),
  );
  const sel = $derived(all?.find((r) => r.id === selId));

  $effect(() => {
    api
      .Logs()
      .then((l) => {
        all = l ?? [];
        if (all.length) pick(all[0]);
      })
      .catch((e) => (error = errText(e)));
  });

  let seq = 0;
  async function pick(r: LogView) {
    selId = r.id;
    textErr = '';
    const my = ++seq;
    if (!r.hasOutput) {
      text = '';
      return;
    }
    loadingText = true;
    try {
      const out = await api.ReadLog(r.id);
      if (my === seq) text = out;
    } catch (e) {
      if (my === seq) {
        text = '';
        textErr = errText(e);
      }
    } finally {
      if (my === seq) loadingText = false;
    }
  }

  async function exportLog() {
    if (!sel) return;
    exporting = true;
    try {
      await api.ExportLog(sel.id);
    } catch (e) {
      toast(errText(e));
    } finally {
      exporting = false;
    }
  }

  async function copy() {
    await copyText(text || sel?.result || '');
    toast(() => t('Đã copy nội dung.'));
  }
</script>

<div class="wrap">
  <main class="lmain">
    <h1>{t('Logs')}</h1>
    <div class="chips" role="group" aria-label={t('Lọc logs')}>
      {#each FILTERS() as f (f.id)}
        <button class="chip" type="button" aria-pressed={filter === f.id} onclick={() => (filter = f.id)}>{f.label}</button>
      {/each}
    </div>
    <p class="err" role="alert">{error}</p>
    {#if all && rows.length}
      <div class="scroll">
        <table class="tbl">
          <thead>
            <tr>
              <th scope="col" style:width="25%">{t('Lúc')}</th>
              <th scope="col" style:width="38%">{t('Việc')}</th>
              <th scope="col" style:width="37%">{t('Kết quả')}</th>
            </tr>
          </thead>
          <tbody>
            {#each rows as r (r.id)}
              <tr class:on={r.id === selId}>
                <td class="when">{fmtWhen(r.start)}</td>
                <td><button class="what" type="button" aria-pressed={r.id === selId} onclick={() => pick(r)}>{r.title}</button></td>
                <td class:bad={!r.ok}>{r.result}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else if all}
      <div class="empty"><strong>{all.length ? t('Không có mục nào') : t('Chưa có log nào')}</strong><span>{t('Mỗi lần kết nối, đồng bộ hay chia sẻ sẽ được ghi ở đây.')}</span></div>
    {/if}
  </main>

  {#if sel}
    <section class="detail" aria-label={t('Nội dung đã chọn')}>
      <h2>{sel.title}</h2>
      <span class="meta">{fmtWhen(sel.start)}, {sel.result}{sel.target ? ` · ${sel.target}` : ''}</span>
      <pre class="mono" aria-busy={loadingText}>{#if textErr}{textErr}{:else if sel.hasOutput}{text}{:else}{t('Không ghi nội dung cho mục này.')}{/if}</pre>
      <div class="btns">
        <button class="btn" type="button" onclick={copy} disabled={!sel.hasOutput || !text}><Icon name="copy" size={16} />{t('Copy')}</button>
        <button class="btn" type="button" onclick={exportLog} disabled={!sel.hasOutput || exporting}>{t('Lưu thành file')}</button>
      </div>
    </section>
  {/if}
</div>

<style>
  .wrap { flex: 1; min-width: 0; overflow-y: auto; display: flex; flex-wrap: wrap; align-content: stretch; }
  .lmain { flex: 999 1 440px; min-width: 0; padding: 22px 24px 28px; display: flex; flex-direction: column; gap: 18px; }
  .lmain h1 { font-size: 22px; font-weight: 600; }
  .chips { display: flex; flex-wrap: wrap; gap: 8px; }
  .scroll { overflow-x: auto; }
  table { min-width: 520px; }
  .when { color: var(--text-3); font-variant-numeric: tabular-nums; }
  tr.on td { background: var(--bg-ghost-hover); }
  .what { padding: 4px 0; border: 0; background: transparent; color: var(--text); font-weight: 600; text-align: left; }
  .what:hover { text-decoration: underline; }
  td { color: var(--text-2); }
  td.bad { color: var(--danger); }
  .detail {
    flex: 1 0 min(100%, 430px); width: 0; min-height: 100%; padding: 22px; background: var(--bg-panel); border-left: 1px solid var(--line);
    display: flex; flex-direction: column; gap: 14px;
  }
  .detail h2 { font-size: 18px; font-weight: 600; }
  .meta { color: var(--text-3); }
  pre {
    flex: 1; min-height: 160px; margin: 0; padding: 14px; border-radius: var(--r-box); background: var(--bg-term-pre);
    font-size: 12.5px; line-height: 1.6; white-space: pre-wrap; overflow-wrap: anywhere; overflow-y: auto; user-select: text;
  }
  .btns { display: flex; flex-wrap: wrap; gap: 10px; }
  .empty { display: flex; flex-direction: column; gap: 6px; padding: 24px; border: 1px dashed var(--line-mid); border-radius: var(--r-card); }
  .empty span { color: var(--text-3); }
</style>
