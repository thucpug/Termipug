<script lang="ts">
  import { tick } from 'svelte';
  import { win } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { activeBarKey, app, closeTab, go, moveTab, showTab, type Tab } from '../lib/state.svelte';
  import { sortable } from '../lib/sortable';
  import { themeOf } from '../lib/themes';
  import Confirm from './Confirm.svelte';
  import DistroLogo from './DistroLogo.svelte';
  import Icon from './Icon.svelte';
  import LangSwitch from './LangSwitch.svelte';
  import Pug from './Pug.svelte';

  // The frameless window's title bar: drag region, tabs, sync state, window buttons.
  let { simple = false }: { simple?: boolean } = $props();

  // A function, so the text follows the language.
  const SYNC = (): Record<string, { icon: string; color: string; text: string }> => ({
    off: { icon: 'cloud', color: '#A3A6AE', text: t('Chưa bật đồng bộ') },
    idle: { icon: 'cloudok', color: '#7CC4D8', text: t('Đã đồng bộ') },
    syncing: { icon: 'cloudsync', color: '#7CC4D8', text: t('Đang đồng bộ') },
    offline: { icon: 'cloudoff', color: '#F2A184', text: t('Mất mạng, sẽ đồng bộ sau') },
    error: { icon: 'cloudwarn', color: '#F2A184', text: t('Lỗi đồng bộ') },
    foreign: { icon: 'cloudwarn', color: '#F2A184', text: t('Drive có danh sách khác') },
  });
  const sync = $derived.by(() => {
    const all = SYNC();
    return all[app.sync.state] ?? all.off;
  });

  function osOf(tab: Tab): string {
    return (tab.hostId && app.hostById(tab.hostId)?.os) || tab.os;
  }

  const current = $derived(activeBarKey());

  /** The terminals of a tab. */
  function panes(tab: Tab): Tab[] {
    return app.splitOf(tab.key)?.panes.map((k) => app.tabs.find((x) => x.key === k)!) ?? [tab];
  }

  let closing = $state.raw<Tab[] | null>(null);

  function close(tab: Tab) {
    const all = panes(tab);
    if (all.length > 1) closing = all;
    else closeTab(tab);
  }

  function attention(tab: Tab): string {
    if (tab.state === 'lost') return t('Mất kết nối');
    if (tab.state === 'hostkey' || tab.state === 'hostkey-changed' || tab.state === 'password') return t('Cần bạn trả lời');
    return '';
  }

  function dbl(e: MouseEvent) {
    if ((e.target as HTMLElement).closest('button, a, input, [role="tab"]')) return;
    win.toggleMaximise();
  }

  const sort = {
    start: (i: number) => showTab(app.bar[i].key),
    move: (from: number, to: number) => moveTab(app.bar[from].key, to - from),
  };

  function tabKey(e: KeyboardEvent) {
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
    if (e.ctrlKey && e.shiftKey) {
      const key = current;
      if (moveTab(key, e.key === 'ArrowRight' ? 1 : -1)) void tick().then(() => document.getElementById(`tab-${key}`)?.focus());
      e.preventDefault();
      return;
    }
    const keys = ['hosts', ...app.bar.map((x) => x.key)];
    const i = keys.indexOf(current);
    const n = keys[(i + (e.key === 'ArrowRight' ? 1 : -1) + keys.length) % keys.length];
    showTab(n);
    e.preventDefault();
    document.getElementById(`tab-${n}`)?.focus();
  }
</script>

<!-- Double click to maximise is a mouse shortcut; the Phóng to button does the same. -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<header ondblclick={dbl}>
  <div class="brand"><Pug size={24} /> Termipug</div>

  {#if !simple}
    <div
      class="tabs"
      use:sortable={sort}
      data-axis="x"
      role="tablist"
      aria-label={t('Tab đang mở')}
      tabindex="-1"
      onkeydown={tabKey}
    >
      <button
        id="tab-hosts"
        class="tab first"
        class:on={app.active === 'hosts'}
        role="tab"
        aria-selected={app.active === 'hosts'}
        tabindex={app.active === 'hosts' ? 0 : -1}
        onclick={() => (app.active === 'hosts' ? go('hosts') : (app.active = 'hosts'))}>{t('Hosts')}</button
      >
      {#each app.bar as tab (tab.key)}
        {@const on = current === tab.key}
        {@const all = panes(tab)}
        {@const att = all.map(attention).find(Boolean)}
        <div class="tab term" class:on data-sort style:background={on && tab.state === 'open' ? themeOf(app.settings?.termTheme).background : undefined}>
          <button
            id="tab-{tab.key}"
            class="tab-main"
            role="tab"
            aria-selected={on}
            tabindex={on ? 0 : -1}
            title={all.map((x) => x.target).join('\n')}
            onclick={() => (on || showTab(tab.key))}
            onauxclick={(e) => e.button === 1 && close(tab)}
          >
            <DistroLogo os={osOf(tab)} tile={false} size={14} />
            <span class="name">{tab.title}</span>
            {#if all.length > 1}<span class="more" title={t('{0} ô trong tab này', all.length)}>+{all.length - 1}</span>{/if}
            {#if att}<span class="dot" title={att}><span class="sr-only">{att}</span></span>{/if}
          </button>
          <button class="ghost x" type="button" data-nodrag aria-label={t('Đóng tab {0}', tab.title)} onclick={() => close(tab)}>
            <svg width="10" height="10" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><path d="M1.5 1.5l9 9M10.5 1.5l-9 9" /></svg>
          </button>
        </div>
      {/each}
      {#if app.active !== 'hosts'}
        <button
          class="tab plus"
          type="button"
          aria-label={t('Mở host khác')}
          onclick={() => {
            go('hosts');
            app.focusSearch++;
          }}><Icon name="plus" size={14} width={2.2} /></button
        >
      {/if}
    </div>

    {#if app.phase === 'open'}
      <button class="ghost sync" type="button" title={app.sync.message || undefined} onclick={() => go('settings')}>
        {#if app.sync.state === 'syncing'}<span class="spin" style:color={sync.color}></span>{:else}<Icon name={sync.icon} size={16} stroke={sync.color} />{/if}
        {sync.text}
      </button>
    {/if}
  {:else}
    <div class="fill"></div>
  {/if}

  <LangSwitch />

  <div class="winbtns">
    <button class="win" type="button" aria-label={t('Thu nhỏ')} onclick={win.minimise}>
      <svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" aria-hidden="true"><path d="M1 6h10" /></svg>
    </button>
    <button class="win" type="button" aria-label={t('Phóng to')} onclick={win.toggleMaximise}>
      <svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" aria-hidden="true"><rect x="1.5" y="1.5" width="9" height="9" /></svg>
    </button>
    <button class="win" type="button" aria-label={t('Đóng')} onclick={win.quit}>
      <svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" aria-hidden="true"><path d="M1.5 1.5l9 9M10.5 1.5l-9 9" /></svg>
    </button>
  </div>
</header>

{#if closing}
  {@const all = closing}
  <Confirm
    title={t('Đóng cả {0} terminal?', all.length)}
    text={t('Tab này đang mở {0}. Muốn đóng một ô thì bấm dấu ✕ trên ô đó.', all.map((x) => x.title).join(', '))}
    action={t('Đóng tất cả')}
    run={async () => {
      for (const x of all) closeTab(x);
    }}
    onclose={() => (closing = null)}
  />
{/if}

<style>
  header {
    --wails-draggable: drag;
    flex: none; display: flex; align-items: center; height: var(--h-header);
    background: var(--bg-header); padding-left: 14px; gap: 14px; user-select: none;
  }
  header :global(button), header :global(a) { --wails-draggable: no-drag; }
  .brand { display: flex; align-items: center; gap: 9px; font-weight: 600; font-size: 14px; white-space: nowrap; }
  .fill { flex: 1; }
  .tabs { display: flex; align-self: stretch; align-items: flex-end; gap: 2px; flex: 1; min-width: 0; overflow: hidden; }
  .tab {
    display: flex; align-items: center; height: 36px; border: 0; border-radius: 8px 8px 0 0;
    background: transparent; color: var(--text-3); white-space: nowrap; flex: none;
  }
  .tab:hover { color: var(--text); background: var(--bg-hover); }
  .tab.on { background: var(--bg); color: var(--text); font-weight: 600; }
  .tab.first { padding: 0 16px; }
  .tab.plus { display: grid; place-items: center; width: 36px; padding: 0; }
  .tab.term { padding: 0 5px 0 0; gap: 2px; min-width: 0; flex: 0 1 auto; }
  .tab-main {
    display: flex; align-items: center; gap: 8px; height: 36px; min-width: 0; padding: 0 9px 0 14px;
    border: 0; background: transparent; color: inherit; font-weight: inherit; border-radius: 8px 8px 0 0;
  }
  .tab:global(.dragging) { position: relative; z-index: 1; box-shadow: 0 2px 10px rgb(0 0 0 / 45%); }
  .tab:global(.dragging) .tab-main { cursor: grabbing; }
  .tab-main:focus-visible { outline-offset: -2px; }
  .name { overflow: hidden; text-overflow: ellipsis; max-width: 180px; }
  .more { flex: none; padding: 0 6px; border-radius: 6px; background: var(--bg-seg-on); color: var(--text-2); font-size: 12px; line-height: 18px; }
  .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--danger); flex: none; }
  .x { display: none; place-items: center; width: 26px; height: 26px; padding: 0; flex: none; }
  .tab.term.on .x { display: grid; }
  .tab.term:not(.on) { padding-right: 0; }
  .tab.term:not(.on) .tab-main { padding-right: 14px; }
  .sync { display: flex; align-items: center; gap: 7px; height: 32px; padding: 0 10px; font-size: 13px; white-space: nowrap; flex: none; }
  .winbtns { display: flex; align-self: stretch; flex: none; }
  .win { width: 44px; border: 0; background: transparent; color: var(--text-3); display: grid; place-items: center; }
  .win:hover { background: var(--bg-ghost-hover); color: #fff; }
  .win:focus-visible { outline-offset: -2px; }
</style>
