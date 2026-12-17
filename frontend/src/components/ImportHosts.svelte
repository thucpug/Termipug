<script lang="ts">
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { loadList, toast } from '../lib/state.svelte';
  import Dialog from './Dialog.svelte';
  import PasswordInput from './PasswordInput.svelte';

  // Asks for the password of a file chosen with PickImport and adds its hosts.
  let { file, onclose }: { file: string; onclose: () => void } = $props();

  let pw = $state('');
  let busy = $state(false);
  let error = $state('');

  async function go(e: SubmitEvent) {
    e.preventDefault();
    if (!pw) {
      error = t('Nhập mật khẩu.');
      return;
    }
    busy = true;
    error = '';
    try {
      const r = await api.ImportHosts(pw);
      await loadList();
      onclose();
      toast(
        () =>
          t('Đã thêm {0} VPS.', r.added) +
          (r.known ? ' ' + t('{0} VPS đã có sẵn nên giữ nguyên.', r.known) : '') +
          (r.skipped ? ' ' + t('{0} VPS trong file không hợp lệ nên bỏ qua.', r.skipped) : ''),
      );
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }
</script>

<Dialog title={t('Nhập VPS từ file')} {onclose}>
  <form novalidate onsubmit={go}>
    <p class="file mono">{file}</p>
    <div class="field">
      <label for="im-pw">{t('Mật khẩu của file')}</label>
      <PasswordInput id="im-pw" bind:value={pw} autofocus invalid={!!error} describedby="im-err" />
      <span class="hint">{t('Người xuất file đã đặt mật khẩu này. Nó khác mật khẩu chính của bạn.')}</span>
    </div>
    <p class="err" id="im-err" role="alert">{error}</p>
    <div class="btns">
      <button class="btn primary" type="submit" disabled={busy}>{#if busy}<span class="spin"></span>{/if}{t('Nhập VPS')}</button>
      <button class="btn" type="button" onclick={onclose}>{t('Hủy')}</button>
    </div>
  </form>
</Dialog>

<style>
  form { display: flex; flex-direction: column; gap: 14px; }
  .file { font-size: 13px; color: var(--text-3); overflow-wrap: anywhere; }
  .hint { font-size: 13px; color: var(--text-4); }
  .btns { display: flex; gap: 10px; }
</style>
