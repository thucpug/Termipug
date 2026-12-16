<script lang="ts">
  import { t } from '../lib/i18n.svelte';
  import { app, saveSettings } from '../lib/state.svelte';
  import { THEMES, themeOf } from '../lib/themes';

  // Terminal colour schemes as small previews. Picking one applies it at once.
  const current = $derived(themeOf(app.settings?.termTheme).id);
</script>

<div class="themes" role="group" aria-label={t('Tone màu terminal')}>
  {#each THEMES as th (th.id)}
    <button class="theme" type="button" aria-pressed={current === th.id} onclick={() => saveSettings({ termTheme: th.id })}>
      <span class="pv mono" style:background={th.background} style:color={th.foreground} aria-hidden="true">
        <span><b style:color={th.normal[2]}>root</b>:<b style:color={th.normal[4]}>~</b># ls</span>
        <span class="dots">{#each th.normal.slice(1, 7) as col (col)}<i style:background={col}></i>{/each}</span>
      </span>
      <span class="tn">{th.name}</span>
    </button>
  {/each}
</div>

<style>
  .themes { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; width: 100%; max-width: 520px; }
  .theme {
    display: flex; flex-direction: column; padding: 0; overflow: hidden; text-align: left;
    border: 1px solid var(--line-input); border-radius: var(--r-box); background: transparent; color: var(--text-2);
  }
  .theme:hover { border-color: var(--line-on); color: var(--text); }
  .theme[aria-pressed='true'] { border-color: var(--accent); box-shadow: 0 0 0 1px var(--accent); color: var(--text); font-weight: 600; }
  .pv { display: flex; flex-direction: column; gap: 9px; padding: 10px 12px; font-size: 12.5px; font-weight: 400; }
  .dots { display: flex; gap: 5px; }
  .dots i { width: 11px; height: 11px; border-radius: 50%; }
  .tn { padding: 7px 12px; font-size: 13px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
</style>
