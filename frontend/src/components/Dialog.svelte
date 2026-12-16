<script lang="ts">
  import type { Snippet } from 'svelte';
  import { t } from '../lib/i18n.svelte';
  import Icon from './Icon.svelte';

  // A small modal on top of everything (native <dialog>: focus trap, Esc to close).
  let {
    title,
    onclose,
    children,
    width = 440,
  }: { title: string; onclose: () => void; children: Snippet; width?: number } = $props();

  let el: HTMLDialogElement;
  $effect(() => {
    el.showModal();
    return () => el.close();
  });
</script>

<dialog
  bind:this={el}
  aria-labelledby="dlg-title"
  style:width="min({width}px, calc(100vw - 32px))"
  oncancel={(e) => {
    e.preventDefault();
    onclose();
  }}
>
  <div class="head">
    <h2 id="dlg-title">{title}</h2>
    <button class="ghost icon-btn" type="button" aria-label={t('Đóng')} onclick={onclose}><Icon name="close" size={17} /></button>
  </div>
  {@render children()}
</dialog>

<style>
  dialog {
    max-height: calc(100vh - 64px); overflow-y: auto;
    padding: 18px 22px 22px; border: 1px solid var(--line); border-radius: var(--r-card);
    background: var(--bg-panel); color: var(--text);
    display: flex; flex-direction: column; gap: 15px;
  }
  dialog:not([open]) { display: none; }
  dialog::backdrop { background: rgba(8, 9, 11, 0.6); }
  .head { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
  h2 { font-size: 18px; font-weight: 600; }
</style>
