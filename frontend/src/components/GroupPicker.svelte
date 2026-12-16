<script lang="ts">
  import { t } from '../lib/i18n.svelte';
  import type { GroupView } from '../lib/types';
  import Icon from './Icon.svelte';

  // Looks like a select, opens a list of checkboxes: a host can be in several groups.
  let { id, groups, value = $bindable() }: { id: string; groups: GroupView[]; value: string[] } = $props();

  let open = $state(false);
  let box: HTMLDivElement;

  const names = $derived(groups.filter((g) => value.includes(g.id)).map((g) => g.name));

  function toggle(g: string) {
    value = value.includes(g) ? value.filter((x) => x !== g) : [...value, g];
  }

  function outside(e: PointerEvent) {
    if (open && !box.contains(e.target as Node)) open = false;
  }

  function key(e: KeyboardEvent) {
    if (e.key !== 'Escape' || !open) return;
    e.preventDefault();
    e.stopPropagation(); // Esc closes the list, not the panel
    open = false;
    document.getElementById(id)?.focus();
  }
</script>

<svelte:window onpointerdown={outside} />

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="gp" bind:this={box} onkeydown={key}>
  <button {id} class="input show" type="button" aria-haspopup="true" aria-expanded={open} title={names.join(', ') || undefined} onclick={() => (open = !open)}>
    <span class="names" class:none={!names.length}>{names.join(', ') || t('Chưa có nhóm')}</span>
    <svg width="10" height="10" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="M2 4l4 4 4-4" /></svg>
  </button>
  {#if open}
    <div class="list" role="group" aria-label={t('Chọn một hoặc nhiều nhóm')}>
      {#each groups as g (g.id)}
        <label>
          <input type="checkbox" checked={value.includes(g.id)} onchange={() => toggle(g.id)} />
          <span class="n">{g.name}</span>
          {#if g.shared}<Icon name="people" size={14} stroke="#7CC4D8" label={t('Đang chia sẻ')} />{/if}
        </label>
      {:else}
        <p>{t('Chưa có nhóm nào. Tạo nhóm ở màn hình Hosts.')}</p>
      {/each}
    </div>
  {/if}
</div>

<style>
  .gp { position: relative; }
  .show { display: flex; align-items: center; justify-content: space-between; gap: 8px; width: 100%; text-align: left; }
  .names { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .none { color: var(--text-4); }
  .show svg { flex: none; }
  .list {
    position: absolute; right: 0; top: calc(100% + 4px); z-index: 20; min-width: max(100%, 200px); max-width: 300px; max-height: 260px; overflow-y: auto; padding: 5px;
    border-radius: var(--r-box); background: #26282e; border: 1px solid var(--line-mid); box-shadow: 0 10px 28px rgb(0 0 0 / 45%);
  }
  label { display: flex; align-items: center; gap: 10px; min-height: 36px; padding: 0 10px; border-radius: var(--r-ghost); cursor: pointer; }
  label:hover { background: var(--bg-ghost-hover); }
  label input { flex: none; width: 17px; height: 17px; margin: 0; accent-color: var(--accent); }
  .n { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  p { padding: 8px 10px; font-size: 13px; color: var(--text-4); }
</style>
