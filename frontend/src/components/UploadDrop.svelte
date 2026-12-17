<script lang="ts">
  import { api, errText, on } from '../lib/api';
  import { drag, takeDrops } from '../lib/drop.svelte';
  import { t } from '../lib/i18n.svelte';
  import { app, toast, type Tab } from '../lib/state.svelte';
  import { fmtBytes } from '../lib/text';
  import type { UploadEvent, UploadPlan } from '../lib/types';
  import { shellQuote, toWslPath } from '../lib/wsl';
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';

  // Files dropped on a terminal: the hint while dragging, the question when
  // something needs a decision, and the progress above the footer.
  // filesDir is the directory shown in the file panel, where files can be dropped too.
  let { tab, filesDir = '' }: { tab: Tab; filesDir?: string } = $props();

  let ask = $state.raw<{ paths: string[]; plan: UploadPlan } | null>(null);
  let checking = $state(false);
  let up = $state.raw<UploadEvent | null>(null);
  let dir = $state('');
  let error = $state('');
  let speed = $state(0); // bytes per second

  const running = $derived(up?.state === 'running');
  const percent = $derived(!up ? 0 : up.total ? Math.floor((up.done / up.total) * 100) : up.files ? Math.floor((up.filesDone / up.files) * 100) : 0);
  const SHOWN = 8;

  $effect(() => takeDrops(tab.key, (paths) => void dropped(paths)));
  $effect(() => takeDrops(`${tab.key}:files`, (paths) => void dropped(paths, filesDir)));
  $effect(() => on('upload:state', (e) => e.sid === tab.sid && progress(e)));

  // Good news leaves by itself, errors stay.
  $effect(() => {
    if (!up || (up.state !== 'done' && up.state !== 'cancelled')) return;
    const timer = setTimeout(() => (up = null), up.message ? 10000 : 6000);
    return () => clearTimeout(timer);
  });

  async function dropped(paths: string[], to = '') {
    if (tab.state !== 'open') return toast(() => t('{0} chưa kết nối nên chưa tải lên được.', tab.title));
    if (tab.hostId.startsWith('wsl:')) return tab.paste?.(paths.map((p) => shellQuote(toWslPath(p))).join(' ') + ' '); // it can read them where they are
    if (checking || running || ask) return toast(() => t('Đang tải lên. Đợi xong rồi thả tiếp.'));
    checking = true;
    error = '';
    up = null;
    try {
      const plan = await (to ? api.PrepareUploadTo(tab.sid, paths, to) : api.PrepareUpload(tab.sid, paths));
      if (plan.writable && !plan.guessed && !plan.existing.length) await start(paths, plan, false);
      else ask = { paths, plan };
    } catch (e) {
      error = errText(e);
    } finally {
      checking = false;
    }
  }

  async function start(paths: string[], plan: UploadPlan, overwrite: boolean) {
    dir = plan.dir;
    samples = [];
    speed = 0;
    await api.StartUpload(tab.sid, paths, plan.dir, overwrite);
  }

  async function confirm() {
    if (!ask) return;
    const { paths, plan } = ask;
    ask = null;
    checking = true;
    try {
      await start(paths, plan, plan.existing.length > 0);
    } catch (e) {
      error = errText(e);
    } finally {
      checking = false;
    }
  }

  let samples: { at: number; done: number }[] = [];

  function progress(e: UploadEvent) {
    up = e;
    const at = performance.now();
    samples.push({ at, done: e.done });
    while (samples.length > 2 && at - samples[0].at > 3000) samples.shift();
    const span = at - samples[0].at;
    if (span > 400) speed = ((e.done - samples[0].done) * 1000) / span;
  }

  function close() {
    up = null;
    error = '';
  }
</script>

{#if drag.over === tab.key}
  <div class="veil" aria-hidden="true"><span>{tab.state === 'open' ? tab.hostId.startsWith('wsl:') ? t('Thả để điền đường dẫn') : t('Thả để tải lên VPS') : t('VPS chưa kết nối, chưa tải lên được')}</span></div>
{/if}

{#if error || up?.state === 'error'}
  <div class="bar bad" role="alert">
    <Icon name="warn" size={17} stroke="#F2A184" />
    <span class="text">{t('Không tải lên được.')} {error || up?.message}</span>
    <button class="ghost act" type="button" onclick={close}>{t('Đóng')}</button>
  </div>
{:else if checking && !running}
  <div class="bar" role="status"><span class="spin"></span><span class="text">{t('Đang xem thư mục trên VPS')}</span></div>
{:else if up && running}
  <div class="bar">
    <div class="line" role="progressbar" aria-label={t('Đang tải lên')} aria-valuemin="0" aria-valuemax="100" aria-valuenow={percent}><div style:width="{percent}%"></div></div>
    <span class="spin"></span>
    <span class="text" title={up.name}>{up.message || t('Đang tải lên {0}', up.name)}</span>
    {#if up.files > 1}<span class="num">{t('{0}/{1} file', up.filesDone, up.files)}</span>{/if}
    <span class="num">{percent}%</span>
    {#if speed > 0 && up.done < up.total}<span class="num">{fmtBytes(speed)}/s</span>{/if}
    <button class="ghost act" type="button" onclick={() => up && void api.CancelUpload(up.id).catch(() => {})}>{t('Hủy')}</button>
  </div>
{:else if up}
  <div class="bar" role="status">
    {#if up.state === 'done'}
      <Icon name="check" size={17} stroke="#7CC4D8" />
      <span class="text" title={dir}>{up.files ? t('Đã tải lên {0} file vào {1}', up.files, dir) : t('Đã tạo thư mục trong {0}', dir)}{up.message ? `. ${up.message}` : ''}</span>
    {:else}
      <span class="text">{t('Đã hủy tải lên, trên VPS không có gì thay đổi.')}</span>
    {/if}
    <button class="ghost act" type="button" aria-label={t('Đóng')} onclick={close}><Icon name="close" size={14} /></button>
  </div>
{/if}

<!-- Not while the tab is hidden: a modal nobody sees would block the whole app. -->
{#if ask && app.active === tab.key}
  {@const p = ask.plan}
  <Dialog title={p.writable ? t('Tải lên {0}?', tab.title) : t('Không ghi được vào thư mục này')} onclose={() => (ask = null)}>
    <div class="target">
      <span class="lbl">{t('{0} file, {1}, vào thư mục', p.files, fmtBytes(p.bytes))}</span>
      <span class="mono path">{p.dir}</span>
    </div>
    {#if !p.writable}
      <p class="lead">{t('User đang đăng nhập không có quyền ghi vào đây. Hãy dùng lệnh cd để sang thư mục khác rồi thả lại.')}</p>
      <div class="actions"><button class="btn" type="button" onclick={() => (ask = null)}>{t('Đóng')}</button></div>
    {:else}
      {#if p.guessed}
        <p class="note-info">{t('Không chắc terminal đang ở thư mục nào, ví dụ khi đang trong tmux, sudo hay docker. Hãy xem lại chỗ sẽ tải lên.')}</p>
      {/if}
      {#if p.existing.length}
        <div>
          <p class="lead">{t('Trên VPS đã có:')}</p>
          <ul>
            {#each p.existing.slice(0, SHOWN) as n (n)}<li class="mono">{n}</li>{/each}
            {#if p.existing.length > SHOWN}<li>{t('và {0} mục khác', p.existing.length - SHOWN)}</li>{/if}
          </ul>
        </div>
        <p class="lead">{t('File trùng tên sẽ bị thay. Thư mục trùng tên được gộp, file khác trong đó giữ nguyên.')}</p>
      {/if}
      <div class="actions">
        <button class="btn {p.existing.length ? 'danger' : 'primary'}" type="button" onclick={confirm}>{p.existing.length ? t('Ghi đè') : t('Tải lên')}</button>
        <button class="btn" type="button" onclick={() => (ask = null)}>{t('Hủy')}</button>
      </div>
    {/if}
  </Dialog>
{/if}

<style>
  .veil {
    position: absolute; inset: 10px; z-index: 30; display: grid; place-items: center; pointer-events: none;
    border: 1px dashed var(--accent); border-radius: var(--r-card); background: rgb(23 24 28 / 72%);
  }
  .veil span { padding: 10px 18px; border-radius: var(--r-ctl); background: var(--bg-panel); font-size: 15px; font-weight: 600; }

  .bar {
    position: relative; flex: none; display: flex; align-items: center; gap: 12px; min-height: 40px; padding: 3px 10px 3px 20px;
    background: var(--bg-panel); border-top: 1px solid var(--line); font-size: 13px; color: var(--text-2);
  }
  .bar.bad { background: var(--danger-bg); color: var(--danger-fg); }
  .bar .spin { flex: none; color: var(--info); }
  .text { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .bad .text { white-space: normal; user-select: text; }
  .num { flex: none; font-variant-numeric: tabular-nums; color: var(--text-3); }
  .act { flex: none; display: flex; align-items: center; height: 32px; padding: 0 11px; font-weight: 600; }
  .line { position: absolute; left: 0; right: 0; top: -1px; height: 2px; background: var(--line); }
  .line div { height: 2px; background: var(--accent); }

  .target { display: flex; flex-direction: column; gap: 5px; padding: 12px 14px; border-radius: var(--r-box); background: var(--bg-card); border: 1px solid var(--line-mid); }
  .lbl { font-size: 13px; color: var(--text-3); }
  .path { font-size: 13.5px; overflow-wrap: anywhere; user-select: text; }
  ul { margin: 6px 0 0; padding: 0; max-height: 190px; overflow-y: auto; list-style: none; }
  li { padding: 3px 0; font-size: 13px; overflow-wrap: anywhere; }
  .actions { display: flex; flex-wrap: wrap; gap: 10px; }
</style>
