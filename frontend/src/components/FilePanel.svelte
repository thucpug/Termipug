<script lang="ts">
  import { untrack } from 'svelte';
  import { api, copyText, errText, on } from '../lib/api';
  import { drag, give } from '../lib/drop.svelte';
  import { t } from '../lib/i18n.svelte';
  import { toast, type Tab } from '../lib/state.svelte';
  import { fmtBytes, fmtSyncTime } from '../lib/text';
  import type { RemoteEntry, RemoteList, UploadEvent } from '../lib/types';
  import Confirm from './Confirm.svelte';
  import Dialog from './Dialog.svelte';
  import FileEditor from './FileEditor.svelte';
  import Icon from './Icon.svelte';
  import Menu, { type MenuItem } from './Menu.svelte';

  // The files of the VPS, next to its terminal. dir is kept by the tab, so the
  // panel opens where it was.
  let { tab, dir = $bindable(), onclose }: { tab: Tab; dir: string; onclose: () => void } = $props();

  const PAGE = 300; // rows drawn at once

  let list = $state.raw<RemoteList | null>(null);
  let loading = $state(false);
  let error = $state('');
  let typed = $state('');
  let rows = $state(PAGE);
  let scrollEl = $state<HTMLDivElement>();
  let naming = $state<{ entry?: RemoteEntry; name: string; error: string; busy: boolean } | null>(null);
  let removing = $state.raw<RemoteEntry | null>(null);
  let editing = $state('');
  let down = $state.raw<UploadEvent | null>(null);

  const online = $derived(tab.state === 'open');
  const pulling = $derived(down?.state === 'running');
  const percent = $derived(down?.total ? Math.min(100, Math.floor((down.done / down.total) * 100)) : 0);
  const path = (name: string) => (dir === '/' ? '' : dir) + '/' + name;

  let asked = 0; // the last directory asked for wins

  async function load(to: string, quiet = false) {
    const n = ++asked;
    loading = !quiet;
    if (!quiet) error = '';
    try {
      const l = await api.ListFiles(tab.sid, to);
      if (n !== asked) return;
      if (l.dir !== list?.dir) {
        rows = PAGE;
        scrollEl?.scrollTo(0, 0);
      }
      list = l;
      dir = typed = l.dir;
      error = '';
    } catch (e) {
      if (n !== asked) return;
      if (!quiet) error = errText(e);
      typed = dir;
    } finally {
      if (n === asked) loading = false;
    }
  }

  // Opened, or connected again.
  $effect(() => {
    if (online) untrack(() => void load(dir));
  });

  $effect(() =>
    on('download:state', (e) => {
      if (e.sid === tab.sid) down = e;
    }),
  );
  $effect(() =>
    on('upload:state', (e) => {
      if (e.sid === tab.sid && e.state === 'done' && online) void load(dir, true);
    }),
  );
  $effect(() => {
    if (down?.state !== 'done' && down?.state !== 'cancelled') return;
    const timer = setTimeout(() => (down = null), 8000);
    return () => clearTimeout(timer);
  });

  function goTyped(e: SubmitEvent) {
    e.preventDefault();
    const to = typed.trim();
    if (to) void load(to.startsWith('/') || to.startsWith('~') ? to : path(to));
  }

  function up() {
    void load(dir.replace(/\/[^/]*$/, '') || '/');
  }

  function open(e: RemoteEntry) {
    if (e.odd) return toast(() => t('Tên này không phải UTF-8 nên app không mở được. Hãy dùng lệnh trong terminal.'));
    if (e.kind === 'dir') void load(path(e.name));
    else if (e.kind === 'file') editing = path(e.name);
  }

  async function download(e: RemoteEntry, zip = false) {
    if (pulling) return toast(() => t('Đang tải về. Đợi xong rồi tải tiếp.'));
    error = '';
    try {
      await (zip ? api.DownloadZip(tab.sid, path(e.name)) : api.Download(tab.sid, path(e.name)));
    } catch (err) {
      error = errText(err);
    }
  }

  async function upload(folder: boolean) {
    error = '';
    try {
      give(`${tab.key}:files`, await api.PickUpload(folder));
    } catch (err) {
      error = errText(err);
    }
  }

  function menu(e: RemoteEntry): MenuItem[] {
    const items: MenuItem[] = [];
    if (e.kind === 'file') items.push({ label: t('Sửa'), run: () => open(e) });
    if (e.kind !== 'other') items.push({ label: t('Tải về'), run: () => void download(e) }, { label: t('Tải về dạng .zip'), run: () => void download(e, true) });
    items.push(
      { label: t('Đổi tên'), run: () => (naming = { entry: e, name: e.name, error: '', busy: false }) },
      {
        label: t('Copy đường dẫn'),
        run: () => {
          const p = path(e.name);
          void copyText(p).then(() => toast(() => t('Đã copy {0}', p)));
        },
      },
      { label: t('Xóa'), danger: true, run: () => (removing = e) },
    );
    return items;
  }

  async function saveName(ev: SubmitEvent) {
    ev.preventDefault();
    if (!naming || naming.busy) return;
    const { entry, name } = naming;
    if (name === entry?.name) return void (naming = null);
    naming.busy = true;
    naming.error = '';
    try {
      if (entry) await api.RenameFile(tab.sid, path(entry.name), name);
      else await api.MakeDir(tab.sid, dir, name);
      naming = null;
      await load(dir, true);
    } catch (e) {
      if (naming) naming.error = errText(e);
    } finally {
      if (naming) naming.busy = false;
    }
  }

  /** The name is selected at first, without its extension. */
  function selectName(el: HTMLInputElement) {
    const dot = el.value.lastIndexOf('.');
    el.setSelectionRange(0, dot > 0 && naming?.entry?.kind !== 'dir' ? dot : el.value.length);
  }
</script>

<aside class="files" aria-label={t('File trên {0}', tab.title)} data-drop="{tab.key}:files">
  <div class="head">
    <h2>{t('File')}</h2>
    {#if online && list}
      <Menu label={t('Tải lên thư mục này')} icon="upload" size={32} items={[{ label: t('Chọn file…'), run: () => void upload(false) }, { label: t('Chọn thư mục…'), run: () => void upload(true) }]} />
    {/if}
    <button class="ghost sq" type="button" aria-label={t('Tạo thư mục')} title={t('Tạo thư mục')} disabled={!online || !list} onclick={() => (naming = { name: '', error: '', busy: false })}><Icon name="newdir" size={16} /></button>
    <button class="ghost sq" type="button" aria-label={t('Về thư mục terminal đang đứng')} title={t('Về thư mục terminal đang đứng')} disabled={!online} onclick={() => load('')}><Icon name="prompt" size={16} /></button>
    <button class="ghost sq" type="button" aria-label={t('Tải lại danh sách')} title={t('Tải lại danh sách')} disabled={!online} onclick={() => load(dir)}><Icon name="refresh" size={15} /></button>
    <button class="ghost sq" type="button" aria-label={t('Đóng bảng file')} title={t('Đóng')} onclick={onclose}><Icon name="close" size={16} /></button>
  </div>
  <form class="where" onsubmit={goTyped}>
    <button class="ghost sq" type="button" aria-label={t('Lên thư mục trên')} title={t('Lên thư mục trên')} disabled={!online || !dir || dir === '/'} onclick={up}><Icon name="up" size={16} /></button>
    <input class="input mono" bind:value={typed} aria-label={t('Đường dẫn')} title={dir} autocomplete="off" spellcheck="false" disabled={!online} />
    {#if loading}<span class="spin busy"></span>{/if}
  </form>
  {#if error}<p class="err msg" role="alert">{error}</p>{/if}

  <div class="scroll" bind:this={scrollEl}>
    {#if list}
      <ul class:old={loading || !online}>
        {#each list.entries.slice(0, rows) as e (e.name)}
          <li>
            <button class="name" type="button" disabled={!online || e.kind === 'other'} title="{e.name}&#10;{e.mode}  {fmtSyncTime(e.mod)}" onclick={() => open(e)}>
              <Icon name={e.kind === 'dir' ? 'folder' : 'file'} size={16} stroke={e.kind === 'dir' ? '#E8B97A' : '#A3A6AE'} />
              <span class="n">{e.name}</span>
              {#if e.link}<span class="link" title={t('Liên kết')}>↪</span>{/if}
              {#if e.kind === 'file'}<span class="size">{fmtBytes(e.size)}</span>{/if}
            </button>
            {#if !e.odd}<Menu label={t('Tải về, đổi tên hoặc xóa {0}', e.name)} size={30} items={menu(e)} />{/if}
          </li>
        {/each}
      </ul>
      {#if !list.entries.length}<p class="none">{t('Thư mục trống. Thả file vào đây để tải lên.')}</p>{/if}
      {#if list.entries.length > rows}
        <button class="btn more" type="button" onclick={() => (rows += PAGE)}>{t('Hiện thêm, còn {0} mục', list.entries.length - rows)}</button>
      {:else if list.more}
        <p class="none">{t('Còn {0} mục không hiện. Hãy xem bằng lệnh trong terminal.', list.more)}</p>
      {/if}
    {:else if !online}
      <p class="none">{t('Đợi VPS kết nối lại.')}</p>
    {/if}
  </div>

  {#if down}
    <div class="down" class:bad={down.state === 'error'} role="status">
      {#if pulling}
        <div class="line" role="progressbar" aria-label={t('Đang tải về')} aria-valuemin="0" aria-valuemax="100" aria-valuenow={percent}><div class:unknown={!down.total} style:width={down.total ? `${percent}%` : undefined}></div></div>
        <span class="text" title={down.name}>{down.message || t('Đang tải về {0}', down.name)}</span>
        <span class="num">{#if down.total}{down.files > 1 ? `${down.filesDone}/${down.files} · ` : ''}{percent}%{:else if down.done}{t('{0} file', down.filesDone)} · {fmtBytes(down.done)}{/if}</span>
        <button class="ghost act" type="button" onclick={() => down && void api.CancelDownload(down.id).catch(() => {})}>{t('Hủy')}</button>
      {:else}
        <span class="text" title={down.message || down.name}>
          {#if down.state === 'done'}{t('Đã tải về {0}', down.name)}{down.message ? `. ${down.message}` : ''}
          {:else if down.state === 'cancelled'}{down.total && down.filesDone ? t('Đã hủy tải về. Có {0} file đã xong.', down.filesDone) : t('Đã hủy tải về.')}
          {:else}{t('Chưa tải xong.')} {down.message}{/if}
        </span>
        <button class="ghost act" type="button" aria-label={t('Đóng')} onclick={() => (down = null)}><Icon name="close" size={14} /></button>
      {/if}
    </div>
  {/if}

  {#if drag.over === `${tab.key}:files`}
    <div class="veil" aria-hidden="true"><span>{online ? t('Thả để tải lên {0}', dir) : t('VPS chưa kết nối, chưa tải lên được')}</span></div>
  {/if}
</aside>

{#if naming}
  <Dialog title={naming.entry ? t('Đổi tên') : t('Tạo thư mục')} onclose={() => (naming = null)}>
    <form class="nform" novalidate onsubmit={saveName}>
      <div class="field">
        <label for="fp-name">{t('Tên')}</label>
        <!-- svelte-ignore a11y_autofocus -->
        <input id="fp-name" class="input mono" autofocus onfocus={(e) => selectName(e.currentTarget)} bind:value={naming.name} autocomplete="off" spellcheck="false" aria-invalid={!!naming.error} aria-describedby="fp-err" />
      </div>
      <p class="err" id="fp-err" role="alert">{naming.error}</p>
      <div class="btns">
        <button class="btn primary" type="submit" disabled={naming.busy}>{naming.entry ? t('Đổi tên') : t('Tạo')}</button>
        <button class="btn" type="button" onclick={() => (naming = null)}>{t('Hủy')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if removing}
  {@const e = removing}
  <Confirm
    title={t('Xóa {0}?', e.name)}
    text={e.link
      ? t('Chỉ xóa liên kết {0}, không đụng tới nơi nó trỏ đến.', path(e.name))
      : e.kind === 'dir'
        ? t('Xóa thư mục {0} trên {1} cùng mọi thứ bên trong. Không hoàn tác được.', path(e.name), tab.title)
        : t('Xóa {0} trên {1}. Không hoàn tác được.', path(e.name), tab.title)}
    action={t('Xóa')}
    run={async () => {
      try {
        await api.DeleteFile(tab.sid, path(e.name));
      } finally {
        void load(dir, true);
      }
    }}
    onclose={() => (removing = null)}
  />
{/if}

{#if editing}
  <FileEditor
    {tab}
    path={editing}
    onclose={() => {
      editing = '';
      if (online) void load(dir, true);
    }}
  />
{/if}

<style>
  .files { position: relative; flex: 0 0 clamp(250px, 32%, 400px); min-width: 0; display: flex; flex-direction: column; background: var(--bg-panel); border-left: 1px solid var(--line); }
  .head { display: flex; align-items: center; gap: 2px; padding: 8px 8px 4px 16px; }
  .head h2 { flex: 1; font-size: 15px; font-weight: 600; }
  .sq { flex: none; display: grid; place-items: center; width: 32px; height: 32px; padding: 0; }
  .where { position: relative; display: flex; align-items: center; gap: 4px; padding: 2px 10px 8px 8px; }
  .where .input { height: 34px; padding: 0 10px; font-size: 12.5px; }
  .busy { position: absolute; right: 20px; color: var(--info); }
  .msg { padding: 2px 16px 8px; overflow-wrap: anywhere; }
  .scroll { flex: 1; min-height: 0; overflow-y: auto; padding: 0 6px 10px 8px; }
  ul { list-style: none; margin: 0; padding: 0; }
  ul.old { opacity: 0.6; }
  li { display: flex; align-items: center; border-radius: 7px; }
  li:hover { background: var(--bg-hover); }
  .name { flex: 1; min-width: 0; display: flex; align-items: center; gap: 9px; height: 32px; padding: 0 8px; border: 0; border-radius: 7px; background: transparent; text-align: left; font-size: 13px; }
  .name :global(svg) { flex: none; }
  .n { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: pre; }
  .link { color: var(--text-4); }
  .size { flex: none; color: var(--text-4); font-size: 12px; font-variant-numeric: tabular-nums; }
  .none { padding: 14px 10px; font-size: 13px; color: var(--text-4); }
  .more { width: 100%; height: 34px; margin-top: 6px; font-size: 13px; }
  .down { position: relative; flex: none; display: flex; align-items: center; gap: 10px; min-height: 40px; padding: 4px 8px 4px 16px; border-top: 1px solid var(--line); font-size: 13px; color: var(--text-2); }
  .down.bad { background: var(--danger-bg); color: var(--danger-fg); }
  .text { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .bad .text { white-space: normal; user-select: text; overflow-wrap: anywhere; }
  .num { flex: none; font-variant-numeric: tabular-nums; color: var(--text-3); }
  .act { flex: none; height: 30px; padding: 0 10px; font-weight: 600; }
  .line { position: absolute; left: 0; right: 0; top: -1px; height: 2px; overflow: hidden; background: var(--line); }
  .line div { height: 2px; background: var(--accent); }
  .line .unknown { width: 30%; animation: go 1.4s ease-in-out infinite; }
  @keyframes go { from { transform: translateX(-100%); } to { transform: translateX(340%); } }
  .veil { position: absolute; inset: 8px; z-index: 40; display: grid; place-items: center; pointer-events: none; border: 1px dashed var(--accent); border-radius: var(--r-card); background: rgb(23 24 28 / 72%); }
  .veil span { max-width: 90%; padding: 10px 14px; border-radius: var(--r-ctl); background: var(--bg-panel); font-weight: 600; overflow-wrap: anywhere; text-align: center; }
  .nform { display: flex; flex-direction: column; gap: 14px; }
  .btns { display: flex; gap: 10px; }
</style>
