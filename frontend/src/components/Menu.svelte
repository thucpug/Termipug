<script lang="ts" module>
  export interface MenuItem {
    label: string;
    run?: () => void;
    /** Opens these items in place of the current ones. */
    sub?: MenuItem[];
    danger?: boolean;
    current?: boolean;
    /** Stays open after a click, for things to tick. */
    keep?: boolean;
  }
</script>

<script lang="ts">
  import { tick } from 'svelte';
  import { t } from '../lib/i18n.svelte';
  import Icon from './Icon.svelte';

  // The ⋯ button and its popup menu. Arrow keys move, Esc closes and returns focus.
  let { label, items, size = 34, icon = '' }: { label: string; items: MenuItem[]; size?: number; icon?: string } = $props();

  let open = $state(false);
  let stack = $state<number[]>([]); // positions of the opened submenus
  let btn: HTMLButtonElement;
  let box = $state<HTMLDivElement>();
  let up = $state(false);

  const list = $derived(stack.reduce<MenuItem[]>((l, i) => l[i]?.sub ?? [], items));

  async function show() {
    stack = [];
    const r = btn.getBoundingClientRect();
    up = window.innerHeight - r.bottom < 260;
    open = true;
    await tick();
    focusItem(0);
  }

  function hide(refocus = true) {
    open = false;
    stack = [];
    if (refocus) btn.focus();
  }

  function focusItem(i: number) {
    const els = box?.querySelectorAll<HTMLButtonElement>('[role^="menuitem"]');
    if (!els?.length) return;
    els[(i + els.length) % els.length].focus();
  }

  async function pick(it: MenuItem) {
    if (it.sub) {
      stack = [...stack, list.indexOf(it)];
      await tick();
      focusItem(0);
      return;
    }
    if (!it.keep) hide();
    it.run?.();
  }

  async function back() {
    stack = stack.slice(0, -1);
    await tick();
    focusItem(0);
  }

  function onkey(e: KeyboardEvent) {
    const els = [...(box?.querySelectorAll<HTMLButtonElement>('[role^="menuitem"]') ?? [])];
    const i = els.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === 'ArrowDown') { e.preventDefault(); focusItem(i + 1); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); focusItem(i - 1); }
    else if (e.key === 'Home') { e.preventDefault(); focusItem(0); }
    else if (e.key === 'End') { e.preventDefault(); focusItem(-1); }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); if (stack.length) back(); else hide(); }
    else if (e.key === 'Tab') hide(false);
  }

  function outside(e: PointerEvent) {
    if (!open) return;
    const t = e.target as Node;
    if (box?.contains(t) || btn.contains(t)) return;
    hide(false);
  }
</script>

<svelte:window onpointerdown={outside} />

<div class="wrap">
  <button
    bind:this={btn}
    class="ghost more"
    type="button"
    aria-label={label}
    title={icon ? label : undefined}
    aria-haspopup="menu"
    aria-expanded={open}
    style:width="{size}px"
    style:height="{size}px"
    onclick={() => (open ? hide() : show())}
  >
    {#if icon}<Icon name={icon} size={16} />{:else}<svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="5" cy="12" r="1.9" /><circle cx="12" cy="12" r="1.9" /><circle cx="19" cy="12" r="1.9" /></svg>{/if}
  </button>
  {#if open}
    <div bind:this={box} class="menu" class:up role="menu" aria-label={label} tabindex="-1" onkeydown={onkey}>
      {#if stack.length}
        <button role="menuitem" type="button" class="item back" onclick={back}><Icon name="back" size={14} />{t('Quay lại')}</button>
      {/if}
      {#each list as it (it.label)}
        <button role={it.keep ? 'menuitemcheckbox' : 'menuitem'} aria-checked={it.keep ? !!it.current : undefined} type="button" class="item" class:danger={it.danger} aria-current={(!it.keep && it.current) || undefined} onclick={() => pick(it)}>
          {#if it.keep}<span class="box" class:on={it.current}>{#if it.current}<Icon name="check" size={12} width={3} />{/if}</span><span class="grow">{it.label}</span>
          {:else}<span>{it.label}</span>{#if it.current}<Icon name="check" size={14} />{/if}{/if}
          {#if it.sub}<span class="chev" aria-hidden="true">›</span>{/if}
        </button>
      {/each}
    </div>
  {/if}
</div>

<style>
  .wrap { position: relative; }
  .more { display: grid; place-items: center; padding: 0; }
  .menu {
    position: absolute; right: 0; top: calc(100% + 4px); z-index: 30; min-width: 190px; max-height: 300px; overflow-y: auto;
    padding: 5px; border-radius: var(--r-box); background: #26282e; border: 1px solid var(--line-mid);
    box-shadow: 0 10px 28px rgba(0, 0, 0, 0.45); display: flex; flex-direction: column;
  }
  .menu.up { top: auto; bottom: calc(100% + 4px); }
  .item {
    display: flex; align-items: center; justify-content: space-between; gap: 12px;
    height: 34px; padding: 0 10px; border: 0; border-radius: var(--r-ghost);
    background: transparent; color: var(--text); text-align: left; white-space: nowrap;
  }
  .item:hover, .item:focus-visible { background: var(--bg-ghost-hover); outline: none; }
  .item:focus-visible { box-shadow: inset 0 0 0 2px var(--accent); }
  .item.danger { color: var(--danger); }
  .item.back { justify-content: flex-start; gap: 6px; color: var(--text-3); }
  .box { flex: none; display: grid; place-items: center; width: 16px; height: 16px; border: 1px solid var(--line-on); border-radius: 4px; }
  .box.on { background: var(--accent); border-color: var(--accent); color: var(--on-accent); }
  .grow { flex: 1; overflow: hidden; text-overflow: ellipsis; }
  .chev { color: var(--text-4); }
</style>
