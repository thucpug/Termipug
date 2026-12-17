<script lang="ts">
  import { onMount } from 'svelte';
  import Sidebar from './components/Sidebar.svelte';
  import SplitLines from './components/SplitLines.svelte';
  import TitleBar from './components/TitleBar.svelte';
  import Toast from './components/Toast.svelte';
  import { errText, initBackend } from './lib/api';
  import { t } from './lib/i18n.svelte';
  import { listenDrops } from './lib/drop.svelte';
  import { lazy } from './lib/lazy';
  import { app, closePanel, markReady, start, switchTab, switchToIndex } from './lib/state.svelte';
  import Hosts from './views/Hosts.svelte';
  import Start from './views/Start.svelte';
  import TerminalTab from './views/TerminalTab.svelte';

  const views = {
    keys: lazy(() => import('./views/SshKey.svelte')),
    known: lazy(() => import('./views/KnownHosts.svelte')),
    logs: lazy(() => import('./views/Logs.svelte')),
    settings: lazy(() => import('./views/Settings.svelte')),
  };

  let fatal = $state('');

  onMount(() => {
    initBackend()
      .then(async (b) => {
        listenDrops();
        await start();
        if (b.mock) (await import('./lib/mock')).applyScenario();
      })
      .catch((e) => (fatal = errText(e)));
  });

  $effect(() => {
    if (app.phase === 'new' || app.phase === 'locked' || (app.phase === 'open' && app.listLoaded)) markReady();
  });

  // App shortcuts. Capture phase, so they win over xterm; Ctrl+W stays with the shell.
  function onKey(e: KeyboardEvent) {
    if (app.phase !== 'open' || e.isComposing || document.querySelector('dialog[open]')) return;
    if (e.ctrlKey && !e.altKey && e.key === 'Tab') {
      e.preventDefault();
      e.stopPropagation();
      switchTab(e.shiftKey ? -1 : 1);
      return;
    }
    if (e.ctrlKey && !e.altKey && !e.shiftKey && /^Digit[1-9]$/.test(e.code)) {
      e.preventDefault();
      e.stopPropagation();
      switchToIndex(Number(e.code.slice(5)));
      return;
    }
    const to = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key];
    if (to && split && e.altKey && !e.ctrlKey && !e.shiftKey) {
      e.preventDefault();
      e.stopPropagation();
      app.active = split.beside(app.active, to[0], to[1]) ?? app.active;
    }
  }

  function onKeyBubble(e: KeyboardEvent) {
    if (e.key !== 'Escape' || e.defaultPrevented) return;
    if (app.active !== 'hosts' || app.panel.kind === 'none') return;
    if (document.querySelector('dialog[open]')) return;
    closePanel();
  }

  // Kept in a fixed order: dragging a tab must not move its terminal in the page,
  // which would reset scrolling and focus.
  const split = $derived(app.splitOf(app.active));
  const terminals = $derived([...app.tabs].sort((a, b) => (a.key < b.key ? -1 : 1)));
</script>

<svelte:window onkeydowncapture={onKey} onkeydown={onKeyBubble} />

<div class="app">
  <TitleBar simple={app.phase !== 'open'} />
  {#if fatal}
    <main class="fatal"><p class="err" role="alert">{t('Không khởi động được: {0}', fatal)}</p></main>
  {:else if app.phase === 'open'}
    <div class="body" style:--foot="{app.footHeight}px">
      <div class="hostsarea" class:hidden={app.active !== 'hosts'}>
        <Sidebar />
        {#if app.view === 'hosts'}
          <Hosts />
        {:else}
          {#await views[app.view]() then M}
            <M.default />
          {:catch e}
            <p class="err pad" role="alert">{errText(e)}</p>
          {/await}
        {/if}
      </div>
      {#each terminals as t (t.key)}
        <TerminalTab tab={t} />
      {/each}
      {#if split}<SplitLines {split} />{/if}
    </div>
  {:else if app.phase === 'new' || app.phase === 'locked'}
    <Start />
  {/if}
  <Toast />
</div>

<style>
  .app { height: 100%; display: flex; flex-direction: column; min-width: 0; }
  .body { position: relative; flex: 1; min-height: 0; display: flex; }
  .hostsarea { flex: 1; min-width: 0; display: flex; }
  .hostsarea.hidden { display: none; }
  .fatal { flex: 1; padding: 40px; }
  .pad { padding: 24px; }
</style>
