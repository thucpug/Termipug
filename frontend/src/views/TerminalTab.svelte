<script lang="ts">
  import { onMount, tick } from 'svelte';
  import DistroLogo from '../components/DistroLogo.svelte';
  import Icon from '../components/Icon.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import { api, binaryToB64, copyText, errText, readClipboard, textToB64 } from '../lib/api';
  import { app, closeTab, loadList, openPanel, retry, toast, type Tab } from '../lib/state.svelte';
  import { fmtClock, fmtDate, fmtDuration, keyTypeName } from '../lib/text';
  import type { TermView } from '../lib/term';

  let { tab }: { tab: Tab } = $props();

  let host = $state<HTMLDivElement>();
  let view: TermView | null = null;
  let ready = $state(false);
  let loadErr = $state('');
  let needFit = true;
  let sentSize = '';

  const visible = $derived(app.active === tab.key);
  const os = $derived((tab.hostId && app.hostById(tab.hostId)?.os) || tab.os);
  const showTerm = $derived(tab.state === 'open' || (tab.everOpen && (tab.state === 'lost' || tab.state === 'connecting')));

  // clock for "2 giây" / "14 phút"
  let now = $state(Date.now());
  $effect(() => {
    const fast = tab.state === 'connecting';
    const t = setInterval(() => (now = Date.now()), fast ? 1000 : 15000);
    now = Date.now();
    return () => clearInterval(t);
  });

  // ---------- xterm ----------
  onMount(() => {
    let dead = false;
    let ro: ResizeObserver | null = null;
    let timer = 0;
    let selTimer = 0;
    import('../lib/term')
      .then(({ TermView }) => {
        if (dead || !host) return;
        view = new TermView(host, {
          fontFamily: app.settings?.fontFamily || 'Cascadia Mono',
          fontSize: app.termFontSize,
          onData: (s) => send(textToB64(s)),
          onBinary: (s) => send(binaryToB64(s)),
          onResize: (c, r) => pushSize(c, r),
          onKey,
          onSelection: (s) => {
            // selection changes on every mouse move while dragging: copy once it settles
            clearTimeout(selTimer);
            if (app.settings?.copyOnSelect) selTimer = window.setTimeout(() => void copyText(s), 200);
          },
        });
        tab.sink = (b) => view?.write(b, () => ack(b.length));
        for (const b of tab.pending) tab.sink(b);
        tab.pending = [];
        ro = new ResizeObserver(() => {
          clearTimeout(timer);
          timer = window.setTimeout(refit, 60);
        });
        ro.observe(host);
        ready = true;
        refit();
        if (visible && tab.state === 'open') view.focus();
      })
      .catch((e) => (loadErr = errText(e)));
    return () => {
      dead = true;
      clearTimeout(timer);
      clearTimeout(selTimer);
      ro?.disconnect();
      if (tab.sink) tab.sink = null;
      view?.dispose();
      view = null;
    };
  });

  function ack(n: number) {
    if (tab.sid) void api.SessionAck(tab.sid, n).catch(() => {});
  }

  // One call at a time: Wails runs each call on its own goroutine, so calls in
  // flight together could reach the shell in the wrong order.
  let sending: Promise<void> = Promise.resolve();

  function send(b64: string) {
    const sid = tab.sid;
    if (!sid || tab.state !== 'open') return;
    sending = sending.then(() => api.SessionInput(sid, b64)).catch((e) => {
      if (tab.state === 'open') toast(errText(e));
    });
  }

  function pushSize(cols: number, rows: number) {
    const k = `${cols}x${rows}`;
    if (!tab.sid || k === sentSize) return;
    sentSize = k;
    void api.SessionResize(tab.sid, cols, rows).catch(() => {});
  }

  /** Never fit while hidden; remember to do it when shown. */
  function refit() {
    if (!view) return;
    if (!visible || !view.fit()) {
      needFit = true;
      return;
    }
    needFit = false;
    pushSize(view.cols, view.rows);
  }

  // shown again: refit and focus
  $effect(() => {
    if (!visible || !ready) return;
    tick().then(() => {
      if (needFit) refit();
      view?.refresh();
      if (tab.state === 'open' && !searchOpen) view?.focus();
    });
  });

  // sid arrives after the first fit: tell Go the real size
  $effect(() => {
    if (tab.sid && ready && view) pushSize(view.cols, view.rows);
  });

  // shell opened: focus it
  $effect(() => {
    if (tab.state === 'open' && ready && visible) tick().then(() => { refit(); view?.focus(); });
  });

  // font changes from Ctrl +/-/0 or settings
  $effect(() => {
    const size = app.termFontSize;
    const family = app.settings?.fontFamily || 'Cascadia Mono';
    if (!ready || !view) return;
    view.setFont(family, size);
    refit();
  });

  function onKey(e: KeyboardEvent): boolean {
    const k = e.key.toLowerCase();
    if (e.ctrlKey && e.shiftKey && !e.altKey && k === 'c') {
      e.preventDefault();
      const s = view?.selection();
      if (s) void copyText(s);
      return true;
    }
    if (e.ctrlKey && e.shiftKey && !e.altKey && k === 'v') {
      e.preventDefault();
      void pasteClipboard();
      return true;
    }
    if (e.ctrlKey && !e.shiftKey && !e.altKey && k === 'f') {
      e.preventDefault();
      void openSearch();
      return true;
    }
    if (e.ctrlKey && !e.altKey && (e.key === '=' || e.key === '+' || e.code === 'NumpadAdd')) {
      e.preventDefault();
      zoom(1);
      return true;
    }
    if (e.ctrlKey && !e.altKey && (e.key === '-' || e.code === 'NumpadSubtract')) {
      e.preventDefault();
      zoom(-1);
      return true;
    }
    if (e.ctrlKey && !e.altKey && !e.shiftKey && (e.key === '0' || e.code === 'Numpad0')) {
      e.preventDefault();
      app.termFontSize = app.settings?.fontSize || 15;
      return true;
    }
    return false;
  }

  function zoom(d: number) {
    app.termFontSize = Math.max(9, Math.min(28, app.termFontSize + d));
  }

  async function pasteClipboard() {
    try {
      const t = await readClipboard();
      // xterm's paste handles bracketed paste and line endings
      if (t && tab.state === 'open') view?.paste(t);
    } catch (e) {
      toast(errText(e));
    }
  }

  function onContext(e: MouseEvent) {
    if (!app.settings?.copyOnSelect) return;
    e.preventDefault();
    void pasteClipboard();
  }

  // ---------- search ----------
  let searchOpen = $state(false);
  let q = $state('');
  let notFound = $state(false);
  let searchEl = $state<HTMLInputElement>();

  async function openSearch() {
    searchOpen = true;
    const sel = view?.selection();
    if (sel && !sel.includes('\n')) q = sel;
    await tick();
    searchEl?.focus();
    searchEl?.select();
  }

  function find(back = false) {
    if (!view || !q) return;
    notFound = !view.find(q, back);
  }

  function closeSearch() {
    searchOpen = false;
    notFound = false;
    view?.clearFind();
    view?.focus();
  }

  function searchKey(e: KeyboardEvent) {
    if (e.key === 'Enter') {
      e.preventDefault();
      find(e.shiftKey);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      closeSearch();
    }
  }

  // ---------- answers ----------
  let busy = $state(false);
  let answerErr = $state('');
  let pw = $state('');
  let savePw = $state(true);

  async function answer(fn: () => Promise<unknown>) {
    busy = true;
    answerErr = '';
    try {
      await fn();
    } catch (e) {
      answerErr = errText(e);
    } finally {
      busy = false;
    }
  }

  function trust(yes: boolean) {
    void answer(async () => {
      await api.AnswerHostKey(tab.sid, yes);
      if (!yes) closeTab(tab);
    });
  }

  function sendPassword() {
    if (!pw) {
      answerErr = 'Nhập mật khẩu.';
      return;
    }
    const p = pw;
    void answer(async () => {
      await api.AnswerPassword(tab.sid, p, savePw && tab.canSave, true);
      pw = '';
    });
  }

  function cancelPassword(edit: boolean) {
    const hostId = tab.hostId;
    void answer(async () => {
      await api.AnswerPassword(tab.sid, '', false, false).catch(() => {});
      closeTab(tab);
      if (edit && hostId) openPanel({ kind: 'edit', id: hostId });
    });
  }

  function again() {
    void retry(tab, view?.cols || 0, view?.rows || 0);
  }

  function editHost() {
    const id = tab.hostId;
    closeTab(tab);
    openPanel({ kind: 'edit', id });
  }

  // ---------- save quick host ----------
  let saving = $state(false);
  let quickName = $state('');
  let quickErr = $state('');

  async function saveQuick() {
    quickErr = '';
    busy = true;
    try {
      const v = await api.SaveQuickHost(tab.sid, quickName.trim());
      tab.quick = false;
      tab.hostId = v.id;
      tab.title = v.name;
      tab.os = v.os;
      saving = false;
      await loadList();
      toast(`Đã lưu ${v.name}.`);
    } catch (e) {
      quickErr = errText(e);
    } finally {
      busy = false;
    }
  }

  const STATUS = $derived.by(() => {
    switch (tab.state) {
      case 'open':
        return { color: '#7CC4D8', text: `Đã kết nối ${fmtDuration(now - (tab.startedAt || now))}` };
      case 'connecting':
        return { color: '#E8B97A', text: tab.everOpen ? 'Đang kết nối lại' : 'Đang kết nối' };
      case 'hostkey':
        return { color: '#E8B97A', text: 'Chờ xác nhận' };
      case 'hostkey-changed':
        return { color: '#F2A184', text: 'Đã chặn kết nối' };
      case 'password':
        return { color: '#F2A184', text: 'Chưa đăng nhập' };
      default:
        return { color: '#F2A184', text: tab.everOpen ? 'Mất kết nối' : 'Không kết nối được' };
    }
  });
</script>

<section class="tabview" class:hidden={!visible} aria-label="Terminal {tab.title}">
  <h1 class="sr-only">Terminal {tab.title}</h1>
  <div class="screen">
    <!-- xterm lives here for the whole life of the tab, hidden or not -->
    <div class="xterm-host" class:off={!showTerm} bind:this={host} oncontextmenu={onContext} role="presentation"></div>

    {#if loadErr}
      <p class="err loaderr" role="alert">Không mở được terminal: {loadErr}</p>
    {/if}

    {#if searchOpen && showTerm}
      <div class="search" role="search">
        <label for="fs-{tab.key}" class="sr-only">Tìm trong terminal</label>
        <input id="fs-{tab.key}" bind:this={searchEl} class="input" bind:value={q} onkeydown={searchKey} oninput={() => find()} placeholder="Tìm trong terminal" autocomplete="off" spellcheck="false" aria-invalid={notFound} />
        <button class="ghost sb" type="button" aria-label="Kết quả trước" onclick={() => find(true)}><Icon name="up" size={15} /></button>
        <button class="ghost sb" type="button" aria-label="Kết quả sau" onclick={() => find()}><Icon name="down" size={15} /></button>
        <button class="ghost sb" type="button" aria-label="Đóng tìm kiếm" onclick={closeSearch}><Icon name="close" size={15} /></button>
        {#if notFound}<span class="nf" role="status">Không thấy</span>{/if}
      </div>
    {/if}

    {#if !showTerm}
      <div class="card-screen">
        <div class="cbox">
          {#if tab.state === 'connecting'}
            <div class="chead">
              <DistroLogo {os} size={54} />
              <div><h2>Đang kết nối {tab.title}</h2><span class="sub">{tab.message || 'Đang kết nối'}, {fmtDuration(now - tab.connectingSince)}</span></div>
            </div>
            <div class="bar" role="progressbar" aria-label="Đang kết nối"><div class="fill"></div></div>
            <div class="btns"><button class="btn" type="button" onclick={() => closeTab(tab)}>Hủy</button></div>
          {:else if tab.state === 'hostkey' && tab.hostKey}
            <div class="chead">
              <DistroLogo {os} size={54} />
              <div><h2>Lần đầu kết nối {tab.title}</h2><span class="sub">Hãy xác nhận đây đúng là VPS của bạn</span></div>
            </div>
            <div class="fpbox">
              <span class="fl">Fingerprint {keyTypeName(tab.hostKey.type)} của VPS</span>
              <span class="fv mono">{tab.hostKey.fingerprint}</span>
            </div>
            <p class="body">Nếu nhà cung cấp VPS có ghi fingerprint, hãy so hai bên. Termipug sẽ nhớ và báo khi nó thay đổi.</p>
            <p class="err" role="alert">{answerErr}</p>
            <div class="btns">
              <button class="btn primary" type="button" onclick={() => trust(true)} disabled={busy}>Tin và kết nối</button>
              <button class="btn" type="button" onclick={() => trust(false)} disabled={busy}>Hủy</button>
            </div>
          {:else if tab.state === 'hostkey-changed' && tab.hostKey}
            <div class="chead">
              <span class="warntile"><Icon name="warn" size={28} stroke="#F2A184" /></span>
              <div><h2>Đã chặn: {tab.title} đổi key</h2><span class="sub">Chưa gửi mật khẩu nào</span></div>
            </div>
            <p class="body">Chuyện này bình thường nếu bạn vừa cài lại VPS. Nếu không, có thể ai đó đang giả làm VPS của bạn.</p>
            <div class="fpbox">
              <span class="fl">Key đã tin{tab.hostKey.oldAddedAt ? ` từ ${fmtDate(tab.hostKey.oldAddedAt)}` : ''}</span>
              <span class="fv mono">{tab.hostKey.oldFingerprint}</span>
            </div>
            <div class="fpbox bad">
              <span class="fl">Key VPS đưa ra lần này</span>
              <span class="fv mono">{tab.hostKey.fingerprint}</span>
            </div>
            <p class="err" role="alert">{answerErr}</p>
            <div class="btns">
              <button class="btn primary" type="button" onclick={() => trust(false)} disabled={busy}>Đóng</button>
              <button class="btn danger" type="button" onclick={() => trust(true)} disabled={busy}>Tôi vừa cài lại VPS, tin key mới</button>
            </div>
          {:else if tab.state === 'password'}
            <div class="chead">
              <DistroLogo {os} size={54} />
              <div>
                <h2>{tab.canSave ? `Không đăng nhập được ${tab.title}` : `Cần mật khẩu để vào ${tab.title}`}</h2>
                {#if tab.message}<span class="sub">{tab.message}</span>{/if}
              </div>
            </div>
            <form
              class="pwform"
              novalidate
              onsubmit={(e) => {
                e.preventDefault();
                sendPassword();
              }}
            >
              <div class="field">
                <label for="cp-{tab.key}">{tab.canSave ? 'Mật khẩu khác' : 'Mật khẩu'}</label>
                <PasswordInput id="cp-{tab.key}" bind:value={pw} placeholder="Nhập mật khẩu" invalid={!!answerErr} autofocus={visible} describedby="cp-err-{tab.key}" />
              </div>
              {#if tab.canSave && !tab.quick}
                <label class="check" for="cs-{tab.key}"><input id="cs-{tab.key}" type="checkbox" bind:checked={savePw} /><span>Lưu mật khẩu này cho {tab.title}</span></label>
              {/if}
              <p class="err" id="cp-err-{tab.key}" role="alert">{answerErr}</p>
              <div class="btns">
                <button class="btn primary" type="submit" disabled={busy}>Thử lại</button>
                {#if tab.hostId}
                  <button class="btn" type="button" onclick={() => cancelPassword(true)} disabled={busy}>Sửa host</button>
                {:else}
                  <button class="btn" type="button" onclick={() => cancelPassword(false)} disabled={busy}>Hủy</button>
                {/if}
              </div>
            </form>
          {:else}
            <div class="chead">
              <span class="warntile"><Icon name="warn" size={28} stroke="#F2A184" /></span>
              <div><h2>Không kết nối được {tab.title}</h2>{#if tab.message}<span class="sub">{tab.message}</span>{/if}</div>
            </div>
            <div class="btns">
              <button class="btn primary" type="button" onclick={again}>Thử lại</button>
              {#if tab.hostId}<button class="btn" type="button" onclick={editHost}>Sửa host</button>{/if}
              <button class="btn" type="button" onclick={() => closeTab(tab)}>Đóng tab</button>
            </div>
          {/if}
        </div>
      </div>
    {/if}
  </div>

  {#if showTerm && tab.state === 'lost'}
    <div class="lostbar" role="status">
      <span class="lb-text">
        <Icon name="warn" size={20} stroke="#F2A184" />
        <span><strong>Mất kết nối lúc {fmtClock(tab.lostAt || Date.now())}</strong><span class="lb-sub">{tab.message || 'Kết nối bị ngắt'}. Nội dung ở trên vẫn còn.</span></span>
      </span>
      <div class="btns">
        <button class="btn primary" type="button" onclick={again}>Kết nối lại</button>
        <button class="btn" type="button" onclick={() => closeTab(tab)}>Đóng tab</button>
      </div>
    </div>
  {:else if showTerm && tab.state === 'connecting'}
    <div class="lostbar info" role="status">
      <span class="lb-text"><span class="spin"></span><strong>Đang kết nối lại{tab.message ? `: ${tab.message}` : ''}</strong></span>
      <div class="btns"><button class="btn" type="button" onclick={() => closeTab(tab)}>Đóng tab</button></div>
    </div>
  {/if}

  {#if saving}
    <form
      class="savebar"
      novalidate
      onsubmit={(e) => {
        e.preventDefault();
        void saveQuick();
      }}
    >
      <label for="qn-{tab.key}">Tên host</label>
      <input id="qn-{tab.key}" class="input" bind:value={quickName} placeholder={tab.title} autocomplete="off" aria-describedby="qn-err-{tab.key}" />
      <button class="btn primary" type="submit" disabled={busy}>Lưu</button>
      <button class="btn" type="button" onclick={() => (saving = false)}>Hủy</button>
      <span class="err" id="qn-err-{tab.key}" role="alert">{quickErr}</span>
    </form>
  {/if}

  <footer class:open={tab.state === 'open'}>
    <div class="fl-left">
      <span class="st"><span class="sdot" style:background={STATUS.color}></span>{STATUS.text}</span>
      <span class="mono tgt">{tab.target}</span>
      {#if tab.state === 'open'}
        {#if tab.latency}<span class="num">{tab.latency} ms</span>{/if}
        {#if app.settings?.logOutput}<span>Đang ghi log</span>{/if}
      {/if}
    </div>
    {#if tab.state === 'open'}
      <div class="fl-right">
        {#if tab.quick && !saving}
          <button class="ghost fb" type="button" onclick={() => { saving = true; quickName = ''; quickErr = ''; }}>Lưu host</button>
        {/if}
        <button class="ghost fb" type="button" onclick={openSearch} title="Ctrl+F"><Icon name="search" size={15} />Tìm</button>
        <button class="ghost fa" type="button" onclick={() => zoom(-1)} aria-label="Giảm cỡ chữ" title="Ctrl -" style:font-size="12px">A</button>
        <span class="num size" aria-label="Cỡ chữ {app.termFontSize}">{app.termFontSize}</span>
        <button class="ghost fa" type="button" onclick={() => zoom(1)} aria-label="Tăng cỡ chữ" title="Ctrl +" style:font-size="17px">A</button>
        <button class="ghost fb warn" type="button" onclick={() => closeTab(tab)}>Ngắt kết nối</button>
      </div>
    {/if}
  </footer>
</section>

<style>
  .tabview { position: absolute; inset: 0; display: flex; flex-direction: column; background: var(--bg); }
  .tabview.hidden { display: none; }
  .screen { position: relative; flex: 1; min-height: 0; }
  .xterm-host { position: absolute; inset: 16px 8px 8px 20px; }
  .xterm-host.off { visibility: hidden; }
  .xterm-host :global(.xterm) { height: 100%; }
  .xterm-host :global(.xterm-viewport) { background: var(--bg) !important; }
  .loaderr { position: absolute; top: 16px; left: 20px; }

  .search {
    position: absolute; top: 8px; right: 16px; z-index: 5; display: flex; align-items: center; gap: 4px;
    padding: 6px; border-radius: var(--r-box); background: var(--bg-panel); border: 1px solid var(--line-mid);
    box-shadow: 0 8px 22px rgba(0, 0, 0, 0.4);
  }
  .search .input { width: 220px; height: 34px; }
  .sb { display: grid; place-items: center; width: 32px; height: 32px; padding: 0; }
  .nf { font-size: 12px; color: var(--danger); padding: 0 6px; }

  .card-screen { position: absolute; inset: 0; overflow-y: auto; display: flex; align-items: center; justify-content: center; padding: 32px 20px; background: var(--bg); }
  .cbox { width: 100%; max-width: 560px; display: flex; flex-direction: column; gap: 18px; }
  .chead { display: flex; align-items: center; gap: 16px; }
  .chead h2 { font-size: 21px; font-weight: 600; line-height: 1.3; }
  .sub { color: var(--text-3); }
  .warntile { flex: none; display: grid; place-items: center; width: 54px; height: 54px; border-radius: 10px; background: var(--danger-tile); }
  .bar { height: 4px; border-radius: 2px; background: var(--line); overflow: hidden; }
  .fill { width: 40%; height: 4px; border-radius: 2px; background: var(--accent); animation: go 1.4s ease-in-out infinite; }
  @keyframes go { from { transform: translateX(-100%); } to { transform: translateX(260%); } }
  .fpbox { display: flex; flex-direction: column; gap: 5px; padding: 13px 16px; border-radius: var(--r-box); background: var(--bg-card); border: 1px solid var(--line-mid); }
  .fpbox.bad { border-color: var(--danger-line-strong); }
  .fl { font-size: 13px; color: var(--text-3); }
  .fv { font-size: 13.5px; line-height: 1.55; overflow-wrap: anywhere; user-select: text; }
  .body { font-size: 15px; line-height: 1.6; color: var(--text-body); }
  .btns { display: flex; flex-wrap: wrap; gap: 10px; }
  .pwform { display: flex; flex-direction: column; gap: 18px; }

  .lostbar { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; padding: 14px 20px; background: var(--danger-bg); }
  .lostbar.info { background: var(--info-bg); padding: 10px 20px; }
  .lostbar.info .spin { color: var(--info); }
  .lb-text { display: flex; align-items: center; gap: 12px; }
  .lb-sub { display: block; color: var(--danger-fg); }

  .savebar { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; padding: 10px 20px; background: var(--bg-panel); border-top: 1px solid var(--line); }
  .savebar label { font-size: 13px; color: var(--text-2); }
  .savebar .input { width: 240px; }

  footer {
    flex: none; display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 4px 20px;
    min-height: 45px; padding: 5px 20px; background: var(--bg-panel); border-top: 1px solid var(--line); font-size: 13px; color: var(--text-3);
  }
  footer.open { padding: 5px 10px 5px 20px; }
  .fl-left { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 20px; min-width: 0; }
  .st { display: flex; align-items: center; gap: 8px; color: var(--text); }
  .sdot { width: 8px; height: 8px; border-radius: 50%; }
  .tgt { font-size: 12.5px; }
  .num { font-variant-numeric: tabular-nums; }
  .fl-right { display: flex; align-items: center; gap: 2px; }
  .fb { display: flex; align-items: center; gap: 7px; height: 34px; padding: 0 11px; }
  .fa { width: 36px; height: 34px; padding: 0; font-weight: 600; }
  .size { min-width: 22px; text-align: center; }
</style>
