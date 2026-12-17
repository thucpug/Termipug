<script lang="ts">
  import { api, errText } from '../lib/api';
  import { isRdp } from '../lib/distro';
  import { t } from '../lib/i18n.svelte';
  import { app } from '../lib/state.svelte';
  import Dialog from './Dialog.svelte';

  // Pick one of your hosts and add a public key to its authorized_keys.
  let { keyId, keyName, onclose }: { keyId: string; keyName: string; onclose: () => void } = $props();

  const hosts = $derived(app.hosts.filter((h) => !h.readOnly && !isRdp(h)));
  // svelte-ignore state_referenced_locally
  let hostId = $state(hosts[0]?.id ?? '');
  // The key name in bold inside the translated sentence.
  const lead = $derived(t('Thêm public key của {0} vào VPS. Termipug đăng nhập bằng cách đang lưu của host đó để cài, chạy lại không bị trùng.', '\u0001').split('\u0001'));
  let busy = $state(false);
  let error = $state('');
  /** Name of the host the key went onto; empty until done. */
  let done = $state('');

  async function run() {
    if (!hostId) return;
    busy = true;
    error = '';
    done = '';
    try {
      await api.InstallKey(hostId, keyId);
      done = app.hostById(hostId)?.name ?? 'VPS';
    } catch (e) {
      error = errText(e);
    } finally {
      busy = false;
    }
  }
</script>

<Dialog title={t('Cài key lên VPS')} {onclose}>
  <p class="lead">{lead[0]}<strong>{keyName}</strong>{lead[1]}</p>
  {#if hosts.length}
    <div class="field">
      <label for="ik-host">VPS</label>
      <select id="ik-host" class="input" bind:value={hostId} disabled={busy}>
        {#each hosts as h (h.id)}<option value={h.id}>{h.name} ({h.user}@{h.addr})</option>{/each}
      </select>
    </div>
  {:else}
    <p class="note-info">{t('Chưa có host nào. Thêm host trước rồi cài key.')}</p>
  {/if}
  {#if done}<p class="ok" role="status">{t('Đã cài key lên {0}. Từ giờ có thể đổi host này sang đăng nhập bằng key.', done)}</p>{/if}
  <p class="err" role="alert">{error}</p>
  <div class="btns">
    <button class="btn primary" type="button" onclick={run} disabled={busy || !hostId}>{#if busy}<span class="spin"></span>{t('Đang cài…')}{:else}{t('Cài key')}{/if}</button>
    <button class="btn" type="button" onclick={onclose}>{done ? t('Xong') : t('Hủy')}</button>
  </div>
</Dialog>

<style>
  .btns { display: flex; flex-wrap: wrap; gap: 10px; }
  .ok { color: var(--info-text); line-height: 1.5; }
</style>
