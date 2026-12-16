<script lang="ts">
  import ThemePicker from '../components/ThemePicker.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Icon from '../components/Icon.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import RecoveryCode from '../components/RecoveryCode.svelte';
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { app, attempt, clearHistory, lockNow, saveSettings, toast } from '../lib/state.svelte';
  import { fmtSyncTime } from '../lib/text';

  const s = $derived(app.settings);
  const sync = $derived(app.sync);
  const loggedIn = $derived(sync.state !== 'off' && !!sync.email);

  // ---------- Google ----------
  let gBusy = $state(false);
  let gErr = $state('');
  let syncing = $state(false);

  async function login() {
    gBusy = true;
    gErr = '';
    try {
      await api.GoogleLogin();
    } catch (e) {
      gErr = errText(e);
    } finally {
      gBusy = false;
    }
  }

  async function syncNow() {
    syncing = true;
    gErr = '';
    try {
      await api.SyncNow();
    } catch (e) {
      gErr = errText(e);
    } finally {
      syncing = false;
    }
  }

  async function logout() {
    gErr = '';
    try {
      await api.GoogleLogout();
    } catch (e) {
      gErr = errText(e);
    }
  }

  let fPass = $state('');
  let fBusy = $state(false);
  let fErr = $state('');
  async function linkForeign() {
    if (!fPass) {
      fErr = t('Nhập mật khẩu chính của danh sách trên Drive.');
      return;
    }
    fBusy = true;
    fErr = '';
    try {
      await api.LinkForeign(fPass);
      fPass = '';
      toast(() => t('Đã chuyển sang danh sách trên Drive và gộp các host của máy này vào.'));
    } catch (e) {
      fErr = errText(e);
    } finally {
      fBusy = false;
    }
  }

  const syncLine = $derived.by(() => {
    switch (sync.state) {
      case 'syncing':
        return t('Đang đồng bộ…');
      case 'offline':
        return t('Mất mạng, sẽ đồng bộ khi có mạng lại.');
      case 'error':
        return sync.message || t('Đồng bộ bị lỗi.');
      case 'foreign':
        return t('Google Drive đang giữ một danh sách khác.');
      default:
        return sync.lastSync ? t('Đồng bộ lần cuối {0}', fmtSyncTime(sync.lastSync)) : t('Chưa đồng bộ lần nào.');
    }
  });

  // ---------- security ----------
  let lockBusy = $state(false);
  let pwDlg = $state(false);
  let oldPw = $state('');
  let newPw = $state('');
  let newPw2 = $state('');
  let pwErr = $state('');
  let pw2Err = $state('');
  let pwBusy = $state(false);

  async function changePw() {
    pwErr = '';
    pw2Err = '';
    if (!oldPw || !newPw) {
      pwErr = t('Nhập đủ mật khẩu cũ và mật khẩu mới.');
      return;
    }
    if (newPw !== newPw2) {
      pw2Err = t('Hai lần nhập chưa giống nhau.');
      return;
    }
    pwBusy = true;
    try {
      await api.ChangePassword(oldPw, newPw);
      closePw();
      toast(() => t('Đã đổi mật khẩu chính.'));
    } catch (e) {
      pwErr = errText(e);
    } finally {
      pwBusy = false;
    }
  }
  function closePw() {
    pwDlg = false;
    oldPw = newPw = newPw2 = '';
    pwErr = pw2Err = '';
  }

  let rcDlg = $state(false);
  let rcPw = $state('');
  let rcErr = $state('');
  let rcBusy = $state(false);
  let rcCode = $state('');
  async function newCode() {
    if (!rcPw) {
      rcErr = t('Nhập mật khẩu chính.');
      return;
    }
    rcBusy = true;
    rcErr = '';
    try {
      rcCode = await api.NewRecoveryCode(rcPw);
      rcPw = '';
    } catch (e) {
      rcErr = errText(e);
    } finally {
      rcBusy = false;
    }
  }
  function closeRc() {
    rcDlg = false;
    rcPw = rcErr = rcCode = '';
  }

  async function setRemember(on: boolean) {
    if (!s) return;
    const ok = await attempt(() => api.SetRemember(on));
    if (ok) app.settings = { ...s, remember: on };
  }

  // ---------- terminal ----------
  let sizeText = $state('');
  $effect(() => {
    if (s) sizeText = String(s.fontSize);
  });
  let sizeErr = $state('');
  function commitSize() {
    const n = Number(sizeText);
    if (!Number.isInteger(n) || n < 9 || n > 28) {
      sizeErr = t('Cỡ chữ từ 9 đến 28.');
      return;
    }
    sizeErr = '';
    if (s && n !== s.fontSize) {
      app.termFontSize = n;
      void saveSettings({ fontSize: n });
    }
  }

  const FONTS = ['Cascadia Mono', 'Consolas'];
  const KEEP = $derived([
    { v: 30, label: t('{0} ngày', 30) },
    { v: 90, label: t('{0} ngày', 90) },
    { v: 365, label: t('1 năm') },
    { v: 0, label: t('Không xóa') },
  ]);

  async function forgetCommands() {
    try {
      await clearHistory();
      toast(() => t('Đã xóa lịch sử lệnh trên máy này.'));
    } catch (e) {
      toast(errText(e));
    }
  }
</script>

<main class="page">
  <h1>{t('Cài đặt')}</h1>
  {#if s}
    <div class="sections">
      <section>
        <h2>Google</h2>
        <div class="body">
          {#if loggedIn}
            <div>
              <strong>{sync.email}</strong>
              <span class="line" class:bad={sync.state === 'error' || sync.state === 'offline' || sync.state === 'foreign'}>{syncLine}</span>
            </div>
            {#if sync.state === 'foreign'}
              <div class="note-warn foreign">
                <span class="ic"><Icon name="warn" size={17} stroke="#F2A184" /></span>
                <div class="fcol">
                  <span>{t('Trên Google Drive của {0} đã có một danh sách khác, có thể tạo từ máy khác. Nhập mật khẩu chính của danh sách đó: máy này sẽ chuyển sang dùng nó, các host đang có ở đây được gộp vào. Từ đó mở app bằng mật khẩu của danh sách trên Drive.', sync.email)}</span>
                  <form
                    class="frow"
                    novalidate
                    onsubmit={(e) => {
                      e.preventDefault();
                      void linkForeign();
                    }}
                  >
                    <div class="field grow">
                      <label for="fp">{t('Mật khẩu chính của danh sách trên Drive')}</label>
                      <PasswordInput id="fp" bind:value={fPass} disabled={fBusy} invalid={!!fErr} describedby="fp-err" />
                    </div>
                    <button class="btn primary" type="submit" disabled={fBusy}>{#if fBusy}<span class="spin"></span>{/if}{t('Dùng danh sách trên Drive')}</button>
                  </form>
                  <span class="err" id="fp-err" role="alert">{fErr}</span>
                  <span class="small">{t('Không muốn? Bấm Đăng xuất để giữ danh sách này chỉ trên máy.')}</span>
                </div>
              </div>
            {/if}
            <div class="btns">
              <button class="btn" type="button" onclick={syncNow} disabled={syncing || sync.state === 'syncing' || sync.state === 'foreign'}>
                {#if syncing}<span class="spin"></span>{/if}{t('Đồng bộ ngay')}
              </button>
              <button class="btn" type="button" onclick={logout}>{t('Đăng xuất')}</button>
            </div>
          {:else}
            <span class="line">{t('Chưa đăng nhập. Đăng nhập để đồng bộ danh sách giữa các máy và chia sẻ nhóm. Danh sách được mã hóa trước khi lên Drive.')}</span>
            <div class="btns">
              <button class="btn" type="button" onclick={login} disabled={gBusy}>
                {#if gBusy}<span class="spin"></span>{t('Đang chờ trình duyệt…')}{:else}{t('Đăng nhập Google')}{/if}
              </button>
              {#if gBusy}<button class="ghost cancel" type="button" onclick={() => api.CancelGoogle()}>{t('Hủy')}</button>{/if}
            </div>
          {/if}
          <span class="err" role="alert">{gErr}</span>
        </div>
      </section>

      <section>
        <h2>{t('Bảo mật')}</h2>
        <div class="body">
          <label class="check" for="s1">
            <input id="s1" type="checkbox" checked={s.remember} onchange={(e) => setRemember(e.currentTarget.checked)} />
            <span>{t('Nhớ trên máy này')}<span class="hint">{t('Tắt đi thì mỗi lần mở app phải nhập mật khẩu chính.')}</span></span>
          </label>
          <div class="btns">
            <button
              class="btn"
              type="button"
              disabled={lockBusy}
              onclick={async () => {
                lockBusy = true;
                await attempt(lockNow);
                lockBusy = false;
              }}>{t('Khóa ngay')}</button
            >
            <button class="btn" type="button" onclick={() => (pwDlg = true)}>{t('Đổi mật khẩu chính')}</button>
            <button class="btn" type="button" onclick={() => (rcDlg = true)}>{t('Tạo mã khôi phục mới')}</button>
          </div>
        </div>
      </section>

      <section>
        <h2>Terminal</h2>
        <div class="body">
          <div class="tfont">
            <div class="field" style:flex="2 1 0">
              <label for="sf">{t('Font')}</label>
              <select id="sf" class="input" value={s.fontFamily} onchange={(e) => saveSettings({ fontFamily: e.currentTarget.value })}>
                {#each FONTS as f (f)}<option value={f}>{f}</option>{/each}
                {#if !FONTS.includes(s.fontFamily)}<option value={s.fontFamily}>{s.fontFamily}</option>{/if}
              </select>
            </div>
            <div class="field" style:flex="1 1 0">
              <label for="sz">{t('Cỡ chữ')}</label>
              <input id="sz" class="input" inputmode="numeric" bind:value={sizeText} onchange={commitSize} onkeydown={(e) => e.key === 'Enter' && commitSize()} autocomplete="off" aria-invalid={!!sizeErr} aria-describedby="sz-err" />
            </div>
          </div>
          {#if sizeErr}<span class="err" id="sz-err">{sizeErr}</span>{/if}
          <div class="field themes-field"><span class="lbl">{t('Tone màu')}</span><ThemePicker /></div>
          <label class="check" for="s2">
            <input id="s2" type="checkbox" checked={s.copyOnSelect} onchange={(e) => saveSettings({ copyOnSelect: e.currentTarget.checked })} />
            <span>{t('Bôi đen là copy, chuột phải là dán')}</span>
          </label>
          <label class="check" for="s-hl">
            <input id="s-hl" type="checkbox" checked={!s.noHighlight} onchange={(e) => saveSettings({ noHighlight: !e.currentTarget.checked })} />
            <span>{t('Tô màu địa chỉ IP, lỗi và cảnh báo')}</span>
          </label>
          <label class="check" for="s-stats">
            <input id="s-stats" type="checkbox" checked={!s.noStats} onchange={(e) => saveSettings({ noStats: !e.currentTarget.checked })} />
            <span>{t('Hiện CPU, RAM, ổ đĩa của VPS')}</span>
          </label>
          <label class="check" for="s-sug">
            <input id="s-sug" type="checkbox" checked={!s.noSuggest} onchange={(e) => saveSettings({ noSuggest: !e.currentTarget.checked })} />
            <span>{t('Gợi ý lệnh khi gõ')}<span class="hint">{t('→ hoặc End điền hết, Ctrl+→ điền từng từ, F2 đổi sang danh sách. Lệnh đã gõ được mã hóa và chỉ lưu trên máy này.')}</span></span>
          </label>
          <button class="btn" type="button" onclick={forgetCommands}>{t('Xóa lịch sử lệnh')}</button>
        </div>
      </section>

      <section>
        <h2>{t('Logs')}</h2>
        <div class="body">
          <label class="check" for="s3">
            <input id="s3" type="checkbox" checked={s.logOutput} onchange={(e) => saveSettings({ logOutput: e.currentTarget.checked })} />
            <span>{t('Ghi nội dung terminal')}<span class="hint">{t('Mã hóa và chỉ lưu trên máy này. Không ghi phím bạn gõ.')}</span></span>
          </label>
          <div class="field keep">
            <label for="sl">{t('Tự xóa sau')}</label>
            <select id="sl" class="input" value={String(s.logKeepDays)} onchange={(e) => saveSettings({ logKeepDays: Number(e.currentTarget.value) })}>
              {#each KEEP as k (k.v)}<option value={String(k.v)}>{k.label}</option>{/each}
              {#if !KEEP.some((k) => k.v === s.logKeepDays)}<option value={String(s.logKeepDays)}>{t('{0} ngày', s.logKeepDays)}</option>{/if}
            </select>
          </div>
        </div>
      </section>

      <section>
        <h2>{t('File dữ liệu')}</h2>
        <div class="body">
          <span class="mono path">{s.dataPath}</span>
          <div class="btns">
            <button class="btn" type="button" onclick={() => attempt(() => api.OpenDataFolder())}>{t('Mở thư mục')}</button>
            <button class="btn" type="button" onclick={() => attempt(() => api.ExportBackup())}>{t('Xuất bản sao lưu')}</button>
          </div>
          {#if app.version}<span class="small">Termipug {app.version}</span>{/if}
        </div>
      </section>
    </div>
  {/if}
</main>

{#if pwDlg}
  <Dialog title={t('Đổi mật khẩu chính')} onclose={closePw}>
    <form
      class="dform"
      novalidate
      onsubmit={(e) => {
        e.preventDefault();
        void changePw();
      }}
    >
      <div class="field">
        <label for="op">{t('Mật khẩu hiện tại')}</label>
        <PasswordInput id="op" bind:value={oldPw} autofocus invalid={!!pwErr} describedby="op-err" />
      </div>
      <div class="field">
        <label for="np">{t('Mật khẩu mới')}</label>
        <PasswordInput id="np" bind:value={newPw} />
      </div>
      <div class="field">
        <label for="np2">{t('Nhập lại mật khẩu mới')}</label>
        <PasswordInput id="np2" bind:value={newPw2} invalid={!!pw2Err} describedby="np2-err" />
        <span class="err" id="np2-err" role="alert">{pw2Err}</span>
      </div>
      <p class="err" id="op-err" role="alert">{pwErr}</p>
      <p class="small">{t('Mã khôi phục cũ vẫn dùng được. Máy khác đang đồng bộ sẽ nhận mật khẩu mới.')}</p>
      <div class="btns">
        <button class="btn primary" type="submit" disabled={pwBusy}>{#if pwBusy}<span class="spin"></span>{/if}{t('Đổi mật khẩu')}</button>
        <button class="btn" type="button" onclick={closePw}>{t('Hủy')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if rcDlg}
  <Dialog title={rcCode ? t('Cất mã khôi phục mới') : t('Tạo mã khôi phục mới')} onclose={closeRc}>
    {#if rcCode}
      <RecoveryCode code={rcCode} action={t('Xong')} ondone={closeRc} heading={false} />
    {:else}
      <p class="lead">{t('Mã mới thay cho mã cũ. Nhập mật khẩu chính để tiếp tục.')}</p>
      <form
        class="dform"
        novalidate
        onsubmit={(e) => {
          e.preventDefault();
          void newCode();
        }}
      >
        <div class="field">
          <label for="rp">{t('Mật khẩu chính')}</label>
          <PasswordInput id="rp" bind:value={rcPw} autofocus invalid={!!rcErr} describedby="rp-err" />
          <span class="err" id="rp-err" role="alert">{rcErr}</span>
        </div>
        <div class="btns">
          <button class="btn primary" type="submit" disabled={rcBusy}>{#if rcBusy}<span class="spin"></span>{/if}{t('Tạo mã')}</button>
          <button class="btn" type="button" onclick={closeRc}>{t('Hủy')}</button>
        </div>
      </form>
    {/if}
  </Dialog>
{/if}

<style>
  .themes-field { width: 100%; }
  .lbl { font-size: 13px; color: var(--text-2); }
  .sections { max-width: 800px; }
  section { display: flex; flex-wrap: wrap; gap: 10px 28px; padding: 16px 0; border-top: 1px solid var(--line); }
  section h2 { flex: 0 0 150px; font-size: 15px; font-weight: 600; }
  .body { flex: 1 1 380px; min-width: 0; display: flex; flex-direction: column; align-items: flex-start; gap: 13px; }
  .body .err:empty { display: none; }
  .line { display: block; color: var(--text-3); }
  .line.bad { color: var(--danger); }
  .btns { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
  .tfont { display: flex; gap: 12px; width: 100%; max-width: 360px; }
  .keep { width: 180px; }
  .path { font-size: 13px; overflow-wrap: anywhere; user-select: text; }
  .small { font-size: 13px; color: var(--text-4); }
  .cancel { height: 42px; padding: 0 12px; }
  .foreign { width: 100%; }
  .fcol { display: flex; flex-direction: column; gap: 10px; flex: 1; min-width: 0; }
  .frow { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 10px; }
  .grow { flex: 1 1 200px; }
  .frow .field label { color: var(--danger-fg); }
  .ic { flex: none; padding-top: 1px; }
  .dform { display: flex; flex-direction: column; gap: 14px; }
</style>
