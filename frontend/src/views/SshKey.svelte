<script lang="ts">
  import Confirm from '../components/Confirm.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Icon from '../components/Icon.svelte';
  import ImportKey from '../components/ImportKey.svelte';
  import InstallKey from '../components/InstallKey.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import { api, copyText, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { app, loadMachineKey, toast } from '../lib/state.svelte';
  import { fmtDate, keyTypeName, shortFp } from '../lib/text';
  import type { KeyView } from '../lib/types';

  const mk = $derived(app.machineKey);
  // Around the .ssh folder name in monospace.
  const sshHint = $derived(
    t('Tạo một key để vào VPS không cần mật khẩu. Key được lưu trong thư mục {0} của bạn và dùng được với các phần mềm khác.', '\u0001').split('\u0001'),
  );
  let keys = $state<KeyView[]>([]);
  let keysErr = $state('');

  let comment = $state('');
  let pass = $state('');
  let creating = $state(false);
  let createErr = $state('');

  let importing = $state(false);
  let install = $state<{ id: string; name: string } | null>(null);
  let del = $state<KeyView | null>(null);

  let vaultAsk = $state(false);
  let vaultPass = $state('');
  let vaultBusy = $state(false);
  let vaultErr = $state('');

  async function loadKeys() {
    try {
      keys = (await api.Keys()) ?? [];
      keysErr = '';
    } catch (e) {
      keysErr = errText(e);
    }
  }
  $effect(() => {
    void loadKeys();
    void loadMachineKey();
  });

  async function create() {
    creating = true;
    createErr = '';
    try {
      app.machineKey = await api.CreateMachineKey(comment.trim(), pass);
      pass = '';
      toast(() => t('Đã tạo key cho máy này.'));
    } catch (e) {
      createErr = errText(e);
    } finally {
      creating = false;
    }
  }

  async function copy(label: string, v: string) {
    await copyText(v);
    toast(() => t('Đã copy {0}.', label));
  }

  async function toVault() {
    if (mk?.encrypted && !vaultAsk) {
      vaultAsk = true;
      return;
    }
    vaultBusy = true;
    vaultErr = '';
    try {
      const k = await api.SaveMachineKeyToVault(vaultPass);
      vaultPass = '';
      vaultAsk = false;
      await loadKeys();
      toast(() => t('Đã lưu vào vault: {0}.', k.name));
    } catch (e) {
      vaultErr = errText(e);
      if (!mk?.encrypted) toast(vaultErr);
    } finally {
      vaultBusy = false;
    }
  }
</script>

<main class="page">
  <h1>{t('SSH Key')}</h1>

  {#if mk?.exists}
    <section class="box">
      <div class="khead">
        <span class="ktile"><Icon name="key" size={22} stroke="#E8B97A" /></span>
        <div>
          <h2>{t('Key của máy này')}</h2>
          <span class="muted">{[keyTypeName(mk.type), mk.createdAt ? t('tạo {0}', fmtDate(mk.createdAt)) : '', mk.encrypted ? t('có mật khẩu') : ''].filter(Boolean).join(', ')}</span>
        </div>
      </div>
      {#each [['SHA256', mk.sha256], ['MD5', mk.md5], ['Public key', mk.public], ['File', mk.path]] as [label, val] (label)}
        <div class="kv">
          <span class="k">{label}</span>
          <span class="v mono">{val}</span>
          <button class="ghost icon-btn" type="button" aria-label={t('Copy {0}', label)} onclick={() => copy(label, val)}><Icon name="copy" size={16} /></button>
        </div>
      {/each}
      <div class="kbtns">
        <button class="btn primary" type="button" onclick={() => (install = { id: 'machine', name: t('key của máy này') })}>{t('Cài key lên VPS')}</button>
        <button class="btn" type="button" onclick={toVault} disabled={vaultBusy}>{t('Lưu vào vault')}</button>
      </div>
    </section>
  {:else if mk}
    <section class="box none">
      <Icon name="key" size={34} stroke="#E8B97A" width={1.6} />
      <h2 class="big">{t('Máy này chưa có SSH key')}</h2>
      <p class="lead">{sshHint[0]}<span class="mono small">.ssh</span>{sshHint[1]}</p>
      <form
        class="cform"
        novalidate
        onsubmit={(e) => {
          e.preventDefault();
          void create();
        }}
      >
        <div class="field">
          <label for="kc">{t('Tên để nhận ra key')}</label>
          <input id="kc" class="input" bind:value={comment} placeholder={t('Ví dụ: may-nha')} autocomplete="off" disabled={creating} />
        </div>
        <div class="field">
          <label for="kp">{t('Mật khẩu của key (không bắt buộc)')}</label>
          <PasswordInput id="kp" bind:value={pass} disabled={creating} />
        </div>
        <p class="err" role="alert">{createErr}</p>
        <div><button class="btn primary" type="submit" disabled={creating}>{#if creating}<span class="spin"></span>{/if}{t('Tạo key')}</button></div>
      </form>
    </section>
  {/if}

  <section class="vault">
    <div class="vhead">
      <h2>{t('Key trong vault')}</h2>
      {#if !importing}
        <button class="ghost add" type="button" onclick={() => (importing = true)}><Icon name="plus" size={14} />{t('Thêm key')}</button>
      {/if}
    </div>
    {#if importing}
      <ImportKey
        ondone={async (k) => {
          importing = false;
          await loadKeys();
          toast(() => t('Đã thêm {0}.', k.name));
        }}
        oncancel={() => (importing = false)}
      />
    {/if}
    {#if keysErr}<p class="err" role="alert">{keysErr}</p>{/if}
    {#each keys as k (k.id)}
      <div class="vrow">
        <span class="vname">
          <strong>{k.name}</strong>
          <span class="muted small">{k.usedBy ? t('{0}, đang dùng cho {1} host', keyTypeName(k.type), k.usedBy) : t('{0}, chưa dùng cho host nào', keyTypeName(k.type))}</span>
        </span>
        <span class="vright">
          <span class="mono fp">{shortFp(k.fingerprint)}</span>
          <button class="ghost act" type="button" onclick={() => (install = { id: k.id, name: k.name })}>{t('Cài lên VPS')}</button>
          <button class="ghost warn act" type="button" aria-label={t('Xóa {0}', k.name)} onclick={() => (del = k)}>{t('Xóa')}</button>
        </span>
      </div>
    {:else}
      {#if !importing}<p class="muted">{t('Chưa có key nào trong vault. Key trong vault đi theo danh sách sang máy khác và chia sẻ được cho người khác.')}</p>{/if}
    {/each}
  </section>
</main>

{#if install}
  <InstallKey keyId={install.id} keyName={install.name} onclose={() => (install = null)} />
{/if}

{#if del}
  {@const k = del}
  <Confirm
    title={t('Xóa {0}?', k.name)}
    text={k.usedBy ? t('Key này đang dùng cho {0} host. Các host đó sẽ không đăng nhập được bằng key nữa.', k.usedBy) : t('Key sẽ bị xóa khỏi vault.')}
    action={t('Xóa key')}
    run={async () => {
      await api.DeleteKey(k.id);
      await loadKeys();
    }}
    onclose={() => (del = null)}
  />
{/if}

{#if vaultAsk}
  <Dialog title={t('Lưu key vào vault')} onclose={() => { vaultAsk = false; vaultPass = ''; vaultErr = ''; }}>
    <p class="lead">{t('Key của máy này có mật khẩu. Nhập mật khẩu của key để lưu vào vault.')}</p>
    <form
      class="cform"
      novalidate
      onsubmit={(e) => {
        e.preventDefault();
        void toVault();
      }}
    >
      <div class="field">
        <label for="vp">{t('Mật khẩu của key')}</label>
        <PasswordInput id="vp" bind:value={vaultPass} autofocus invalid={!!vaultErr} describedby="vp-err" />
        <span class="err" id="vp-err" role="alert">{vaultErr}</span>
      </div>
      <div><button class="btn primary" type="submit" disabled={vaultBusy}>{t('Lưu vào vault')}</button></div>
    </form>
  </Dialog>
{/if}

<style>
  .box { padding: 20px 22px; border-radius: var(--r-card); background: var(--bg-card); border: 1px solid var(--line); }
  .box.none { display: flex; flex-direction: column; align-items: flex-start; gap: 14px; max-width: 520px; padding: 24px; }
  .khead { display: flex; align-items: center; gap: 14px; padding-bottom: 8px; }
  .ktile { display: grid; place-items: center; width: 44px; height: 44px; border-radius: 10px; background: var(--accent-tile); }
  h2 { font-size: 17px; font-weight: 600; }
  h2.big { font-size: 19px; }
  .muted { color: var(--text-3); }
  .small { font-size: 13px; }
  .kv { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 16px; padding: 13px 0; border-bottom: 1px solid var(--line); }
  .k { flex: 0 0 110px; color: var(--text-3); }
  .v { flex: 1 1 260px; min-width: 0; font-size: 13.5px; line-height: 1.55; overflow-wrap: anywhere; user-select: text; }
  .kbtns { display: flex; flex-wrap: wrap; gap: 10px; padding-top: 18px; }
  .cform { width: 100%; display: flex; flex-direction: column; gap: 14px; }
  .vault { display: flex; flex-direction: column; gap: 10px; }
  .vhead { display: flex; align-items: center; justify-content: space-between; }
  .vhead h2 { font-size: 16px; }
  .add { display: flex; align-items: center; gap: 7px; height: 36px; padding: 0 12px; }
  .vrow {
    display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px 16px;
    padding: 10px 10px 10px 18px; border-radius: var(--r-card); background: var(--bg-card); border: 1px solid var(--line);
  }
  .vname { display: flex; flex-direction: column; }
  .vright { display: flex; align-items: center; gap: 4px; flex-wrap: wrap; }
  .fp { font-size: 13px; color: var(--text-3); margin-right: 8px; }
  .act { height: 34px; padding: 0 10px; }
</style>
