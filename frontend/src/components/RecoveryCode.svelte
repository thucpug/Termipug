<script lang="ts">
  import { api, copyText, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { toast } from '../lib/state.svelte';
  import { codeLines } from '../lib/text';
  import Icon from './Icon.svelte';

  // Shows a recovery code once, with copy, save to file and "I kept it".
  let {
    code,
    action,
    ondone,
    heading = true,
  }: { code: string; action: string; ondone: () => void; heading?: boolean } = $props();

  let kept = $state(false);
  let error = $state('');
  let saving = $state(false);

  async function copy() {
    await copyText(code);
    toast(() => t('Đã copy mã khôi phục.'));
  }

  async function save() {
    saving = true;
    error = '';
    try {
      await api.SaveRecoveryFile(code);
    } catch (e) {
      error = errText(e);
    } finally {
      saving = false;
    }
  }
</script>

{#if heading}
  <div class="head">
    <h1>{t('Cất mã khôi phục')}</h1>
    <p>{t('Quên mật khẩu chính thì đây là cách duy nhất để mở lại danh sách. Mã chỉ hiện một lần.')}</p>
  </div>
{:else}
  <p class="lead">{t('Quên mật khẩu chính thì đây là cách duy nhất để mở lại danh sách. Mã chỉ hiện một lần, mã cũ hết hiệu lực.')}</p>
{/if}
<div class="code mono" aria-label={t('Mã khôi phục')}>
  {#each codeLines(code) as l, i (i)}<div>{l}</div>{/each}
</div>
<div class="btns">
  <button class="btn" type="button" onclick={copy}><Icon name="copy" size={16} />{t('Copy')}</button>
  <button class="btn" type="button" onclick={save} disabled={saving}>{t('Lưu thành file')}</button>
</div>
<p class="err" role="alert">{error}</p>
<label class="check" for="kept"><input id="kept" type="checkbox" bind:checked={kept} /><span>{t('Tôi đã cất mã ở nơi an toàn')}</span></label>
<div class="btns">
  <button class="btn primary" type="button" disabled={!kept} onclick={ondone}>{action}</button>
</div>

<style>
  .head { display: flex; flex-direction: column; gap: 8px; }
  .head h1 { font-size: 26px; font-weight: 600; line-height: 1.25; }
  .head p { font-size: 15px; line-height: 1.55; color: var(--text-2); }
  .code {
    font-size: 21px; line-height: 1.7; letter-spacing: 0.02em; padding: 18px 20px; border-radius: var(--r-card);
    background: var(--bg-card); border: 1px solid var(--line-mid); user-select: all; overflow-wrap: anywhere;
  }
  .btns { display: flex; flex-wrap: wrap; gap: 10px; }
</style>
