<script lang="ts">
  import Confirm from '../components/Confirm.svelte';
  import Icon from '../components/Icon.svelte';
  import ImportKey from '../components/ImportKey.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import { api, errText } from '../lib/api';
  import { DISTRO_CHOICES } from '../lib/distro';
  import { t } from '../lib/i18n.svelte';
  import { app, closePanel, go, loadList, openHost, toast } from '../lib/state.svelte';
  import { addMonths, addYears, isDate } from '../lib/expiry';
  import { keyTypeName } from '../lib/text';
  import type { AuthKind, HostInput, KeyView } from '../lib/types';

  let { id }: { id: string } = $props();

  // svelte-ignore state_referenced_locally
  const orig = id ? app.hostById(id) : undefined;
  const editing = !!orig;

  let name = $state(orig?.name ?? '');
  let osChoice = $state(orig?.osManual ? orig.os : '');
  let addr = $state(orig?.addr ?? '');
  let port = $state(String(orig?.port ?? 22));
  let user = $state(orig?.user ?? 'root');
  let groupId = $state(orig?.groupId ?? (app.groupById(app.group)?.readOnly === false ? app.group : ''));
  let auth = $state<AuthKind>(orig?.auth ?? 'password');
  let keyId = $state(orig?.keyId ?? '');
  let password = $state('');
  let pwTouched = $state(false);
  let note = $state(orig?.note ?? '');
  let legacy = $state(orig?.legacyAlgos ?? false);
  let expiresAt = $state(orig?.expiresAt ?? ''); // "" while the date input is empty or half typed

  let keys = $state<KeyView[]>([]);
  let importing = $state(false);
  let busy = $state(false);
  let installing = $state(false);
  let error = $state('');
  let installMsg = $state('');
  let fieldErr = $state<Record<string, string>>({});
  let confirmDelete = $state(false);

  const groups = $derived(app.groups.filter((g) => !g.readOnly));
  const mk = $derived(app.machineKey);

  const AUTH: { k: AuthKind; label: string }[] = $derived([
    { k: 'password', label: t('Mật khẩu') },
    { k: 'machine', label: t('Key máy này') },
    { k: 'vault', label: t('Key trong vault') },
  ]);

  $effect(() => {
    api.Keys().then((k) => {
      keys = k ?? [];
      if (auth === 'vault' && !keyId && keys.length) keyId = keys[0].id;
    }).catch(() => {});
  });

  async function reveal(): Promise<boolean> {
    if (!orig?.hasPassword || pwTouched || password) return true;
    try {
      password = await api.RevealPassword(orig.id);
      return true;
    } catch (e) {
      error = errText(e);
      return false;
    }
  }

  function validate(): boolean {
    const f: Record<string, string> = {};
    if (!addr.trim()) f.addr = t('Nhập IP hoặc tên miền.');
    else if (/\s/.test(addr.trim())) f.addr = t('IP hoặc tên miền không được có khoảng trắng.');
    const p = Number(port);
    if (!Number.isInteger(p) || p < 1 || p > 65535) f.port = t('Port từ 1 đến 65535.');
    if (!user.trim()) f.user = t('Nhập user.');
    if (auth === 'vault' && !keyId) f.key = t('Chọn một key.');
    fieldErr = f;
    return Object.keys(f).length === 0;
  }

  function input(): HostInput {
    const manual = osChoice !== '';
    return {
      id: orig?.id ?? '',
      name: name.trim(),
      addr: addr.trim(),
      port: Number(port),
      user: user.trim(),
      groupId,
      auth,
      keyId: auth === 'vault' ? keyId : '',
      // untouched = keep the saved one
      password: pwTouched ? password : editing ? null : password,
      os: manual ? osChoice : (orig?.osManual ? '' : (orig?.os ?? '')),
      osManual: manual,
      note: note.trim(),
      legacyAlgos: legacy,
      expiresAt,
    };
  }

  async function save(connect: boolean) {
    if (busy || !validate()) return;
    busy = true;
    error = '';
    try {
      const v = await api.SaveHost(input());
      await loadList();
      closePanel();
      if (connect) await openHost(v);
      else toast(() => (editing ? t('Đã lưu {0}.', v.name) : t('Đã thêm {0}.', v.name)));
    } catch (e) {
      error = errText(e);
    } finally {
      busy = false;
    }
  }

  async function install() {
    if (!orig) return;
    installing = true;
    installMsg = '';
    error = '';
    try {
      await api.InstallKey(orig.id, auth === 'vault' ? keyId : 'machine');
      installMsg = t('Đã cài key lên VPS.');
    } catch (e) {
      error = errText(e);
    } finally {
      installing = false;
    }
  }

  function onKeySelect(e: Event) {
    const v = (e.target as HTMLSelectElement).value;
    if (v === '__import') {
      importing = true;
      (e.target as HTMLSelectElement).value = keyId;
    } else keyId = v;
  }
</script>

<section class="panel" aria-labelledby="hf-title">
  <div class="panel-head">
    <h1 id="hf-title">{editing ? t('Sửa host') : t('Thêm host')}</h1>
    <button class="ghost icon-btn" type="button" aria-label={t('Đóng')} onclick={closePanel}><Icon name="close" size={17} /></button>
  </div>

  <form
    class="form"
    novalidate
    onsubmit={(e) => {
      e.preventDefault();
      void save(false);
    }}
  >
    <div class="row">
      <div class="field" style:flex="3 1 0">
        <label for="hn">{t('Tên')}</label>
        <input id="hn" class="input" bind:value={name} autocomplete="off" placeholder={addr || t('Ví dụ: Game 01')} />
      </div>
      <div class="field" style:flex="2 1 0">
        <label for="ho">{t('Logo')}</label>
        <select id="ho" class="input" bind:value={osChoice}>
          <option value="">{t('Tự nhận diện')}</option>
          {#each DISTRO_CHOICES as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
        </select>
      </div>
    </div>

    <div class="row">
      <div class="field" style:flex="3 1 0">
        <label for="hi">{t('IP hoặc tên miền')}</label>
        <input id="hi" class="input mono" bind:value={addr} autocomplete="off" spellcheck="false" aria-invalid={!!fieldErr.addr} aria-describedby="hi-err" />
        {#if fieldErr.addr}<span class="err" id="hi-err">{fieldErr.addr}</span>{/if}
      </div>
      <div class="field" style:flex="1 1 0">
        <label for="hp">Port</label>
        <input id="hp" class="input mono" bind:value={port} inputmode="numeric" autocomplete="off" aria-invalid={!!fieldErr.port} aria-describedby="hp-err" />
        {#if fieldErr.port}<span class="err" id="hp-err">{fieldErr.port}</span>{/if}
      </div>
    </div>

    <div class="row">
      <div class="field">
        <label for="hu">User</label>
        <input id="hu" class="input mono" bind:value={user} autocomplete="off" spellcheck="false" aria-invalid={!!fieldErr.user} aria-describedby="hu-err" />
        {#if fieldErr.user}<span class="err" id="hu-err">{fieldErr.user}</span>{/if}
      </div>
      <div class="field">
        <label for="hg">{t('Nhóm')}</label>
        <select id="hg" class="input" bind:value={groupId}>
          {#each groups as g (g.id)}<option value={g.id}>{g.name}</option>{/each}
          <option value="">{t('Không có nhóm')}</option>
        </select>
      </div>
    </div>

    <div class="field">
      <span class="label" id="auth-label">{t('Đăng nhập bằng')}</span>
      <div class="seg" role="group" aria-labelledby="auth-label">
        {#each AUTH as a (a.k)}
          <button type="button" aria-pressed={auth === a.k} onclick={() => (auth = a.k)}>{a.label}</button>
        {/each}
      </div>
    </div>

    {#if auth === 'password'}
      <div class="field">
        <label for="hw">{t('Mật khẩu')}</label>
        <PasswordInput
          id="hw"
          bind:value={password}
          placeholder={orig?.hasPassword && !pwTouched ? t('Đã lưu. Bấm con mắt để xem') : t('Để trống thì hỏi khi kết nối')}
          onreveal={reveal}
          oninput={() => (pwTouched = true)}
        />
      </div>
    {:else if auth === 'machine'}
      <div class="mach">
        {#if mk && !mk.exists}
          <div class="note-info"><span>{t('Máy này chưa có SSH key.')} <button class="linkbtn" type="button" onclick={() => go('keys')}>{t('Tạo key')}</button></span></div>
        {:else}
          <div class="note-info"><span>{t('Dùng key {0} của máy này. VPS phải có public key thì mới vào được.', mk ? keyTypeName(mk.type) : '')}</span></div>
          <button class="btn" type="button" onclick={install} disabled={!editing || installing} title={editing ? undefined : t('Lưu host trước rồi cài key')}>
            {#if installing}<span class="spin"></span>{/if}{t('Cài key lên VPS')}
          </button>
          {#if !editing}<span class="hint">{t('Lưu host trước rồi cài key.')}</span>{/if}
        {/if}
      </div>
    {:else}
      <div class="field">
        <label for="hk">{t('Key trong vault')}</label>
        <select id="hk" class="input" value={keyId} onchange={onKeySelect} aria-invalid={!!fieldErr.key} aria-describedby="hk-err">
          {#if !keys.length}<option value="">{t('Chưa có key nào')}</option>{/if}
          {#each keys as k (k.id)}<option value={k.id}>{k.name}</option>{/each}
          <option value="__import">{t('Thêm key từ file…')}</option>
        </select>
        {#if fieldErr.key}<span class="err" id="hk-err">{fieldErr.key}</span>{/if}
      </div>
      {#if importing}
        <ImportKey
          ondone={(k) => {
            keys = [...keys, k];
            keyId = k.id;
            importing = false;
          }}
          oncancel={() => (importing = false)}
        />
      {/if}
    {/if}

    <div class="row">
      <div class="field exp">
        <label for="he">{t('Ngày hết hạn')}</label>
        <input id="he" class="input" type="date" bind:value={expiresAt} min="2000-01-01" max="2999-12-31" />
        {#if isDate(expiresAt)}
          <div class="plus">
            <button class="btn" type="button" title={t('Gia hạn thêm 1 tháng')} onclick={() => (expiresAt = addMonths(expiresAt, 1))}>{t('+1 tháng')}</button>
            <button class="btn" type="button" title={t('Gia hạn thêm 1 năm')} onclick={() => (expiresAt = addYears(expiresAt, 1))}>{t('+1 năm')}</button>
          </div>
        {:else}
          <span class="hint">{t('Để trống nếu không cần nhắc gia hạn.')}</span>
        {/if}
      </div>
      <div class="field">
        <label for="ht">{t('Ghi chú')}</label>
        <textarea id="ht" class="input" rows="3" bind:value={note} placeholder={t('Ví dụ: nhà cung cấp, gói cước')}></textarea>
      </div>
    </div>

    <label class="check" for="old">
      <input id="old" type="checkbox" bind:checked={legacy} />
      <span>{t('Cho phép thuật toán SSH cũ')}<span class="hint">{t('Chỉ bật khi VPS đời cũ báo lỗi kết nối.')}</span></span>
    </label>

    {#if installMsg}<p class="ok" role="status">{installMsg}</p>{/if}
    <p class="err" role="alert">{error}</p>

    <div class="actions">
      <div class="btns">
        <button class="btn primary" type="submit" disabled={busy}>{t('Lưu')}</button>
        <button class="btn" type="button" onclick={() => save(true)} disabled={busy}>{t('Lưu và kết nối')}</button>
      </div>
      {#if editing}
        <button class="btn danger" type="button" onclick={() => (confirmDelete = true)} disabled={busy}>{t('Xóa')}</button>
      {/if}
    </div>
  </form>
</section>

{#if confirmDelete && orig}
  <Confirm
    title={t('Xóa {0}?', orig.name)}
    text={t('Host này sẽ bị xóa khỏi danh sách, kể cả mật khẩu đã lưu. Không hoàn tác được.')}
    action={t('Xóa host')}
    run={async () => {
      await api.DeleteHost(orig.id);
      closePanel();
      await loadList();
    }}
    onclose={() => (confirmDelete = false)}
  />
{/if}

<style>
  .form { display: flex; flex-direction: column; gap: 15px; }
  .seg { display: flex; gap: 4px; padding: 4px; border-radius: var(--r-box); background: var(--bg); }
  /* Equal thirds, but a longer label (English) takes the room it needs. */
  .seg button { flex: 1 1 0; min-width: max-content; white-space: nowrap; height: 34px; padding: 0 6px; border: 0; border-radius: var(--r-ghost); background: transparent; color: var(--text); font-size: 13px; font-weight: 600; }
  .seg button:hover { background: var(--bg-hover); }
  .seg button[aria-pressed='true'] { background: var(--bg-seg-on); }
  .mach { display: flex; flex-direction: column; align-items: flex-start; gap: 10px; }
  .mach .note-info .linkbtn { color: var(--accent); }
  .hint { font-size: 13px; color: var(--text-4); }
  .ok { color: var(--info-text); font-size: 13px; }
  /* Renewal date beside the note, the usual edit (+1) right under it. */
  .row > .exp { flex: 0 0 158px; }
  .exp .hint { font-size: 12px; line-height: 1.35; }
  .plus { display: flex; gap: 6px; }
  .plus .btn { flex: 1; height: 30px; padding: 0 6px; font-size: 12.5px; }
  .actions { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 10px; }
  .btns { display: flex; flex-wrap: wrap; gap: 10px; }
</style>
