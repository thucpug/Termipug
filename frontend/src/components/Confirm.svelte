<script lang="ts">
  import { errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import Dialog from './Dialog.svelte';

  // Asks before a destructive action. The action runs here so its error shows here.
  let {
    title,
    text,
    action,
    run,
    onclose,
  }: { title: string; text: string; action: string; run: () => Promise<unknown>; onclose: () => void } = $props();

  let busy = $state(false);
  let error = $state('');

  async function go() {
    busy = true;
    error = '';
    try {
      await run();
      onclose();
    } catch (e) {
      error = errText(e);
    } finally {
      busy = false;
    }
  }
</script>

<Dialog {title} {onclose}>
  <p class="lead">{text}</p>
  <p class="err" role="alert">{error}</p>
  <div class="actions">
    <button class="btn danger" type="button" onclick={go} disabled={busy}>{action}</button>
    <button class="btn" type="button" onclick={onclose} disabled={busy}>{t('Hủy')}</button>
  </div>
</Dialog>

<style>
  .actions { display: flex; flex-wrap: wrap; gap: 10px; }
</style>
