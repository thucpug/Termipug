<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { app, closePanel, loadList, toast } from '../lib/state.svelte';

  let code = $state('');
  let googleBusy = $state(false);
  let joining = $state(false);
  let error = $state('');
  let codeErr = $state('');

  const loggedIn = $derived(app.sync.state !== 'off' && !!app.sync.email);
  // The file name in bold inside the translated sentence.
  const pickHint = $derived(t('Trình duyệt sẽ mở. Chọn file {0} mà người kia chia sẻ rồi quay lại đây.', '\u0001').split('\u0001'));

  async function login() {
    googleBusy = true;
    error = '';
    try {
      await api.GoogleLogin();
    } catch (e) {
      error = errText(e);
    } finally {
      googleBusy = false;
    }
  }

  function checkCode(): boolean {
    codeErr = code.trim() ? '' : t('Dán mã bạn nhận được, dạng TPUG1-…');
    return !codeErr;
  }

  async function join(fromFile: boolean) {
    if (!checkCode()) return;
    joining = true;
    error = '';
    const before = new Set(app.groups.map((g) => g.id));
    try {
      if (fromFile) await api.ImportShareFile(code.trim());
      else await api.JoinShare(code.trim());
      await loadList();
      const g = app.groups.find((x) => !before.has(x.id));
      closePanel();
      if (g) app.group = g.id;
      toast(() => (g ? t('Đã thêm nhóm {0}.', g.name) : t('Đã nhận chia sẻ.')));
    } catch (e) {
      error = errText(e);
    } finally {
      joining = false;
    }
  }
</script>

<section class="panel" aria-labelledby="jn-title">
  <div class="panel-head">
    <h1 id="jn-title">{t('Nhận chia sẻ')}</h1>
    <button class="ghost icon-btn" type="button" aria-label={t('Đóng')} onclick={closePanel}><Icon name="close" size={17} /></button>
  </div>
  <p class="lead">{t('Làm một lần. Sau đó nhóm tự cập nhật khi có thay đổi. Nếu được quyền Sửa, bạn cũng thêm và sửa host trong nhóm được.')}</p>

  <ol class="steps">
    <li>
      {#if loggedIn}
        <span class="num done"><Icon name="check" size={15} stroke="#0F1E24" width={2.6} /><span class="sr-only">{t('Xong')}</span></span>
      {:else}
        <span class="num">1</span>
      {/if}
      <div class="body">
        <strong>{t('Đăng nhập Google')}</strong>
        {#if loggedIn}
          <span class="muted">{app.sync.email}</span>
        {:else}
          <div class="btns">
            <button class="btn primary" type="button" onclick={login} disabled={googleBusy}>
              {#if googleBusy}<span class="spin"></span>{t('Đang chờ trình duyệt…')}{:else}{t('Đăng nhập Google')}{/if}
            </button>
            {#if googleBusy}<button class="ghost cancel" type="button" onclick={() => api.CancelGoogle()}>{t('Hủy')}</button>{/if}
          </div>
        {/if}
      </div>
    </li>
    <li>
      <span class="num">2</span>
      <div class="body">
        <strong>{t('Dán mã chia sẻ')}</strong>
        <div class="field wide">
          <label for="jc">{t('Mã bạn nhận qua Zalo hoặc Telegram')}</label>
          <input id="jc" class="input mono" bind:value={code} placeholder="TPUG1-…" autocomplete="off" spellcheck="false" disabled={joining} aria-invalid={!!codeErr} aria-describedby="jc-err" oninput={() => (codeErr = '')} />
          {#if codeErr}<span class="err" id="jc-err">{codeErr}</span>{/if}
        </div>
      </div>
    </li>
    <li>
      <span class="num">3</span>
      <div class="body">
        <strong>{t('Chọn file trên Google')}</strong>
        <span class="muted">{pickHint[0]}<strong class="hl">Termipug - …</strong>{pickHint[1]}</span>
        <div class="btns">
          <button class="btn primary" type="button" onclick={() => join(false)} disabled={!loggedIn || joining}>
            {#if joining}<span class="spin"></span>{t('Đang chờ trình duyệt…')}{:else}{t('Mở Google')}{/if}
          </button>
          {#if joining}<button class="ghost cancel" type="button" onclick={() => api.CancelGoogle()}>{t('Hủy')}</button>{/if}
        </div>
        <button class="linkbtn small" type="button" onclick={() => join(true)} disabled={joining}>{t('Đã tải file về máy? Chọn file')}</button>
      </div>
    </li>
  </ol>
  <p class="err" role="alert">{error}</p>
</section>

<style>
  .steps { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 22px; }
  .steps li { display: flex; gap: 14px; }
  .num {
    flex: none; display: grid; place-items: center; width: 28px; height: 28px; border-radius: 50%;
    font-weight: 600; font-size: 13px; background: var(--bg-chip-on); color: var(--text);
  }
  .num.done { background: var(--info); }
  .body { flex: 1; min-width: 0; display: flex; flex-direction: column; align-items: flex-start; gap: 9px; }
  .body > strong { line-height: 28px; }
  .muted { color: var(--text-3); line-height: 1.5; }
  .hl { color: var(--text); }
  .wide { width: 100%; }
  .btns { display: flex; align-items: center; gap: 6px; }
  .cancel { height: 42px; padding: 0 12px; }
  .small { font-size: 13px; }
</style>
