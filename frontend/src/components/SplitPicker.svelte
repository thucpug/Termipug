<script lang="ts">
  import { onMount } from 'svelte';
  import { isRdp } from '../lib/distro';
  import { t } from '../lib/i18n.svelte';
  import { app, filterHosts, joinPane, openBeside, type Tab } from '../lib/state.svelte';
  import { fold } from '../lib/text';
  import DistroLogo from './DistroLogo.svelte';

  // What to show next to this terminal: a tab that is open, or a new session.
  let { tab, onclose }: { tab: Tab; onclose: () => void } = $props();

  let query = $state('');
  let input = $state<HTMLInputElement>();
  onMount(() => input?.focus());

  interface Row {
    key: string;
    os: string;
    name: string;
    note: string;
    go: () => void;
  }

  const matches = (s: string) => fold(query.trim()).split(/\s+/).every((w) => fold(s).includes(w));
  const open = $derived<Row[]>(
    app.tabs
      .filter((x) => x !== tab && !app.splitOf(x.key) && matches(`${x.title} ${x.target}`))
      .map((x) => ({ key: x.key, os: (x.hostId && app.hostById(x.hostId)?.os) || x.os, name: x.title, note: x.target, go: () => joinPane(x, tab) })),
  );
  const hosts = $derived<Row[]>([
    ...filterHosts(app.hosts, '', query)
      .filter((h) => !isRdp(h))
      .map((h) => ({ key: h.id, os: h.os, name: h.name, note: `${h.user}@${h.addr}`, go: () => void openBeside(h, tab) })),
    ...app.wsl.filter((d) => matches(`wsl ${d.name}`)).map((d) => ({ key: d.id, os: d.os, name: d.name, note: 'WSL', go: () => void openBeside(d, tab) })),
  ]);

  function pick(r: Row) {
    onclose();
    r.go();
  }

  function key(e: KeyboardEvent) {
    if (e.key !== 'Enter') return;
    e.preventDefault();
    const first = open[0] ?? hosts[0];
    if (first) pick(first);
  }
</script>

{#snippet rows(list: Row[])}
  <ul>
    {#each list as r (r.key)}
      <li>
        <button type="button" onclick={() => pick(r)}>
          <DistroLogo os={r.os} tile={false} size={16} />
          <span class="n">{r.name}</span>
          <span class="a mono">{r.note}</span>
        </button>
      </li>
    {/each}
  </ul>
{/snippet}

<section aria-label={t('Mở cạnh {0}', tab.title)}>
  <input bind:this={input} class="input" bind:value={query} onkeydown={key} aria-label={t('Tìm VPS')} placeholder={t('Tìm VPS')} autocomplete="off" spellcheck="false" />
  <div class="scroll">
    {#if open.length}
      <h2>{t('Tab đang mở')}</h2>
      {@render rows(open)}
    {/if}
    {#if hosts.length}
      <h2>{t('Mở phiên mới')}</h2>
      {@render rows(hosts)}
    {/if}
    {#if !open.length && !hosts.length}<p>{t('Không có VPS nào khớp.')}</p>{/if}
  </div>
</section>

<style>
  section { display: flex; flex-direction: column; gap: 8px; }
  .input { height: 38px; }
  .scroll { max-height: min(380px, calc(100vh - 260px)); overflow-y: auto; }
  h2 { padding: 6px 10px 4px; font-size: 13px; font-weight: 600; color: var(--text-3); }
  ul { list-style: none; margin: 0; padding: 0; }
  li button { width: 100%; display: flex; align-items: center; gap: 10px; height: 36px; padding: 0 10px; border: 0; border-radius: 8px; background: transparent; text-align: left; }
  li button:hover, li button:focus-visible { background: var(--bg-ghost-hover); }
  li button :global(svg) { flex: none; }
  .n { flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 600; }
  .a { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; text-align: right; font-size: 12px; color: var(--text-4); }
  p { padding: 12px 10px; font-size: 13px; color: var(--text-4); }
</style>
