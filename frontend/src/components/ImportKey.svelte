<script lang="ts">
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import type { KeyView } from '../lib/types';
  import PasswordInput from './PasswordInput.svelte';

  // Name + passphrase, then Go opens the file picker. An empty id means the user cancelled.
  let { ondone, oncancel }: { ondone: (k: KeyView) => void; oncancel: () => void } = $props();

  let name = $state('');
  let pass = $state('');
  let busy = $state(false);
  let error = $state('');

  async function pick() {
    busy = true;
    error = '';
    try {
      const k = await api.ImportKey(name.trim(), pass);
      if (k.id) ondone(k);
    } catch (e) {
      error = errText(e);
    } finally {
      busy = false;
      pass = '';
    }
  }
</script>

<div class="imp">
  <div class="row">
    <div class="field">
      <label for="ik-name">{t('Tên key')}</label>
      <input id="ik-name" class="input" bind:value={name} placeholder={t('Ví dụ: Key nhóm Game')} autocomplete="off" disabled={busy} />
    </div>
    <div class="field">
      <label for="ik-pass">{t('Mật khẩu của key (nếu có)')}</label>
      <PasswordInput id="ik-pass" bind:value={pass} disabled={busy} />
    </div>
  </div>
  <p class="err" role="alert">{error}</p>
  <div class="btns">
    <button class="btn" type="button" onclick={pick} disabled={busy}>{busy ? t('Đang chờ chọn file…') : t('Chọn file key…')}</button>
    <button class="ghost cancel" type="button" onclick={oncancel} disabled={busy}>{t('Hủy')}</button>
  </div>
</div>

<style>
  .imp { display: flex; flex-direction: column; gap: 12px; padding: 14px; border-radius: var(--r-box); background: var(--bg); border: 1px solid var(--line); }
  .row { flex-wrap: wrap; }
  .row > .field { flex: 1 1 180px; }
  .btns { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
  .cancel { height: 42px; padding: 0 12px; }
</style>
