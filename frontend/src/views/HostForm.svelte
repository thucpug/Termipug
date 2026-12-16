<script lang="ts">
  import Confirm from '../components/Confirm.svelte';
  import Icon from '../components/Icon.svelte';
  import ImportKey from '../components/ImportKey.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import { api, errText } from '../lib/api';
  import { DISTRO_CHOICES } from '../lib/distro';
  import { app, closePanel, go, loadList, openHost, toast } from '../lib/state.svelte';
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

  const AUTH: { k: AuthKind; t: string }[] = [
    { k: 'password', t: 'Mật khẩu' },
    { k: 'machine', t: 'Key máy này' },
    { k: 'vault', t: 'Key trong vault' },
  ];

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
    if (!addr.trim()) f.addr = 'Nhập IP hoặc tên miền.';
    else if (/\s/.test(addr.trim())) f.addr = 'IP hoặc tên miền không được có khoảng trắng.';
    const p = Number(port);
    if (!Number.isInteger(p) || p < 1 || p > 65535) f.port = 'Port từ 1 đến 65535.';
    if (!user.trim()) f.user = 'Nhập user.';
    if (auth === 'vault' && !keyId) f.key = 'Chọn một key.';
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
      else toast(editing ? `Đã lưu ${v.name}.` : `Đã thêm ${v.name}.`);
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
      installMsg = 'Đã cài key lên VPS.';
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
    <h1 id="hf-title">{editing ? 'Sửa host' : 'Thêm host'}</h1>
    <button class="ghost icon-btn" type="button" aria-label="Đóng" onclick={closePanel}><Icon name="close" size={17} /></button>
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
        <label for="hn">Tên</label>
        <input id="hn" class="input" bind:value={name} autocomplete="off" placeholder={addr || 'Ví dụ: Game 01'} />
      </div>
      <div class="field" style:flex="2 1 0">
        <label for="ho">Logo</label>
        <select id="ho" class="input" bind:value={osChoice}>
          <option value="">Tự nhận diện</option>
          {#each DISTRO_CHOICES as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
        </select>
      </div>
    </div>

    <div class="row">
      <div class="field" style:flex="3 1 0">
        <label for="hi">IP hoặc tên miền</label>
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
        <label for="hg">Nhóm</label>
        <select id="hg" class="input" bind:value={groupId}>
          {#each groups as g (g.id)}<option value={g.id}>{g.name}</option>{/each}
          <option value="">Không có nhóm</option>
        </select>
      </div>
    </div>

    <div class="field">
      <span class="label" id="auth-label">Đăng nhập bằng</span>
      <div class="seg" role="group" aria-labelledby="auth-label">
        {#each AUTH as a (a.k)}
          <button type="button" aria-pressed={auth === a.k} onclick={() => (auth = a.k)}>{a.t}</button>
        {/each}
      </div>
    </div>

    {#if auth === 'password'}
      <div class="field">
        <label for="hw">Mật khẩu</label>
        <PasswordInput
          id="hw"
          bind:value={password}
          placeholder={orig?.hasPassword && !pwTouched ? 'Đã lưu. Bấm con mắt để xem' : 'Để trống thì hỏi khi kết nối'}
          onreveal={reveal}
          oninput={() => (pwTouched = true)}
        />
      </div>
    {:else if auth === 'machine'}
      <div class="mach">
        {#if mk && !mk.exists}
          <div class="note-info"><span>Máy này chưa có SSH key. <button class="linkbtn" type="button" onclick={() => go('keys')}>Tạo key</button></span></div>
        {:else}
          <div class="note-info"><span>Dùng key {mk ? keyTypeName(mk.type) : ''} của máy này. VPS phải có public key thì mới vào được.</span></div>
          <button class="btn" type="button" onclick={install} disabled={!editing || installing} title={editing ? undefined : 'Lưu host trước rồi cài key'}>
            {#if installing}<span class="spin"></span>{/if}Cài key lên VPS
          </button>
          {#if !editing}<span class="hint">Lưu host trước rồi cài key.</span>{/if}
        {/if}
      </div>
    {:else}
      <div class="field">
        <label for="hk">Key trong vault</label>
        <select id="hk" class="input" value={keyId} onchange={onKeySelect} aria-invalid={!!fieldErr.key} aria-describedby="hk-err">
          {#if !keys.length}<option value="">Chưa có key nào</option>{/if}
          {#each keys as k (k.id)}<option value={k.id}>{k.name}</option>{/each}
          <option value="__import">Thêm key từ file…</option>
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

    <div class="field">
      <label for="ht">Ghi chú</label>
      <textarea id="ht" class="input" rows="2" bind:value={note} placeholder="Ví dụ: hết hạn 20/03/2027"></textarea>
    </div>

    <label class="check" for="old">
      <input id="old" type="checkbox" bind:checked={legacy} />
      <span>Cho phép thuật toán SSH cũ<span class="hint">Chỉ bật khi VPS đời cũ báo lỗi kết nối.</span></span>
    </label>

    {#if installMsg}<p class="ok" role="status">{installMsg}</p>{/if}
    <p class="err" role="alert">{error}</p>

    <div class="actions">
      <div class="btns">
        <button class="btn primary" type="submit" disabled={busy}>Lưu</button>
        <button class="btn" type="button" onclick={() => save(true)} disabled={busy}>Lưu và kết nối</button>
      </div>
      {#if editing}
        <button class="btn danger" type="button" onclick={() => (confirmDelete = true)} disabled={busy}>Xóa</button>
      {/if}
    </div>
  </form>
</section>

{#if confirmDelete && orig}
  <Confirm
    title="Xóa {orig.name}?"
    text="Host này sẽ bị xóa khỏi danh sách, kể cả mật khẩu đã lưu. Không hoàn tác được."
    action="Xóa host"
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
  .seg button { flex: 1; height: 34px; padding: 0 6px; border: 0; border-radius: var(--r-ghost); background: transparent; color: var(--text); font-size: 13px; font-weight: 600; }
  .seg button:hover { background: var(--bg-hover); }
  .seg button[aria-pressed='true'] { background: var(--bg-seg-on); }
  .mach { display: flex; flex-direction: column; align-items: flex-start; gap: 10px; }
  .mach .note-info .linkbtn { color: var(--accent); }
  .hint { font-size: 13px; color: var(--text-4); }
  .ok { color: var(--info-text); font-size: 13px; }
  .actions { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 10px; }
  .btns { display: flex; flex-wrap: wrap; gap: 10px; }
</style>
