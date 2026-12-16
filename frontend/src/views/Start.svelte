<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import Pug from '../components/Pug.svelte';
  import RecoveryCode from '../components/RecoveryCode.svelte';
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { app, enterOpen } from '../lib/state.svelte';

  // Opening screens: choose (new), set the master password, keep the recovery code, unlock.
  let step = $state<'choose' | 'pass' | 'code'>('choose');

  // choose
  let googleBusy = $state(false);
  let chooseErr = $state('');
  let notFound = $state('');

  // pass
  let p1 = $state('');
  let p2 = $state('');
  let remember = $state(true);
  let passErr = $state('');
  let p2Err = $state('');
  let busy = $state(false);
  let code = $state('');

  // unlock
  let secret = $state('');
  let recovery = $state(false);
  let unlockErr = $state('');

  async function google() {
    googleBusy = true;
    chooseErr = '';
    notFound = '';
    try {
      const r = await api.GoogleRestore();
      if (r.found) {
        app.restoreEmail = r.email;
        app.phase = 'locked';
      } else {
        notFound = r.email;
      }
    } catch (e) {
      chooseErr = errText(e);
    } finally {
      googleBusy = false;
    }
  }

  async function create() {
    passErr = '';
    p2Err = '';
    if (!p1) {
      passErr = t('Nhập mật khẩu chính.');
      return;
    }
    if (p1 !== p2) {
      p2Err = t('Hai lần nhập chưa giống nhau.');
      return;
    }
    busy = true;
    try {
      code = await api.CreateVault(p1, remember);
      p1 = '';
      p2 = '';
      step = 'code';
    } catch (e) {
      passErr = errText(e);
    } finally {
      busy = false;
    }
  }

  async function unlock() {
    if (!secret) {
      unlockErr = recovery ? t('Nhập mã khôi phục.') : t('Nhập mật khẩu chính.');
      return;
    }
    busy = true;
    unlockErr = '';
    try {
      await api.Unlock(secret, recovery, remember);
      secret = '';
      await enterOpen();
    } catch (e) {
      unlockErr = errText(e);
    } finally {
      busy = false;
    }
  }

  async function enter() {
    code = '';
    await enterOpen();
  }
</script>

<main class="start">
  <div class="box">
    {#if app.phase === 'locked'}
      <Pug size={68} />
      <div class="head">
        <h1>{t('Mở khóa')}</h1>
        <p>
          {#if app.restoreEmail}{t('Đã tìm thấy danh sách của {0} trên Google Drive.', app.restoreEmail)}{:else}{t('Nhập mật khẩu chính để mở danh sách VPS.')}{/if}
        </p>
      </div>
      <form
        class="form"
        novalidate
        onsubmit={(e) => {
          e.preventDefault();
          void unlock();
        }}
      >
        <div class="field">
          <label for="pw">{recovery ? t('Mã khôi phục') : t('Mật khẩu chính')}</label>
          {#if recovery}
            <input id="pw" class="input mono" bind:value={secret} placeholder="XXXX-XXXX-XXXX-XXXX-XXXX-XXXX" autocomplete="off" spellcheck="false" aria-invalid={!!unlockErr} aria-describedby="pw-err" />
          {:else}
            {#key recovery}
              <PasswordInput id="pw" bind:value={secret} placeholder={t('Nhập mật khẩu chính')} invalid={!!unlockErr} autofocus describedby="pw-err" />
            {/key}
          {/if}
          <span class="err" id="pw-err" role="alert">{unlockErr}</span>
        </div>
        <label class="check" for="rm2"><input id="rm2" type="checkbox" bind:checked={remember} /><span>{t('Nhớ trên máy này')}</span></label>
        <div class="btns gap18">
          <button class="btn primary" type="submit" disabled={busy}>{#if busy}<span class="spin"></span>{/if}{t('Mở khóa')}</button>
          <button
            class="ghost link alt"
            type="button"
            onclick={() => {
              recovery = !recovery;
              secret = '';
              unlockErr = '';
            }}>{recovery ? t('Dùng mật khẩu chính') : t('Dùng mã khôi phục')}</button
          >
        </div>
      </form>
    {:else if step === 'choose'}
      <Pug size={68} />
      <div class="head">
        <h1>{t('Chào bạn')}</h1>
        <p>{t('Danh sách VPS được mã hóa, chỉ Termipug mở được.')}</p>
      </div>
      <button class="card pick" type="button" onclick={() => (step = 'pass')} disabled={googleBusy}>
        <Icon name="plus" size={24} stroke="#E8B97A" width={1.8} />
        <span class="pt"><span class="pt-t">{t('Tạo danh sách mới')}</span><span class="s">{t('Dùng ngay, không cần tài khoản.')}</span></span>
      </button>
      <button class="card pick" type="button" onclick={google} disabled={googleBusy}>
        {#if googleBusy}<span class="spin big"></span>{:else}<Icon name="cloud" size={24} stroke="#E8B97A" width={1.8} />{/if}
        <span class="pt">
          <span class="pt-t">{t('Đăng nhập Google')}</span>
          <span class="s">{googleBusy ? t('Đang chờ bạn đăng nhập trong trình duyệt…') : t('Lấy lại danh sách đã lưu từ máy khác.')}</span>
        </span>
      </button>
      {#if googleBusy}
        <div><button class="btn" type="button" onclick={() => api.CancelGoogle()}>{t('Hủy')}</button></div>
      {/if}
      {#if notFound}
        <p class="note-info" role="status">{t('Google Drive của {0} chưa có danh sách Termipug nào. Hãy tạo danh sách mới, sau đó bật đồng bộ trong Cài đặt.', notFound)}</p>
      {/if}
      <p class="err" role="alert">{chooseErr}</p>
    {:else if step === 'pass'}
      <div class="head">
        <h1>{t('Đặt mật khẩu chính')}</h1>
        <p>{t('Mật khẩu này khóa toàn bộ danh sách VPS. Google và người khác không đọc được.')}</p>
      </div>
      <form
        class="form"
        novalidate
        onsubmit={(e) => {
          e.preventDefault();
          void create();
        }}
      >
        <div class="field">
          <label for="p1">{t('Mật khẩu chính')}</label>
          <PasswordInput id="p1" bind:value={p1} invalid={!!passErr} autofocus describedby="p1-err" />
          <span class="err" id="p1-err" role="alert">{passErr}</span>
        </div>
        <div class="field">
          <label for="p2">{t('Nhập lại')}</label>
          <PasswordInput id="p2" bind:value={p2} invalid={!!p2Err} describedby="p2-err" />
          <span class="err" id="p2-err" role="alert">{p2Err}</span>
        </div>
        <label class="check" for="rm">
          <input id="rm" type="checkbox" bind:checked={remember} />
          <span>{t('Nhớ trên máy này')}<span class="hint">{t('Lần sau mở app là vào luôn.')}</span></span>
        </label>
        <div class="btns">
          <button class="btn primary" type="submit" disabled={busy}>{#if busy}<span class="spin"></span>{/if}{t('Tiếp tục')}</button>
          <button class="btn" type="button" onclick={() => (step = 'choose')} disabled={busy}>{t('Quay lại')}</button>
        </div>
      </form>
    {:else}
      <RecoveryCode {code} action={t('Vào Termipug')} ondone={enter} />
    {/if}
  </div>
</main>

<style>
  .start { flex: 1; display: flex; align-items: center; justify-content: center; padding: 32px 20px; overflow-y: auto; }
  .box { width: 100%; max-width: 440px; display: flex; flex-direction: column; gap: 18px; }
  .head { display: flex; flex-direction: column; gap: 8px; }
  .head h1 { font-size: 26px; font-weight: 600; line-height: 1.25; }
  .head p { font-size: 15px; line-height: 1.55; color: var(--text-2); }
  .form { display: flex; flex-direction: column; gap: 18px; }
  .form .field { gap: 6px; }
  .btns { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
  .gap18 { gap: 18px; }
  .alt { height: 42px; padding: 0 12px; }
  .pick { display: flex; align-items: center; gap: 16px; padding: 18px; border-radius: var(--r-card); color: var(--text); text-align: left; }
  .pick:disabled { opacity: 1; }
  .pt { display: flex; flex-direction: column; gap: 3px; }
  .pt .pt-t { font-size: 15px; font-weight: 600; }
  .pt .s { font-size: 13px; color: var(--text-3); line-height: 1.45; }
  .spin.big { width: 22px; height: 22px; color: var(--accent); margin: 1px; }
</style>
