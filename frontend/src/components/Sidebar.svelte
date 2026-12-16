<script lang="ts">
  import { copyText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { app, go, toast, type View } from '../lib/state.svelte';
  import { fmtMonth, keyTypeName, shortFp } from '../lib/text';
  import Icon from './Icon.svelte';

  const NAV: { view: View; label: string; icon: string }[] = $derived([
    { view: 'hosts', label: t('Hosts'), icon: 'hosts' },
    { view: 'keys', label: t('SSH Key'), icon: 'key' },
    { view: 'known', label: t('Known Hosts'), icon: 'shield' },
    { view: 'logs', label: t('Logs'), icon: 'clock' },
    { view: 'settings', label: t('Cài đặt'), icon: 'sliders' },
  ]);

  const mk = $derived(app.machineKey);

  async function copyFp() {
    if (!mk) return;
    await copyText(mk.sha256);
    toast(() => t('Đã copy fingerprint.'));
  }
</script>

<aside>
  <nav aria-label={t('Menu chính')}>
    {#each NAV as n (n.view)}
      {@const on = app.view === n.view}
      <button class="nav" class:on type="button" aria-current={on ? 'page' : undefined} onclick={() => go(n.view)}>
        <Icon name={n.icon} size={18} stroke={on ? '#E8B97A' : 'currentColor'} />{n.label}
      </button>
    {/each}
  </nav>

  {#if mk}
  <section aria-label={t('Key của máy này')} class="mk">
    {#if mk.exists}
      <div class="mk-head">
        <span class="mk-title">{t('Key máy này')}</span>
        <button class="ghost cp" type="button" aria-label={t('Copy fingerprint')} onclick={copyFp}><Icon name="copy" size={15} /></button>
      </div>
      <div class="fp mono">{shortFp(mk.sha256)}</div>
      <div class="meta">{mk.createdAt ? t('{0}, tạo {1}', keyTypeName(mk.type), fmtMonth(mk.createdAt)) : keyTypeName(mk.type)}</div>
    {:else}
      <span class="mk-title">{t('Key máy này')}</span>
      <span class="none">{t('Máy này chưa có key.')}</span>
      <button class="linkbtn mklink" type="button" onclick={() => go('keys')}>{t('Tạo key')}</button>
    {/if}
  </section>
  {/if}
</aside>

<style>
  aside {
    flex: 0 0 var(--sidebar-w); width: var(--sidebar-w); display: flex; flex-direction: column; justify-content: space-between;
    gap: 24px; padding: 16px 12px; border-right: 1px solid var(--line-soft); overflow-y: auto;
  }
  nav { display: flex; flex-direction: column; gap: 3px; }
  .nav {
    display: flex; align-items: center; gap: 12px; height: 40px; padding: 0 12px; border: 0; border-radius: 8px;
    background: transparent; color: var(--text-2); text-align: left;
  }
  .nav:hover { background: var(--bg-hover); }
  .nav.on { background: var(--bg-nav-on); color: var(--text); font-weight: 600; }
  .mk { display: flex; flex-direction: column; gap: 6px; padding: 12px; border: 1px solid var(--line); border-radius: var(--r-box); }
  .mk-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .mk-title { font-weight: 600; font-size: 13px; }
  .cp { display: grid; place-items: center; width: 30px; height: 30px; padding: 0; }
  .fp { font-size: 12px; line-height: 1.5; color: var(--text-3); overflow-wrap: anywhere; }
  .meta { font-size: 12px; color: var(--text-5); }
  .none { font-size: 13px; color: var(--text-3); }
  .mklink { align-self: flex-start; font-size: 13px; }
</style>
