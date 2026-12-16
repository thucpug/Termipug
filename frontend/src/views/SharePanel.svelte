<script lang="ts">
  import Confirm from '../components/Confirm.svelte';
  import Icon from '../components/Icon.svelte';
  import { api, copyText, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { app, closePanel, loadList, openPanel, toast } from '../lib/state.svelte';
  import { fmtDate } from '../lib/text';
  import type { ShareInfo } from '../lib/types';

  let { groupId }: { groupId: string } = $props();

  let info = $state<ShareInfo | null>(null);
  let email = $state('');
  let busy = $state(false);
  let removing = $state('');
  let error = $state('');
  let loadErr = $state('');
  let newCode = $state(false);
  let confirmAll = $state(false);
  let googleBusy = $state(false);

  const group = $derived(app.groupById(groupId));
  const loggedIn = $derived(app.sync.state !== 'off' && !!app.sync.email);
  // Around the bold host names; the count picks singular or plural in English.
  const blocked = $derived(
    t('{0} đăng nhập bằng key cá nhân của bạn nên chưa được chia sẻ.', '\u0001', info?.blockedHosts.length ?? 0).split('\u0001'),
  );

  async function load() {
    loadErr = '';
    try {
      info = await api.ShareInfo(groupId);
    } catch (e) {
      loadErr = errText(e);
    }
  }
  $effect(() => {
    void load();
  });

  async function share() {
    const m = email.trim();
    if (!m) {
      error = t('Nhập Gmail của người nhận.');
      return;
    }
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(m)) {
      error = t('Gmail chưa đúng dạng ten@gmail.com.');
      return;
    }
    busy = true;
    error = '';
    try {
      info = await api.ShareGroup(groupId, m);
      email = '';
      newCode = false;
      void loadList();
    } catch (e) {
      error = errText(e);
    } finally {
      busy = false;
    }
  }

  async function stop(m: string) {
    removing = m;
    error = '';
    try {
      const before = info?.code;
      info = await api.Unshare(groupId, m);
      newCode = !!info.code && info.code !== before && info.recipients.length > 0;
      void loadList();
    } catch (e) {
      error = errText(e);
    } finally {
      removing = '';
    }
  }

  async function login() {
    googleBusy = true;
    error = '';
    try {
      await api.GoogleLogin();
      await load();
    } catch (e) {
      error = errText(e);
    } finally {
      googleBusy = false;
    }
  }

  async function copyCode() {
    if (!info?.code) return;
    await copyText(info.code);
    toast(() => t('Đã copy mã chia sẻ.'));
  }
</script>

<section class="panel" aria-labelledby="sh-title">
  <div class="panel-head">
    <h1 id="sh-title">{t('Chia sẻ nhóm {0}', group?.name ?? info?.name ?? '')}</h1>
    <button class="ghost icon-btn" type="button" aria-label={t('Đóng')} onclick={closePanel}><Icon name="close" size={17} /></button>
  </div>
  <p class="lead">{t('Người nhận xem và kết nối được, không sửa được danh sách của bạn.')}</p>

  {#if !loggedIn}
    <div class="note-info">
      <span>{t('Chia sẻ đi qua Google Drive của bạn. Đăng nhập Google trước.')}</span>
    </div>
    <div>
      <button class="btn primary" type="button" onclick={login} disabled={googleBusy}>
        {#if googleBusy}<span class="spin"></span>{t('Đang chờ trình duyệt…')}{:else}{t('Đăng nhập Google')}{/if}
      </button>
      {#if googleBusy}<button class="ghost cancel" type="button" onclick={() => api.CancelGoogle()}>{t('Hủy')}</button>{/if}
    </div>
    <p class="err" role="alert">{error}</p>
  {:else}
    <form
      class="add"
      novalidate
      onsubmit={(e) => {
        e.preventDefault();
        void share();
      }}
    >
      <div class="field">
        <label for="sm">{t('Gmail người nhận')}</label>
        <input id="sm" class="input" type="email" bind:value={email} placeholder={t('ten@gmail.com')} autocomplete="off" spellcheck="false" disabled={busy} aria-describedby="sm-err" aria-invalid={!!error} />
      </div>
      <button class="btn primary" type="submit" disabled={busy}>{#if busy}<span class="spin"></span>{/if}{t('Chia sẻ')}</button>
    </form>
    <p class="err" id="sm-err" role="alert">{error}</p>
    {#if loadErr}<p class="err" role="alert">{loadErr}</p>{/if}

    {#if info}
      {#if info.recipients.length}
        <ul class="people">
          {#each info.recipients as r (r.email)}
            <li>
              <span class="who">
                <span class="mail">{r.email}</span>
                <span class="since">{t('Chia sẻ từ {0}', fmtDate(r.addedAt))}</span>
              </span>
              <button class="ghost warn stop" type="button" aria-label={t('Ngừng chia sẻ với {0}', r.email)} onclick={() => stop(r.email)} disabled={removing !== ''}>
                {removing === r.email ? t('Đang ngừng…') : t('Ngừng')}
              </button>
            </li>
          {/each}
        </ul>
      {/if}

      {#if info.code}
        <div class="code">
          <span class="h">{t('Mã chia sẻ')}</span>
          <span class="mono val">{info.code}</span>
          <span class="help">
            {newCode ? t('Mã đã đổi. Gửi mã mới cho những người còn lại qua Zalo hoặc Telegram.') : t('Gửi mã này cho người nhận qua Zalo hoặc Telegram. Thiếu mã thì không mở được.')}
          </span>
          <div><button class="btn" type="button" onclick={copyCode}><Icon name="copy" size={16} />{t('Copy mã')}</button></div>
        </div>
      {/if}

      {#if info.blockedHosts.length}
        <div class="note-warn">
          <span class="ic"><Icon name="warn" size={17} stroke="#F2A184" /></span>
          <span>
            {blocked[0]}{#each info.blockedHosts as b, i (b.id)}<strong>{b.name}</strong>{i < info.blockedHosts.length - 1 ? ', ' : ''}{/each}{blocked[1]}
            {#if info.blockedHosts.length === 1}
              <button class="linkbtn" type="button" onclick={() => openPanel({ kind: 'edit', id: info!.blockedHosts[0].id })}>{t('Đổi cách đăng nhập')}</button>
            {:else}
              {t('Sửa từng host để đổi cách đăng nhập.')}
            {/if}
          </span>
        </div>
      {/if}

      {#if info.recipients.length}
        <div class="bottom">
          <button class="btn danger" type="button" onclick={() => (confirmAll = true)}>{t('Ngừng chia sẻ cả nhóm')}</button>
        </div>
      {/if}
    {/if}
  {/if}
</section>

{#if confirmAll}
  <Confirm
    title={t('Ngừng chia sẻ nhóm {0}?', group?.name ?? '')}
    text={t('Mọi người nhận sẽ không còn thấy nhóm này. Mã chia sẻ cũ hết hiệu lực.')}
    action={t('Ngừng chia sẻ')}
    run={async () => {
      info = await api.Unshare(groupId, '');
      newCode = false;
      void loadList();
    }}
    onclose={() => (confirmAll = false)}
  />
{/if}

<style>
  .add { display: flex; align-items: flex-end; gap: 10px; }
  .add .field { flex: 1 1 0; }
  .people { list-style: none; margin: 0; padding: 0; }
  .people li { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 10px 0; border-bottom: 1px solid var(--line); }
  .who { min-width: 0; }
  .mail { display: block; font-weight: 600; overflow-wrap: anywhere; }
  .since { font-size: 13px; color: var(--text-4); }
  .stop { height: 34px; padding: 0 10px; flex: none; }
  .code { display: flex; flex-direction: column; gap: 8px; padding: 14px; border-radius: var(--r-box); background: var(--bg); }
  .code .h { font-weight: 600; }
  .code .val { font-size: 13px; line-height: 1.6; color: var(--accent); overflow-wrap: anywhere; user-select: all; }
  .code .help { font-size: 13px; line-height: 1.5; color: var(--text-3); }
  .ic { flex: none; padding-top: 1px; }
  .bottom { margin-top: auto; }
  .cancel { height: 42px; padding: 0 12px; margin-left: 6px; }
</style>
