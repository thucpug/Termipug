<script lang="ts">
  import { SvelteSet } from 'svelte/reactivity';
  import Confirm from '../components/Confirm.svelte';
  import Icon from '../components/Icon.svelte';
  import { api, copyText, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { app, closePanel, guardPanel, loadList, openPanel, toast } from '../lib/state.svelte';
  import { fmtDate, fold } from '../lib/text';
  import type { ShareHost, ShareInfo } from '../lib/types';

  let { groupId }: { groupId: string } = $props();

  let info = $state<ShareInfo | null>(null);
  let email = $state(''); // what is being typed
  let fieldErr = $state('');
  let emailEl = $state<HTMLInputElement>();
  // Addresses waiting for "Chia sẻ", each with its role. A new one takes the role chosen last.
  type Waiting = { email: string; edit: boolean; sending: boolean; error: string };
  let waiting = $state<Waiting[]>([]);
  let lastEdit = $state(false);
  let leaveNext = $state<(() => void) | null>(null);
  let busy = $state(false);
  let removing = $state('');
  let error = $state('');
  let loadErr = $state('');
  let newCode = $state(false);
  let confirmAll = $state(false);
  let googleBusy = $state(false);

  // Ticks as the user sees them. Once the group is shared, every change goes to Go
  // in order, one call at a time, always with the latest ticks.
  const want = new SvelteSet<string>();
  let saved = new Set<string>(); // what Go confirmed last
  let saving = $state(false);
  let dirty = false;
  let hostErr = $state('');
  let query = $state('');

  // Roles being changed, by email; shown in place of what Go reported until it answers.
  let roles = $state<Record<string, boolean>>({});
  const roleBusy = new Set<string>();
  const roleDirty = new Set<string>();
  let roleErr = $state('');

  const group = $derived(app.groupById(groupId));
  const loggedIn = $derived(app.sync.state !== 'off' && !!app.sync.email);
  const shared = $derived(!!info?.recipients.length);
  const hosts = $derived(info?.hosts ?? []);
  const shareable = $derived(hosts.filter((h) => !h.blocked));
  const visible = $derived.by(() => {
    const words = fold(query.trim()).split(/\s+/).filter(Boolean);
    if (!words.length) return hosts;
    return hosts.filter((h) => words.every((w) => fold(`${h.name} ${h.addr} ${h.addedBy}`).includes(w)));
  });
  const visibleOk = $derived(visible.filter((h) => !h.blocked));
  const ticked = $derived(hosts.filter((h) => want.has(h.id)).length);
  const allOn = $derived(visibleOk.length > 0 && visibleOk.every((h) => want.has(h.id)));
  const someOn = $derived(!allOn && visibleOk.some((h) => want.has(h.id)));

  function setWant(ids: Iterable<string>) {
    want.clear();
    for (const id of ids) want.add(id);
  }

  /** Takes what Go says. Before anybody has the group, everything that can be shared is ticked. */
  function take(i: ShareInfo) {
    info = i;
    const hs = i.hosts ?? [];
    saved = new Set(hs.filter((h) => h.shared && !h.blocked).map((h) => h.id));
    if (saving) return;
    setWant(i.recipients.length ? saved : hs.filter((h) => !h.blocked).map((h) => h.id));
  }

  async function load() {
    loadErr = '';
    try {
      take(await api.ShareInfo(groupId));
    } catch (e) {
      loadErr = errText(e);
    }
  }
  $effect(() => {
    void load();
  });

  function tick(h: ShareHost, on: boolean) {
    if (h.blocked) return;
    if (on) want.add(h.id);
    else want.delete(h.id);
    if (shared) void push();
  }

  function tickAll(on: boolean) {
    for (const h of visibleOk) {
      if (on) want.add(h.id);
      else want.delete(h.id);
    }
    if (shared) void push();
  }

  async function push() {
    if (saving) {
      dirty = true;
      return;
    }
    saving = true;
    hostErr = '';
    try {
      do {
        dirty = false;
        const sent = new Set(want);
        try {
          const r = await api.SetSharedHosts(groupId, [...sent]);
          info = r;
          saved = new Set((r.hosts ?? []).filter((h) => h.shared && !h.blocked).map((h) => h.id));
          if (!dirty) setWant(saved);
        } catch (e) {
          hostErr = errText(e);
          // Put back what this call tried to change; later clicks stay and go next.
          for (const id of new Set([...sent, ...saved])) {
            if (sent.has(id) === saved.has(id) || want.has(id) !== sent.has(id)) continue;
            if (saved.has(id)) want.add(id);
            else want.delete(id);
          }
        }
      } while (dirty);
    } finally {
      saving = false;
      void loadList();
    }
  }

  function roleOf(r: { email: string; canEdit: boolean }): boolean {
    return roles[r.email] ?? r.canEdit;
  }

  async function setRole(m: string, on: boolean) {
    roles[m] = on;
    if (roleBusy.has(m)) {
      roleDirty.add(m);
      return;
    }
    roleBusy.add(m);
    roleErr = '';
    try {
      do {
        roleDirty.delete(m);
        const v = roles[m];
        try {
          info = await api.SetRecipientRole(groupId, m, v);
        } catch (e) {
          roleErr = errText(e);
          if (!roleDirty.has(m)) break;
        }
      } while (roleDirty.has(m));
    } finally {
      roleBusy.delete(m);
      delete roles[m];
    }
  }

  const SEP = /[\s,;]+/;
  const isMail = (m: string) => /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(m);

  /** Why an address cannot be added; empty when it can. */
  function refuse(m: string): string {
    if (!isMail(m)) return t('Gmail chưa đúng dạng ten@gmail.com.');
    const k = m.toLowerCase();
    if (app.sync.email && k === app.sync.email.toLowerCase()) return t('Đây là Gmail của bạn.');
    if (waiting.some((w) => w.email.toLowerCase() === k)) return t('{0} đã có trong danh sách chờ.', m);
    if (info?.recipients.some((r) => r.email.toLowerCase() === k)) return t('Đã chia sẻ với {0} rồi.', m);
    return '';
  }

  /** Puts the addresses of text on the waiting list; returns those refused, with the first reason shown. */
  function add(text: string): string[] {
    const bad: string[] = [];
    let why = '';
    for (const m of text.split(SEP).filter(Boolean)) {
      const r = refuse(m);
      if (r) {
        bad.push(m);
        why ||= r;
      } else waiting.push({ email: m, edit: lastEdit, sending: false, error: '' });
    }
    fieldErr = why;
    return bad;
  }

  // A separator typed after an address adds it; the rest stays in the field.
  function onInput(e: Event) {
    email = (e.currentTarget as HTMLInputElement).value;
    fieldErr = '';
    error = '';
    if (!SEP.test(email)) return;
    const parts = email.split(SEP);
    const rest = /[\s,;]$/.test(email) ? '' : parts.pop()!;
    email = [...add(parts.join(' ')), rest].filter(Boolean).join(' ');
  }

  function onPaste(e: ClipboardEvent) {
    const text = e.clipboardData?.getData('text') ?? '';
    if (!SEP.test(text.trim())) return;
    e.preventDefault();
    email = add(`${email} ${text}`).join(' ');
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Enter') {
      e.preventDefault();
      if (email.trim()) email = add(email).join(' ');
    } else if (e.key === 'Backspace' && !email && waiting.length && !busy) {
      e.preventDefault();
      waiting.pop();
    }
  }

  function setWaitingRole(w: Waiting, on: boolean) {
    w.edit = on;
    lastEdit = on;
  }

  /** How many "Chia sẻ" would send to, counting a well-formed address still in the field. */
  const sendCount = $derived(waiting.length + (email.trim() && !SEP.test(email.trim()) && !refuse(email.trim()) ? 1 : 0));

  // Sends to each waiting address in turn; those that fail stay, with their error.
  async function share() {
    if (busy) return;
    if (email.trim()) {
      email = add(email).join(' ');
      if (email) return;
    }
    if (!waiting.length) {
      fieldErr = t('Nhập Gmail của người nhận.');
      emailEl?.focus();
      return;
    }
    busy = true;
    error = '';
    const ids = [...want];
    for (const w of [...waiting]) {
      w.sending = true;
      w.error = '';
      try {
        take(await api.ShareGroup(groupId, w.email, ids, w.edit));
        newCode = false;
        waiting.splice(waiting.indexOf(w), 1);
      } catch (e) {
        w.error = errText(e);
        w.sending = false;
      }
    }
    busy = false;
    void loadList();
  }

  // Closing with addresses still waiting asks first.
  $effect(() =>
    guardPanel((next) => {
      if (!waiting.length) return false;
      leaveNext = next;
      return true;
    }),
  );

  async function stop(m: string) {
    removing = m;
    error = '';
    try {
      const before = info?.code;
      const r = await api.Unshare(groupId, m);
      newCode = !!r.code && r.code !== before && r.recipients.length > 0;
      take(r);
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

  let allBox = $state<HTMLInputElement>();
  $effect(() => {
    if (allBox) allBox.indeterminate = someOn;
  });
</script>

{#snippet role(on: boolean, set: (v: boolean) => void, label: string, disabled = false, pending = false)}
  <div class="seg" class:pending role="group" aria-label={label} aria-busy={pending}>
    <button type="button" aria-pressed={!on} onclick={() => set(false)} {disabled}>{t('Xem')}</button>
    <button type="button" aria-pressed={on} onclick={() => set(true)} {disabled}>{t('Sửa')}</button>
  </div>
{/snippet}

{#snippet vpsList()}
  <section class="vps" aria-labelledby="vps-h">
    <div class="vtop">
      <h2 id="vps-h">{t('VPS được chia sẻ')}</h2>
      <span class="count" aria-live="polite">
        {#if saving}<span class="spin" title={t('Đang lưu…')}></span><span class="sr-only">{t('Đang lưu…')}</span>{/if}
        {t('{0}/{1} VPS', ticked, hosts.length)}
      </span>
    </div>
    <p class="pw">{t('Cả người Xem và người Sửa đều đọc được mật khẩu của các VPS đã tích.')}</p>
    {#if hosts.length >= 12}
      <div class="vsearch">
        <Icon name="search" size={15} stroke="#9DA0A8" />
        <label for="vq" class="sr-only">{t('Tìm VPS trong nhóm')}</label>
        <input id="vq" type="text" bind:value={query} placeholder={t('Tìm VPS trong nhóm')} autocomplete="off" spellcheck="false" />
      </div>
    {/if}
    {#if hosts.length}
      <div class="vbox" aria-busy={saving}>
        <label class="vall">
          <input bind:this={allBox} type="checkbox" checked={allOn} disabled={!visibleOk.length} onchange={(e) => tickAll(e.currentTarget.checked)} />
          <span>{t('Chọn tất cả')}</span>
        </label>
        <ul class="vlist">
          {#each visible as h (h.id)}
            <li class:blocked={h.blocked}>
              <label>
                <input type="checkbox" checked={want.has(h.id)} disabled={h.blocked} onchange={(e) => tick(h, e.currentTarget.checked)} aria-describedby={h.blocked ? `why-${h.id}` : undefined} />
                <span class="vt">
                  <span class="vn">{h.name}</span>
                  <span class="va mono">{h.addr}</span>
                  {#if h.addedBy}<span class="by">{t('do {0} thêm', h.addedBy)}</span>{/if}
                </span>
              </label>
              {#if h.blocked}
                <p class="why" id="why-{h.id}">
                  {t('Đăng nhập bằng key cá nhân của bạn nên không chia sẻ được.')}
                  <button class="linkbtn" type="button" onclick={() => openPanel({ kind: 'edit', id: h.id })}>{t('Đổi cách đăng nhập')}</button>
                </p>
              {/if}
            </li>
          {:else}
            <li class="none">{t('Không có VPS nào khớp.')}</li>
          {/each}
        </ul>
      </div>
    {:else}
      <p class="none">{t('Nhóm này chưa có VPS nào.')}</p>
    {/if}
    <p class="err" role="alert">{hostErr}</p>
  </section>
{/snippet}

<section class="panel" aria-labelledby="sh-title">
  <div class="panel-head">
    <h1 id="sh-title">{t('Chia sẻ nhóm {0}', group?.name ?? info?.name ?? '')}</h1>
    <button class="ghost icon-btn" type="button" aria-label={t('Đóng')} onclick={closePanel}><Icon name="close" size={17} /></button>
  </div>
  <p class="lead">{t('Người nhận kết nối được tới các VPS bạn tích. Người có quyền Sửa còn thêm host vào nhóm và sửa host trong nhóm, ai trong nhóm cũng thấy.')}</p>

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
    {#if info && !shared}{@render vpsList()}{/if}

    <div class="add">
      <label for="sm">{t('Gmail người nhận')}</label>
      <input
        id="sm"
        bind:this={emailEl}
        class="input"
        type="text"
        inputmode="email"
        bind:value={email}
        placeholder={waiting.length ? t('Thêm Gmail khác') : t('ten@gmail.com')}
        autocomplete="off"
        spellcheck="false"
        aria-describedby="sm-err sm-help"
        aria-invalid={!!fieldErr}
        oninput={onInput}
        onpaste={onPaste}
        onkeydown={onKey}
      />
      {#if fieldErr}<p class="err" id="sm-err" role="alert">{fieldErr}</p>{:else}<p class="hint" id="sm-help">{t('Nhấn Enter để thêm, rồi nhập Gmail tiếp theo.')}</p>{/if}

      {#if waiting.length}
        <ul class="queue" aria-label={t('Chờ chia sẻ')}>
          {#each waiting as w (w.email)}
            <li class:bad={!!w.error} aria-busy={w.sending}>
              <div class="qrow">
                <span class="qmail">{#if w.sending}<span class="spin" aria-hidden="true"></span>{/if}{w.email}</span>
                {@render role(w.edit, (v) => setWaitingRole(w, v), t('Quyền của {0}', w.email), busy)}
                <button class="ghost icon-btn qx" type="button" aria-label={t('Bỏ {0}', w.email)} onclick={() => waiting.splice(waiting.indexOf(w), 1)} disabled={busy}><Icon name="close" size={14} /></button>
              </div>
              {#if w.error}<p class="err">{w.error}</p>{/if}
            </li>
          {/each}
        </ul>
      {/if}

      <p class="hint" id="sm-roles">{t('Xem: kết nối và dùng lệnh lưu sẵn. Sửa: thêm host vào nhóm, đổi địa chỉ và mật khẩu cho cả nhóm.')}</p>
      <div>
        <button class="btn primary" type="button" onclick={share} disabled={busy}>
          {#if busy}<span class="spin"></span>{/if}{sendCount ? t('Chia sẻ với {0} người', sendCount) : t('Chia sẻ')}
        </button>
      </div>
    </div>
    <p class="err" role="alert">{error}</p>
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
              <span class="acts">
                {@render role(roleOf(r), (v) => void setRole(r.email, v), t('Quyền của {0}', r.email), removing === r.email, r.email in roles)}
                <button class="ghost warn stop" type="button" aria-label={t('Ngừng chia sẻ với {0}', r.email)} onclick={() => stop(r.email)} disabled={removing !== ''}>
                  {removing === r.email ? t('Đang ngừng…') : t('Ngừng')}
                </button>
              </span>
            </li>
          {/each}
        </ul>
        <p class="err" role="alert">{roleErr}</p>
      {/if}

      {#if shared}{@render vpsList()}{/if}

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

      {#if info.recipients.length}
        <div class="bottom">
          <button class="btn danger" type="button" onclick={() => (confirmAll = true)}>{t('Ngừng chia sẻ cả nhóm')}</button>
        </div>
      {/if}
    {/if}
  {/if}
</section>

{#if leaveNext}
  <Confirm
    title={t('Bỏ các Gmail chưa gửi?')}
    text={t('{0} Gmail đang chờ chưa được chia sẻ. Đóng bảng này thì chúng bị bỏ.', waiting.length)}
    action={t('Bỏ và đóng')}
    run={async () => {
      const next = leaveNext;
      waiting = [];
      next?.();
    }}
    onclose={() => (leaveNext = null)}
  />
{/if}

{#if confirmAll}
  <Confirm
    title={t('Ngừng chia sẻ nhóm {0}?', group?.name ?? '')}
    text={t('Mọi người nhận sẽ không còn thấy nhóm này. Mã chia sẻ cũ hết hiệu lực.')}
    action={t('Ngừng chia sẻ')}
    run={async () => {
      take(await api.Unshare(groupId, ''));
      newCode = false;
      void loadList();
    }}
    onclose={() => (confirmAll = false)}
  />
{/if}

<style>
  .add { display: flex; flex-direction: column; gap: 8px; }
  .add > label { font-size: 13px; color: var(--text-2); }
  .add > .err, .add > #sm-help { margin-top: -3px; }
  .queue { list-style: none; margin: 0; padding: 4px; border-radius: var(--r-box); background: var(--bg); display: flex; flex-direction: column; gap: 2px; }
  .queue li { padding: 4px 4px 4px 10px; border-radius: var(--r-ghost); }
  .queue li.bad { background: var(--danger-bg); }
  .queue li .err { padding: 2px 0 4px; }
  .qrow { display: flex; align-items: center; gap: 8px; }
  .qmail { flex: 1; min-width: 0; display: flex; align-items: center; gap: 8px; font-weight: 600; overflow-wrap: anywhere; }
  .qmail .spin { flex: none; width: 11px; height: 11px; color: var(--text-4); }
  .qx { width: 30px; height: 30px; flex: none; }
  .hint { font-size: 12.5px; line-height: 1.45; color: var(--text-4); }

  /* View / Edit */
  .seg { flex: none; display: flex; gap: 3px; padding: 3px; border-radius: var(--r-box); background: var(--bg); }
  .seg button { height: 30px; min-width: 44px; padding: 0 9px; border: 0; border-radius: var(--r-ghost); background: transparent; color: var(--text-3); font-size: 13px; font-weight: 600; white-space: nowrap; }
  .seg button:hover:not(:disabled) { background: var(--bg-hover); color: var(--text); }
  .seg button[aria-pressed='true'] { background: var(--bg-seg-on); color: var(--text); }
  .seg button:disabled { opacity: 0.55; }
  .seg.pending button[aria-pressed='true'] { background: var(--bg-chip-on); color: var(--text-3); }

  .people { list-style: none; margin: 0; padding: 0; }
  .people li { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 10px 0; border-bottom: 1px solid var(--line); }
  .who { min-width: 0; }
  .mail { display: block; font-weight: 600; overflow-wrap: anywhere; }
  .since { font-size: 13px; color: var(--text-4); }
  .acts { flex: none; display: flex; align-items: center; gap: 6px; }
  .stop { height: 34px; padding: 0 10px; flex: none; }
  .code { display: flex; flex-direction: column; gap: 8px; padding: 14px; border-radius: var(--r-box); background: var(--bg); }
  .code .h { font-weight: 600; }
  .code .val { font-size: 13px; line-height: 1.6; color: var(--accent); overflow-wrap: anywhere; user-select: all; }
  .code .help { font-size: 13px; line-height: 1.5; color: var(--text-3); }
  .bottom { margin-top: auto; }
  .cancel { height: 42px; padding: 0 12px; margin-left: 6px; }

  /* The hosts of the group, ticked = shared */
  .vps { display: flex; flex-direction: column; gap: 8px; }
  .vtop { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; }
  .vtop h2 { font-size: 14px; font-weight: 600; }
  .count { display: flex; align-items: center; gap: 7px; font-size: 13px; color: var(--text-3); font-variant-numeric: tabular-nums; white-space: nowrap; }
  .count .spin { width: 11px; height: 11px; color: var(--text-4); }
  .pw { font-size: 13px; line-height: 1.45; color: var(--text-2); }
  .vsearch {
    display: flex; align-items: center; gap: 8px; height: 36px; padding: 0 10px;
    border: 1px solid var(--line-mid); border-radius: var(--r-ctl); background: var(--bg);
  }
  .vsearch:focus-within { border-color: var(--accent); }
  .vsearch input { flex: 1; min-width: 0; height: 100%; border: 0; outline: 0; background: transparent; color: var(--text); }
  .vsearch input::placeholder { color: #80838c; }
  .vbox { border: 1px solid var(--line); border-radius: var(--r-box); background: var(--bg-card); overflow: hidden; }
  .vbox input { flex: none; width: 17px; height: 17px; margin: 0; accent-color: var(--accent); cursor: pointer; }
  .vbox input:disabled { cursor: not-allowed; }
  .vall { display: flex; align-items: center; gap: 10px; min-height: 40px; padding: 0 12px; border-bottom: 1px solid var(--line); font-weight: 600; cursor: pointer; }
  .vlist { list-style: none; margin: 0; padding: 4px 0; max-height: min(300px, 46vh); overflow-y: auto; }
  .vlist li { padding: 0 4px; }
  .vlist label { display: flex; align-items: center; gap: 10px; min-height: 44px; padding: 5px 8px; border-radius: var(--r-ghost); cursor: pointer; }
  .vlist label:hover { background: var(--bg-ghost-hover); }
  .vlist .blocked label { cursor: default; }
  .vlist .blocked label:hover { background: transparent; }
  .vlist .blocked .vn, .vlist .blocked .va { color: var(--text-4); }
  .vt { min-width: 0; display: flex; flex-wrap: wrap; align-items: baseline; column-gap: 8px; row-gap: 1px; }
  .vn { font-weight: 600; overflow-wrap: anywhere; }
  .va { font-size: 12.5px; color: var(--text-3); overflow-wrap: anywhere; }
  .by { flex-basis: 100%; font-size: 12px; color: var(--info-text); }
  .why { margin: -4px 8px 6px 35px; font-size: 12.5px; line-height: 1.45; color: var(--danger); }
  .why .linkbtn { font-size: 12.5px; }
  .none { padding: 10px 12px; font-size: 13px; color: var(--text-4); }
  p.none { padding: 0; }
</style>
