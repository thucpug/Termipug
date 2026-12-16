<script lang="ts">
  import { t } from '../lib/i18n.svelte';
  import { app } from '../lib/state.svelte';
</script>

<div class="toasts" role="status" aria-live="polite">
  {#if app.toast}
    {#key app.toast.id}
      <div class="toast">
        <span>{typeof app.toast.text === 'function' ? app.toast.text() : app.toast.text}</span>
        <button class="ghost" type="button" aria-label={t('Ẩn thông báo')} onclick={() => (app.toast = null)}>
          <svg width="10" height="10" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><path d="M1.5 1.5l9 9M10.5 1.5l-9 9" /></svg>
        </button>
      </div>
    {/key}
  {/if}
</div>

<style>
  .toasts { position: fixed; left: 50%; bottom: 64px; transform: translateX(-50%); z-index: 50; pointer-events: none; }
  .toast {
    pointer-events: auto; display: flex; align-items: center; gap: 10px; max-width: min(560px, calc(100vw - 40px));
    padding: 10px 8px 10px 16px; border-radius: var(--r-box); background: #2b2e35; border: 1px solid var(--line-mid);
    color: var(--text); line-height: 1.45; box-shadow: 0 10px 28px rgba(0, 0, 0, 0.45);
  }
  .toast button { flex: none; display: grid; place-items: center; width: 28px; height: 28px; }
</style>
