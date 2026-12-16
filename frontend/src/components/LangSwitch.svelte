<script lang="ts">
  import { chooseLang } from '../lib/state.svelte';
  import { lang, t, type Lang } from '../lib/i18n.svelte';

  // EN | VI in the title bar. The whole app follows at once. Each language is named
  // in itself, never translated (escaped so the i18n check does not ask for it).
  const OPTIONS: { id: Lang; short: string; name: string }[] = [
    { id: 'en', short: 'EN', name: 'English' },
    { id: 'vi', short: 'VI', name: 'Ti\u1ebfng Vi\u1ec7t' },
  ];
</script>

<div class="langs" role="group" aria-label={t('Ngôn ngữ')}>
  {#each OPTIONS as o (o.id)}
    <button type="button" aria-pressed={lang() === o.id} aria-label={o.name} title={o.name} onclick={() => chooseLang(o.id)}>{o.short}</button>
  {/each}
</div>

<style>
  .langs { flex: none; display: flex; padding: 2px; border-radius: 8px; background: var(--bg-card); }
  button { height: 24px; min-width: 30px; padding: 0 7px; border: 0; border-radius: 6px; background: transparent; color: var(--text-4); font-size: 12px; font-weight: 600; }
  button:hover { color: var(--text); }
  button[aria-pressed='true'] { background: var(--bg-seg-on); color: var(--text); }
</style>
