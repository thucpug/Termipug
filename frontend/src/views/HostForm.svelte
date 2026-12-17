<script lang="ts">
  import GroupPicker from '../components/GroupPicker.svelte';
  import Confirm from '../components/Confirm.svelte';
  import Icon from '../components/Icon.svelte';
  import ImportKey from '../components/ImportKey.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import { api, errText } from '../lib/api';
  import { DISTRO_CHOICES, isRdp, RDP_PORT, WINDOWS } from '../lib/distro';
  import { t } from '../lib/i18n.svelte';
  import { app, closePanel, go, loadList, openHost, toast } from '../lib/state.svelte';
  import { addMonths, addYears, isDate } from '../lib/expiry';
  import { fmtSyncTime, keyTypeName } from '../lib/text';
  import type { AuthKind, HostInput, KeyView } from '../lib/types';

  let { id }: { id: string } = $props();

  // svelte-ignore state_referenced_locally
  const orig = id ? app.hostById(id) : undefined;
  const editing = !!orig;
  // A host of a group somebody shared with this user.
  const theirs = !!orig?.readOnly;
  // svelte-ignore state_referenced_locally
  const cur = app.groupById(app.group);

  let rdp = $state(isRdp(orig));
  let name = $state(orig?.name ?? '');
  let osChoice = $state(orig?.osManual && !isRdp(orig) ? orig.os : '');
  let addr = $state(orig?.addr ?? '');
  let port = $state(String(orig?.port ?? 22));
  let user = $state(orig?.user ?? 'root');
  let groupIds = $state<string[]>(orig?.groupIds ?? (cur && (!cur.readOnly || cur.canAdd) ? [cur.id] : []));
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
  let confirmPrev = $state(false);
  let hasPrev = $state(orig?.hasPrevPassword ?? false);

  const groups = $derived(app.groups.filter((g) => !g.readOnly));
  // A new host may go into a group shared with this user instead of its own groups.
  const received = $derived(editing ? [] : app.groups.filter((g) => g.readOnly && g.canAdd));
  /** The shared group whose members all see this host, if it is in one. */
  const sharedGroup = $derived(theirs ? app.groupById(orig!.groupIds[0]) : received.find((g) => groupIds.includes(g.id)));
  const forGroup = $derived(theirs || !!sharedGroup);
  const mk = $derived(app.machineKey);

  const SSH = { port: '22', user: 'root' };
  const RDP = { port: String(RDP_PORT), user: 'Administrator' };

  const AUTH: { k: AuthKind; label: string }[] = $derived([
    { k: 'password', label: t('Mật khẩu') },
    ...(forGroup ? [] : [{ k: 'machine' as AuthKind, label: t('Key máy này') }]),
    { k: 'vault', label: t('Key trong vault') },
  ]);

  // This computer's key cannot work for the others in the group.
  $effect(() => {
    if (forGroup && auth === 'machine') auth = 'password';
  });

  $effect(() => {
    api.Keys().then((k) => {
      keys = k ?? [];
      if (auth === 'vault' && !keyId && keys.length) keyId = keys[0].id;
    }).catch(() => {});
  });

  /** Port and user follow the choice as long as they are the usual ones. */
  function setRdp(on: boolean) {
    if (rdp === on) return;
    rdp = on;
    const [from, to] = on ? [SSH, RDP] : [RDP, SSH];
    if (port.trim() === from.port) port = to.port;
    if (user.trim() === from.user) user = to.user;
  }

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
    if (!rdp && auth === 'vault' && !keyId) f.key = t('Chọn một key.');
    fieldErr = f;
    return Object.keys(f).length === 0;
  }

  function input(): HostInput {
    const manual = rdp || osChoice !== '';
    return {
      id: orig?.id ?? '',
      name: name.trim(),
      addr: addr.trim(),
      port: Number(port),
      user: user.trim(),
      groupIds,
      auth: rdp ? 'password' : auth,
      keyId: !rdp && auth === 'vault' ? keyId : '',
      // untouched = keep the saved one
      password: pwTouched ? password : editing ? null : password,
      os: rdp ? WINDOWS : manual ? osChoice : orig?.osManual || isRdp(orig) ? '' : (orig?.os ?? ''),
      osManual: manual,
      note: forGroup ? '' : note.trim(),
      legacyAlgos: !rdp && legacy,
      expiresAt: forGroup ? '' : expiresAt,
    };
  }

  async function save(connect: boolean) {
    if (busy || !validate()) return;
    busy = true;
    error = '';
    const before = new Map(app.groups.map((g) => [g.id, g.unshared ?? 0]));
    try {
      const v = await api.SaveHost(input());
      await loadList();
      closePanel();
      // Put into a group the user shares, but not ticked there yet: the recipients do not see it.
      const hidden = v.groupIds
        .filter((g) => !orig?.groupIds.includes(g))
        .map((g) => app.groupById(g))
        .find((g) => g && !g.readOnly && g.shared && (g.unshared ?? 0) > (before.get(g.id) ?? 0));
      if (hidden)
        toast(() =>
          editing
            ? t('Đã lưu {0}, nhưng người nhận nhóm {1} chưa thấy host này cho tới khi bạn tích nó trong Chia sẻ.', v.name, hidden.name)
            : t('Đã thêm {0}, nhưng người nhận nhóm {1} chưa thấy host này cho tới khi bạn tích nó trong Chia sẻ.', v.name, hidden.name),
        );
      if (connect) await openHost(v);
      else if (!hidden) toast(() => (editing ? t('Đã lưu {0}.', v.name) : t('Đã thêm {0}.', v.name)));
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
  {#if orig?.editedBy}
    <p class="edited">{t('{0} sửa lúc {1}', orig.editedBy, fmtSyncTime(orig.editedAt))}</p>
  {/if}
  {#if sharedGroup}
    <div class="note-info"><Icon name="people" size={16} stroke="#7CC4D8" /><span>{t('Cả nhóm {0} sẽ thấy host này và mật khẩu của nó.', sharedGroup.name)}</span></div>
  {/if}

  <form
    class="form"
    novalidate
    onsubmit={(e) => {
      e.preventDefault();
      void save(false);
    }}
  >
    <div class="field">
      <span class="label" id="via-label">{t('Kết nối bằng')}</span>
      <div class="seg" role="group" aria-labelledby="via-label">
        <button type="button" aria-pressed={!rdp} onclick={() => setRdp(false)}>SSH</button>
        <button type="button" aria-pressed={rdp} onclick={() => setRdp(true)}>Remote Desktop (Windows)</button>
      </div>
    </div>

    <div class="row">
      <div class="field" style:flex="3 1 0">
        <label for="hn">{t('Tên')}</label>
        <input id="hn" class="input" bind:value={name} autocomplete="off" placeholder={addr || t('Ví dụ: Game 01')} />
      </div>
      {#if !rdp}
      <div class="field" style:flex="2 1 0">
        <label for="ho">{t('Logo')}</label>
        <select id="ho" class="input" bind:value={osChoice}>
          <option value="">{t('Tự nhận diện')}</option>
          {#each DISTRO_CHOICES as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
        </select>
      </div>
      {/if}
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
        {#if theirs}
          <span class="label">{t('Nhóm')}</span>
          <span class="input fixed" title={sharedGroup?.sharedBy ? t('{0} chia sẻ cho bạn', sharedGroup.sharedBy) : undefined}>{sharedGroup?.name ?? ''}</span>
        {:else}
          <label for="hg">{t('Nhóm')}</label>
          <GroupPicker id="hg" {groups} {received} bind:value={groupIds} />
        {/if}
      </div>
    </div>

    {#if !rdp}
    <div class="field">
      <span class="label" id="auth-label">{t('Đăng nhập bằng')}</span>
      <div class="seg" role="group" aria-labelledby="auth-label">
        {#each AUTH as a (a.k)}
          <button type="button" aria-pressed={auth === a.k} onclick={() => (auth = a.k)}>{a.label}</button>
        {/each}
      </div>
    </div>
    {/if}

    {#if rdp || auth === 'password'}
      <div class="field">
        <label for="hw">{t('Mật khẩu')}</label>
        <PasswordInput
          id="hw"
          bind:value={password}
          placeholder={orig?.hasPassword && !pwTouched ? t('Đã lưu. Bấm con mắt để xem') : t('Để trống thì hỏi khi kết nối')}
          onreveal={reveal}
          oninput={() => (pwTouched = true)}
        />
        {#if hasPrev}
          <button class="linkbtn small" type="button" onclick={() => (confirmPrev = true)}>{t('Dùng lại mật khẩu trước')}</button>
        {/if}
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
          {#if keyId && !keys.some((k) => k.id === keyId)}<option value={keyId}>{t('Key đang dùng')}</option>{/if}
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

    {#if !forGroup}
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
    {/if}

    {#if !rdp}
    <label class="check" for="old">
      <input id="old" type="checkbox" bind:checked={legacy} />
      <span>{t('Cho phép thuật toán SSH cũ')}<span class="hint">{t('Chỉ bật khi VPS đời cũ báo lỗi kết nối.')}</span></span>
    </label>
    {/if}

    {#if installMsg}<p class="ok" role="status">{installMsg}</p>{/if}
    <p class="err" role="alert">{error}</p>

    <div class="actions">
      <div class="btns">
        <button class="btn primary" type="submit" disabled={busy}>{t('Lưu')}</button>
        <button class="btn" type="button" onclick={() => save(true)} disabled={busy}>{t('Lưu và kết nối')}</button>
      </div>
      {#if editing && (!theirs || orig?.canDelete)}
        <button class="btn danger" type="button" onclick={() => (confirmDelete = true)} disabled={busy}>{theirs ? t('Xóa khỏi nhóm') : t('Xóa')}</button>
      {/if}
    </div>
  </form>
</section>

{#if confirmDelete && orig}
  <Confirm
    title={theirs ? t('Xóa {0} khỏi nhóm {1}?', orig.name, sharedGroup?.name ?? '') : t('Xóa {0}?', orig.name)}
    text={theirs
      ? t('Mọi người trong nhóm {0} sẽ mất host này, kể cả mật khẩu đã lưu. Không hoàn tác được.', sharedGroup?.name ?? '')
      : t('Host này sẽ bị xóa khỏi danh sách, kể cả mật khẩu đã lưu. Không hoàn tác được.')}
    action={theirs ? t('Xóa khỏi nhóm') : t('Xóa host')}
    run={async () => {
      await api.DeleteHost(orig.id);
      closePanel();
      await loadList();
    }}
    onclose={() => (confirmDelete = false)}
  />
{/if}

{#if confirmPrev && orig}
  <Confirm
    title={t('Dùng lại mật khẩu trước của {0}?', orig.name)}
    text={t('Host này quay về mật khẩu đã lưu trước lần đổi gần nhất. Mọi người trong nhóm cũng dùng mật khẩu đó.')}
    action={t('Dùng lại mật khẩu trước')}
    run={async () => {
      await api.RestorePassword(orig.id);
      await loadList();
      hasPrev = app.hostById(orig.id)?.hasPrevPassword ?? false;
      password = '';
      pwTouched = false;
      toast(() => t('Đã dùng lại mật khẩu trước của {0}.', orig.name));
    }}
    onclose={() => (confirmPrev = false)}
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
  .edited { margin-top: -6px; font-size: 13px; color: var(--text-4); overflow-wrap: anywhere; }
  .note-info :global(svg) { flex: none; margin-top: 1px; }
  .fixed { display: block; line-height: 40px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text-2); background: transparent; }
  .small { align-self: flex-start; font-size: 13px; }
  .ok { color: var(--info-text); font-size: 13px; }
  /* Renewal date beside the note, the usual edit (+1) right under it. */
  .row > .exp { flex: 0 0 158px; }
  .exp .hint { font-size: 12px; line-height: 1.35; }
  .plus { display: flex; gap: 6px; }
  .plus .btn { flex: 1; height: 30px; padding: 0 6px; font-size: 12.5px; }
  .actions { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 10px; }
  .btns { display: flex; flex-wrap: wrap; gap: 10px; }
</style>
