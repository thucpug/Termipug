<script lang="ts" module>
  import { lazy } from '../lib/lazy';

  const FilePanel = lazy(() => import('../components/FilePanel.svelte'));
</script>

<script lang="ts">
  import type { LineTracker } from '../lib/lineTracker';
  import { nextWord, suggest } from '../lib/suggest';
  import Commands from '../components/Commands.svelte';
  import SplitPicker from '../components/SplitPicker.svelte';
  import ThemePicker from '../components/ThemePicker.svelte';
  import { themeOf } from '../lib/themes';
  import { onScreen } from '../lib/onscreen';
  import { onMount, tick } from 'svelte';
  import DistroLogo from '../components/DistroLogo.svelte';
  import Icon from '../components/Icon.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import Tunnels from '../components/Tunnels.svelte';
  import UploadDrop from '../components/UploadDrop.svelte';
  import VpsStats from '../components/VpsStats.svelte';
  import { api, binaryToB64, copyText, errText, readClipboard, textToB64 } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { MAX_PANES } from '../lib/split.svelte';
  import { app, closeTab, commandHistory, leaveSplit, loadList, openPanel, rememberCommand, retry, setSuggestList, stopRetry, toast, type Tab } from '../lib/state.svelte';
  import { fmtClock, fmtDate, fmtDuration, keyTypeName } from '../lib/text';
  import type { TermView } from '../lib/term';

  let { tab }: { tab: Tab } = $props();

  let host = $state<HTMLDivElement>();
  let view: TermView | null = null;
  let ready = $state(false);
  let loadErr = $state('');
  let needFit = true;
  let sentSize = '';

  // In a split several terminals are visible; the focused one is app.active.
  const split = $derived(app.splitOf(tab.key));
  const visible = $derived(app.shown(tab.key));
  const focused = $derived(app.active === tab.key);
  const rect = $derived(split?.rect(tab.key));
  const theme = $derived(themeOf(app.settings?.termTheme));
  const os = $derived((tab.hostId && app.hostById(tab.hostId)?.os) || tab.os);
  const showTerm = $derived(tab.state === 'open' || (tab.everOpen && (tab.state === 'lost' || tab.state === 'connecting')));

  // clock for "2 giây" / "14 phút"
  let now = $state(Date.now());
  $effect(() => {
    const fast = tab.state === 'connecting' || tab.retryAt > 0;
    const timer = setInterval(() => (now = Date.now()), fast ? 1000 : 15000);
    now = Date.now();
    return () => clearInterval(timer);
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
          theme,
          fontFamily: app.settings?.fontFamily || 'Cascadia Mono',
          fontSize: app.termFontSize,
          onData: (s, typed) => {
            type(s);
            if (typed && !alone) for (const o of others()) o.typeIn?.(s);
          },
          onBinary: (s) => send(binaryToB64(s)),
          onResize: (c, r) => pushSize(c, r),
          onKey,
          onSelection: (s) => {
            // selection changes on every mouse move while dragging: copy once it settles
            clearTimeout(selTimer);
            if (app.settings?.copyOnSelect) selTimer = window.setTimeout(() => void copyText(s), 200);
          },
        });
        view.highlight(!app.settings?.noHighlight);
        tracker = view.track({ onChange: onLine, onCommand, latency: () => tab.latency || 50 });
        tab.paste = (s) => {
          pasteHere(s);
          view?.focus();
        };
        tab.typeIn = (s) => {
          // A paste is marked only where the program wants that, so let this terminal do it.
          const pasted = /^\x1b\[200~([^]*)\x1b\[201~$/.exec(s);
          if (pasted) pasteHere(pasted[1]);
          else if (view) type(view.arrowsAsWanted(s));
        };
        tab.command = commandHere;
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
        if (focused && tab.state === 'open') view.focus();
      })
      .catch((e) => (loadErr = errText(e)));
    return () => {
      dead = true;
      clearTimeout(timer);
      clearTimeout(selTimer);
      ro?.disconnect();
      if (tab.sink) tab.sink = null;
      tab.paste = tab.typeIn = tab.command = null;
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

  function type(s: string) {
    tracker?.input(s);
    send(textToB64(s));
  }

  // ---------- typing into several panes ----------
  let alone = false; // what goes in now is for this terminal only

  /** The other terminals that get what is typed here. */
  function others(): Tab[] {
    if (!split?.takesPart(tab.key)) return [];
    return app.tabs.filter((x) => x !== tab && split.panes.includes(x.key) && split.takesPart(x.key) && x.state === 'open');
  }
  const targets = $derived([tab, ...others()]);

  function pasteHere(s: string) {
    alone = true;
    view?.paste(s);
    alone = false;
  }

  function toggleTogether() {
    if (!split) return;
    split.together = !split.together;
    split.off = split.panes.filter((k) => app.tabs.find((x) => x.key === k)?.state === 'lost');
    view?.focus();
  }

  $effect(() => {
    if (focused && split) split.last = tab.key;
  });

  function pushSize(cols: number, rows: number) {
    const k = `${tab.sid} ${cols}x${rows}`;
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
    });
  });
  $effect(() => {
    if (!focused || !ready) return;
    tick().then(() => {
      if (tab.state === 'open' && !searchOpen) view?.focus();
    });
  });

  // sid arrives after the first fit: tell Go the real size
  $effect(() => {
    if (tab.sid && ready && view) pushSize(view.cols, view.rows);
  });

  // shell opened: focus it
  $effect(() => {
    if (tab.state === 'open' && ready && visible) tick().then(() => { refit(); if (focused) view?.focus(); });
  });

  // font changes from Ctrl +/-/0 or settings
  $effect(() => {
    const size = app.termFontSize;
    const family = app.settings?.fontFamily || 'Cascadia Mono';
    if (!ready || !view) return;
    view.setFont(family, size);
    refit();
  });

  $effect(() => {
    const th = theme;
    if (ready) view?.setTheme(th);
  });

  $effect(() => {
    const on = !app.settings?.noHighlight;
    if (ready) view?.highlight(on);
  });

  // ---------- command suggestions ----------
  let tracker: LineTracker | undefined;
  let screenEl = $state<HTMLDivElement>();
  let hints = $state.raw<{ line: string; cmds: string[]; box: NonNullable<ReturnType<TermView['cursorBox']>> } | null>(null);
  let picked = $state(-1); // highlighted row of the list, -1 for none
  const suggesting = $derived(!app.settings?.noSuggest);

  function onLine(line: string | null, drawn: boolean) {
    if (!drawn || !line || !suggesting || !focused || !screenEl) {
      // Keep what is shown while the next letter of it is on its way: no flicker.
      if (line === null || !hints?.cmds[0]?.startsWith(line) || line.length < hints.line.length) hints = null;
      return;
    }
    const cmds = suggest(line, tab.hostId, commandHistory(), app.suggestList ? 8 : 1);
    const box = cmds.length ? view?.cursorBox(screenEl) : null;
    if (hints?.line !== line) picked = -1;
    hints = box ? { line, cmds, box } : null;
  }

  let lastCmd = $state('');

  function onCommand(cmd: string) {
    lastCmd = cmd;
    if (suggesting) rememberCommand(tab.hostId, cmd);
  }

  /** Types the rest of a suggestion. The tracked line counts keys still on their way. */
  function accept(cmd: string | undefined, word = false) {
    const line = tracker?.line;
    if (!cmd || line === null || line === undefined || !cmd.startsWith(line) || cmd === line) return false;
    const rest = cmd.slice(line.length);
    const s = word ? nextWord(rest) : rest;
    hints = null;
    type(s);
    for (const o of others()) o.typeIn?.(s);
    return true;
  }

  function suggestKey(e: KeyboardEvent): boolean {
    if (e.altKey || e.metaKey || e.shiftKey) return false;
    if (e.key === 'F2' && !e.ctrlKey && suggesting && view?.atShell()) {
      setSuggestList(!app.suggestList);
      hints = null;
      tracker?.refresh();
      return true;
    }
    if (!hints) return false;
    const best = hints.cmds[Math.max(picked, 0)];
    if (e.key === 'ArrowRight') return accept(best, e.ctrlKey);
    if (e.ctrlKey) return false;
    if (e.key === 'End') return accept(best);
    if (!app.suggestList) return false;
    if (e.key === 'ArrowDown' && picked < hints.cmds.length - 1) return (picked++, true);
    if (e.key === 'ArrowUp' && picked >= 0) return (picked--, true);
    if (e.key === 'Enter' && picked >= 0) return accept(best);
    if (e.key === 'Escape') return ((hints = null), true);
    return false;
  }

  // ---------- saved commands ----------
  let cmdsOpen = $state(false);
  let cmdsEl = $state<HTMLDivElement>();

  function commandHere(text: string, run: boolean): boolean {
    if (!view?.atShell()) return false;
    if (tracker?.line) type('\x15'); // Ctrl+U: the half-typed line must not mix with the command
    pasteHere(text);
    if (run) type('\r');
    return true;
  }

  function typeCommand(text: string, run: boolean) {
    cmdsOpen = false;
    const missed = targets.filter((x) => !x.command?.(text, run));
    if (missed.length)
      toast(() =>
        targets.length > 1
          ? t('{0} đang mở chương trình toàn màn hình nên chưa nhận lệnh.', missed.map((x) => x.title).join(', '))
          : t('Hãy thoát chương trình đang mở toàn màn hình rồi chạy lệnh.'),
      );
    view?.focus();
  }

  // ---------- split ----------
  let splitting = $state(false);
  let splitEl = $state<HTMLDivElement>();
  const full = $derived((split?.panes.length ?? 1) >= MAX_PANES);

  let footHeight = $state(0);
  $effect(() => {
    if (split && focused && footHeight) app.footHeight = footHeight;
  });

  // ---------- files of the VPS ----------
  const ssh = $derived(!tab.hostId.startsWith('wsl:'));
  let filesOpen = $state(false);
  let filesDir = $state(''); // the directory shown, '' until known

  function closeFiles() {
    filesOpen = false;
    view?.focus();
  }

  // ---------- colour scheme popover ----------
  let picking = $state(false);
  let pickEl = $state<HTMLDivElement>();

  function pickOutside(e: PointerEvent) {
    if (picking && !pickEl?.contains(e.target as Node)) picking = false;
    if (splitting && !splitEl?.contains(e.target as Node)) splitting = false;
    // Its dialogs are outside of it in the page, but part of it.
    if (cmdsOpen && !cmdsEl?.contains(e.target as Node) && !document.querySelector('dialog[open]')) cmdsOpen = false;
  }

  function pickKey(e: KeyboardEvent) {
    if (e.key !== 'Escape' || !(picking || cmdsOpen || splitting) || document.querySelector('dialog[open]')) return;
    e.preventDefault();
    e.stopPropagation();
    picking = cmdsOpen = splitting = false;
    view?.focus();
  }

  function onKey(e: KeyboardEvent): boolean {
    if (suggestKey(e)) {
      e.preventDefault();
      return true;
    }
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
      const text = await readClipboard();
      // xterm's paste handles bracketed paste and line endings
      if (text && tab.state === 'open') view?.paste(text);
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
      answerErr = t('Nhập mật khẩu.');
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
      toast(() => t('Đã lưu {0}.', v.name));
    } catch (e) {
      quickErr = errText(e);
    } finally {
      busy = false;
    }
  }

  const STATUS = $derived.by(() => {
    switch (tab.state) {
      case 'open':
        return { color: '#7CC4D8', text: t('Đã kết nối {0}', fmtDuration(now - (tab.startedAt || now))) };
      case 'connecting':
        return { color: '#E8B97A', text: tab.everOpen ? t('Đang kết nối lại') : t('Đang kết nối') };
      case 'hostkey':
        return { color: '#E8B97A', text: t('Chờ xác nhận') };
      case 'hostkey-changed':
        return { color: '#F2A184', text: t('Đã chặn kết nối') };
      case 'password':
        return { color: '#F2A184', text: t('Chưa đăng nhập') };
      default:
        return { color: '#F2A184', text: tab.everOpen ? t('Mất kết nối') : t('Không kết nối được') };
    }
  });
</script>

<svelte:window onpointerdown={pickOutside} onkeydowncapture={pickKey} />

<section class="tabview" class:split={!!split} class:hidden={!visible} aria-label={t('Terminal {0}', tab.title)}>
  <h1 class="sr-only">{t('Terminal {0}', tab.title)}</h1>
  <!-- Pressing anywhere in a pane makes it the active one. -->
  <div
    class="pane"
    class:hot={split?.takesPart(tab.key) && tab.state === 'open'}
    data-drop={tab.key}
    role="presentation"
    onpointerdowncapture={() => (app.active = tab.key)}
    onfocusincapture={() => (app.active = tab.key)}
    style:left={rect && `${rect.l}%`}
    style:width={rect && `${rect.w}%`}
    style:top={rect && `calc((100% - var(--foot)) * ${rect.t / 100})`}
    style:height={rect && `calc((100% - var(--foot)) * ${rect.h / 100})`}
  >
  {#if split}
    <div class="phead" class:on={focused}>
      <span class="sdot" title={STATUS.text} style:background={STATUS.color}></span>
      <span class="ptitle" title={tab.target}>{tab.title}</span>
      {#if split.together}
        <label class="part"><input type="checkbox" checked={split.takesPart(tab.key)} onchange={(e) => { split.tick(tab.key, e.currentTarget.checked); view?.focus(); }} />{t('Nhận phím gõ chung')}</label>
      {/if}
      <button class="ghost pb" type="button" aria-label={t('Tách {0} ra tab riêng', tab.title)} title={t('Tách ra tab riêng')} onclick={() => leaveSplit(tab)}><Icon name="detach" size={14} /></button>
      <button class="ghost pb" type="button" aria-label={t('Đóng ô {0}', tab.title)} title={t('Đóng ô này')} onclick={() => closeTab(tab)}><Icon name="close" size={14} /></button>
    </div>
  {/if}
  <div class="mid">
  <div class="screen" bind:this={screenEl} style:background={showTerm ? theme.background : undefined}>
    {#if hints && showTerm}
      {@const b = hints.box}
      {#if app.suggestList}
        <div class="sugs" role="listbox" aria-label={t('Gợi ý lệnh')} style:left="{Math.max(12, b.x - hints.line.length * b.w)}px" style:top={b.below > 300 ? `${b.y + b.h + 4}px` : undefined} style:bottom={b.below > 300 ? undefined : `calc(100% - ${b.y - 4}px)`}>
          {#each hints.cmds as cmd, i (cmd)}
            <button class="sug mono" class:on={picked === i} type="button" role="option" aria-selected={picked === i} tabindex="-1" onpointerdown={(e) => { e.preventDefault(); accept(cmd); }}><b>{cmd.slice(0, hints.line.length)}</b>{cmd.slice(hints.line.length)}</button>
          {/each}
          <div class="sughint">{t('↑↓ chọn, Enter để điền, F2 về kiểu chữ mờ')}</div>
        </div>
      {:else}
        <span class="ghosttext" aria-hidden="true" style:left="{b.x}px" style:top="{b.y}px" style:max-width="{b.room * b.w}px" style:line-height="{b.h}px" style:font-family="'{app.settings?.fontFamily || 'Cascadia Mono'}', 'Cascadia Mono', Consolas, monospace" style:font-size="{app.termFontSize}px" style:color={theme.foreground}>{hints.cmds[0].slice(hints.line.length)}</span>
      {/if}
    {/if}
    <!-- xterm lives here for the whole life of the tab, hidden or not -->
    <div class="xterm-host" class:off={!showTerm} bind:this={host} oncontextmenu={onContext} role="presentation"></div>

    {#if loadErr}
      <p class="err loaderr" role="alert">{t('Không mở được terminal: {0}', loadErr)}</p>
    {/if}

    {#if searchOpen && showTerm}
      <div class="search" role="search">
        <label for="fs-{tab.key}" class="sr-only">{t('Tìm trong terminal')}</label>
        <input id="fs-{tab.key}" bind:this={searchEl} class="input" bind:value={q} onkeydown={searchKey} oninput={() => find()} placeholder={t('Tìm trong terminal')} autocomplete="off" spellcheck="false" aria-invalid={notFound} />
        <button class="ghost sb" type="button" aria-label={t('Kết quả trước')} onclick={() => find(true)}><Icon name="up" size={15} /></button>
        <button class="ghost sb" type="button" aria-label={t('Kết quả sau')} onclick={() => find()}><Icon name="down" size={15} /></button>
        <button class="ghost sb" type="button" aria-label={t('Đóng tìm kiếm')} onclick={closeSearch}><Icon name="close" size={15} /></button>
        {#if notFound}<span class="nf" role="status">{t('Không thấy')}</span>{/if}
      </div>
    {/if}

    {#if !showTerm}
      <div class="card-screen">
        <div class="cbox">
          {#if tab.state === 'connecting'}
            <div class="chead">
              <DistroLogo {os} size={54} />
              <div><h2>{t('Đang kết nối {0}', tab.title)}</h2><span class="sub">{tab.message || t('Đang kết nối')}, {fmtDuration(now - tab.connectingSince)}</span></div>
            </div>
            <div class="bar" role="progressbar" aria-label={t('Đang kết nối')}><div class="fill"></div></div>
            <div class="btns"><button class="btn" type="button" onclick={() => closeTab(tab)}>{t('Hủy')}</button></div>
          {:else if tab.state === 'hostkey' && tab.hostKey}
            <div class="chead">
              <DistroLogo {os} size={54} />
              <div><h2>{t('Lần đầu kết nối {0}', tab.title)}</h2><span class="sub">{t('Hãy xác nhận đây đúng là VPS của bạn')}</span></div>
            </div>
            <div class="fpbox">
              <span class="fl">{t('Fingerprint {0} của VPS', keyTypeName(tab.hostKey.type))}</span>
              <span class="fv mono">{tab.hostKey.fingerprint}</span>
            </div>
            <p class="body">{t('Nếu nhà cung cấp VPS có ghi fingerprint, hãy so hai bên. Termipug sẽ nhớ và báo khi nó thay đổi.')}</p>
            <p class="err" role="alert">{answerErr}</p>
            <div class="btns">
              <button class="btn primary" type="button" onclick={() => trust(true)} disabled={busy}>{t('Tin và kết nối')}</button>
              <button class="btn" type="button" onclick={() => trust(false)} disabled={busy}>{t('Hủy')}</button>
            </div>
          {:else if tab.state === 'hostkey-changed' && tab.hostKey}
            <div class="chead">
              <span class="warntile"><Icon name="warn" size={28} stroke="#F2A184" /></span>
              <div><h2>{t('Đã chặn: {0} đổi key', tab.title)}</h2><span class="sub">{t('Chưa gửi mật khẩu nào')}</span></div>
            </div>
            <p class="body">{t('Chuyện này bình thường nếu bạn vừa cài lại VPS. Nếu không, có thể ai đó đang giả làm VPS của bạn.')}</p>
            <div class="fpbox">
              <span class="fl">{tab.hostKey.oldAddedAt ? t('Key đã tin từ {0}', fmtDate(tab.hostKey.oldAddedAt)) : t('Key đã tin')}</span>
              <span class="fv mono">{tab.hostKey.oldFingerprint}</span>
            </div>
            <div class="fpbox bad">
              <span class="fl">{t('Key VPS đưa ra lần này')}</span>
              <span class="fv mono">{tab.hostKey.fingerprint}</span>
            </div>
            <p class="err" role="alert">{answerErr}</p>
            <div class="btns">
              <button class="btn primary" type="button" onclick={() => trust(false)} disabled={busy}>{t('Đóng')}</button>
              <button class="btn danger" type="button" onclick={() => trust(true)} disabled={busy}>{t('Tôi vừa cài lại VPS, tin key mới')}</button>
            </div>
          {:else if tab.state === 'password'}
            <div class="chead">
              <DistroLogo {os} size={54} />
              <div>
                <h2>{tab.canSave ? t('Không đăng nhập được {0}', tab.title) : t('Cần mật khẩu để vào {0}', tab.title)}</h2>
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
                <label for="cp-{tab.key}">{tab.canSave ? t('Mật khẩu khác') : t('Mật khẩu')}</label>
                <PasswordInput id="cp-{tab.key}" bind:value={pw} placeholder={t('Nhập mật khẩu')} invalid={!!answerErr} autofocus={focused} describedby="cp-err-{tab.key}" />
              </div>
              {#if tab.canSave && !tab.quick}
                <label class="check" for="cs-{tab.key}"><input id="cs-{tab.key}" type="checkbox" bind:checked={savePw} /><span>{t('Lưu mật khẩu này cho {0}', tab.title)}</span></label>
              {/if}
              <p class="err" id="cp-err-{tab.key}" role="alert">{answerErr}</p>
              <div class="btns">
                <button class="btn primary" type="submit" disabled={busy}>{t('Thử lại')}</button>
                {#if tab.hostId}
                  <button class="btn" type="button" onclick={() => cancelPassword(true)} disabled={busy}>{t('Sửa host')}</button>
                {:else}
                  <button class="btn" type="button" onclick={() => cancelPassword(false)} disabled={busy}>{t('Hủy')}</button>
                {/if}
              </div>
            </form>
          {:else}
            <div class="chead">
              <span class="warntile"><Icon name="warn" size={28} stroke="#F2A184" /></span>
              <div><h2>{t('Không kết nối được {0}', tab.title)}</h2>{#if tab.message}<span class="sub">{tab.message}</span>{/if}</div>
            </div>
            <div class="btns">
              <button class="btn primary" type="button" onclick={again}>{t('Thử lại')}</button>
              {#if tab.hostId}<button class="btn" type="button" onclick={editHost}>{t('Sửa host')}</button>{/if}
              <button class="btn" type="button" onclick={() => closeTab(tab)}>{t('Đóng tab')}</button>
            </div>
          {/if}
        </div>
      </div>
    {/if}
  </div>

  {#if filesOpen && showTerm}
    {#await FilePanel() then M}
      <M.default {tab} bind:dir={filesDir} onclose={closeFiles} />
    {:catch e}
      <p class="err" role="alert">{errText(e)}</p>
    {/await}
  {/if}
  </div>

  {#if showTerm && tab.state === 'lost'}
    <div class="lostbar" role="status">
      <span class="lb-text">
        <Icon name="warn" size={20} stroke="#F2A184" />
        <span><strong>{t('Mất kết nối lúc {0}', fmtClock(tab.lostAt || Date.now()))}</strong><span class="lb-sub">{#if tab.retryAt}{t('Tự kết nối lại sau {0} giây. Nội dung ở trên vẫn còn.', Math.max(1, Math.ceil((tab.retryAt - now) / 1000)))}{:else if tab.message}{t('{0}. Nội dung ở trên vẫn còn.', tab.message.replace(/\.$/, ''))}{:else}{t('Kết nối bị ngắt. Nội dung ở trên vẫn còn.')}{/if}</span></span>
      </span>
      <div class="btns">
        <button class="btn primary" type="button" onclick={again}>{tab.retryAt ? t('Kết nối ngay') : t('Kết nối lại')}</button>
        {#if tab.retryAt}<button class="btn" type="button" onclick={() => stopRetry(tab)}>{t('Dừng thử lại')}</button>{/if}
        <button class="btn" type="button" onclick={() => closeTab(tab)}>{t('Đóng tab')}</button>
      </div>
    </div>
  {:else if showTerm && tab.state === 'connecting'}
    <div class="lostbar info" role="status">
      <span class="lb-text"><span class="spin"></span><strong>{tab.message ? t('Đang kết nối lại: {0}', tab.message) : t('Đang kết nối lại')}</strong></span>
      <div class="btns"><button class="btn" type="button" onclick={() => closeTab(tab)}>{t('Đóng tab')}</button></div>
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
      <label for="qn-{tab.key}">{t('Tên host')}</label>
      <input id="qn-{tab.key}" class="input" bind:value={quickName} placeholder={tab.title} autocomplete="off" aria-describedby="qn-err-{tab.key}" />
      <button class="btn primary" type="submit" disabled={busy}>{t('Lưu')}</button>
      <button class="btn" type="button" onclick={() => (saving = false)}>{t('Hủy')}</button>
      <span class="err" id="qn-err-{tab.key}" role="alert">{quickErr}</span>
    </form>
  {/if}

  <UploadDrop {tab} {filesDir} />
  </div>

  <footer class:open={tab.state === 'open'} class:hidden={!focused} bind:offsetHeight={footHeight}>
    <div class="fl-left">
      <span class="st"><span class="sdot" style:background={STATUS.color}></span>{STATUS.text}</span>
      <span class="mono tgt">{tab.target}</span>
      {#if tab.state === 'open'}
        {#if tab.latency}<span class="num">{tab.latency} ms</span>{/if}
        <VpsStats {tab} />
        {#if app.settings?.logOutput}<span class="logging">{t('Đang ghi log')}</span>{/if}
      {/if}
    </div>
    {#if tab.state === 'open'}
      <div class="fl-right">
        {#if tab.quick && !saving}
          <button class="ghost fb" type="button" onclick={() => { saving = true; quickName = ''; quickErr = ''; }}>{t('Lưu host')}</button>
        {/if}
        {#if ssh}
          <button class="ghost fb" type="button" aria-pressed={filesOpen} onclick={() => (filesOpen ? closeFiles() : (filesOpen = true))} title={t('Xem, sửa và tải file trên VPS')}><Icon name="folder" size={15} /><span class="lb">{t('File')}</span></button>
        {/if}
        <div class="pickwrap" bind:this={cmdsEl}>
          <button class="ghost fb" type="button" aria-expanded={cmdsOpen} title={t('Lệnh lưu sẵn')} onclick={() => (cmdsOpen = !cmdsOpen)}>
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 6h16M4 12h10M4 18h7M17 14l4 3-4 3z" /></svg><span class="lb">{t('Lệnh')}</span>
          </button>
          {#if cmdsOpen}
            <div class="pickbox cmdbox" {@attach onScreen} role="dialog" aria-label={t('Lệnh lưu sẵn')} tabindex="-1">
              <Commands hostId={tab.hostId} title={tab.title} last={lastCmd} targets={targets.map((x) => x.title)} onfill={(x) => typeCommand(x, false)} onrun={(x) => typeCommand(x, true)} onclose={() => (cmdsOpen = false)} />
            </div>
          {/if}
        </div>
        <div class="pickwrap" bind:this={splitEl}>
          <button class="ghost fb" type="button" aria-expanded={splitting} disabled={full} title={full ? t('Một tab chứa tối đa {0} ô', MAX_PANES) : t('Mở thêm VPS bên cạnh')} onclick={() => (splitting = !splitting)}><Icon name="split" size={15} /><span class="lb first">{t('Chia đôi')}</span></button>
          {#if splitting}
            <div class="pickbox splitbox" {@attach onScreen} role="dialog" aria-label={t('Mở thêm VPS bên cạnh')} tabindex="-1"><SplitPicker {tab} onclose={() => (splitting = false)} /></div>
          {/if}
        </div>
        {#if split}
          <button class="ghost fb both" type="button" aria-pressed={split.together} title={t('Gõ một lần vào mọi ô được tích')} onclick={toggleTogether}><Icon name="keyboard" size={16} />{split.takesPart(tab.key) ? t('Gõ chung: {0} VPS', targets.length) : t('Gõ chung')}</button>
        {/if}
        {#if !tab.hostId.startsWith('wsl:')}<Tunnels {tab} onclose={() => view?.focus()} />{/if}
        <button class="ghost fb" type="button" onclick={openSearch} title="{t('Tìm trong terminal')} (Ctrl+F)"><Icon name="search" size={15} /><span class="lb first">{t('Tìm')}</span></button>
        <div class="pickwrap" bind:this={pickEl}>
          <button class="ghost fb" type="button" aria-expanded={picking} title={t('Chọn tone màu terminal')} onclick={() => (picking = !picking)}>
            <span class="pal" aria-hidden="true">{#each [1, 3, 4] as i (i)}<i style:background={theme.normal[i]}></i>{/each}</span><span class="lb first">{t('Màu')}</span>
          </button>
          {#if picking}
            <div class="pickbox" {@attach onScreen} role="dialog" aria-label={t('Chọn tone màu terminal')} tabindex="-1"><ThemePicker /></div>
          {/if}
        </div>
        <button class="ghost fa" type="button" onclick={() => zoom(-1)} aria-label={t('Giảm cỡ chữ')} title="Ctrl -" style:font-size="12px">A</button>
        <span class="num size" aria-label={t('Cỡ chữ {0}', app.termFontSize)}>{app.termFontSize}</span>
        <button class="ghost fa" type="button" onclick={() => zoom(1)} aria-label={t('Tăng cỡ chữ')} title="Ctrl +" style:font-size="17px">A</button>
        <button class="ghost fb warn" type="button" onclick={() => closeTab(tab)}>{t('Ngắt kết nối')}</button>
      </div>
    {/if}
  </footer>
</section>

<style>
  .tabview { position: absolute; inset: 0; display: flex; flex-direction: column; background: var(--bg); }
  .tabview.hidden { display: none; }
  .pane { position: relative; flex: 1; min-height: 0; display: flex; flex-direction: column; }
  /* In a split the panes share one area and the footer of the focused one is below it. */
  .tabview.split { background: none; pointer-events: none; }
  .split .pane { position: absolute; background: var(--bg); pointer-events: auto; overflow: hidden; }
  .split footer { position: absolute; left: 0; right: 0; bottom: 0; pointer-events: auto; }
  footer.hidden { display: none; }
  .pane.hot::after { content: ''; position: absolute; inset: 0; z-index: 25; border: 2px solid var(--accent); pointer-events: none; }
  .phead { flex: none; display: flex; align-items: center; gap: 8px; height: 32px; padding: 0 6px 0 14px; background: var(--bg-header); border-bottom: 1px solid var(--line); color: var(--text-4); font-size: 13px; }
  .phead.on { background: var(--bg-panel); color: var(--text); }
  .ptitle { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 600; }
  .part { flex: 0 1 auto; min-width: 0; display: flex; align-items: center; gap: 6px; white-space: nowrap; overflow: hidden; cursor: pointer; color: var(--text-2); }
  .part input { flex: none; width: 15px; height: 15px; margin: 0; accent-color: var(--accent); }
  .pb { flex: none; display: grid; place-items: center; width: 26px; height: 26px; padding: 0; }
  .splitbox { right: -160px; width: min(420px, calc(100vw - 40px)); padding: 12px; }
  .both[aria-pressed='true'] { background: var(--accent); color: var(--on-accent); font-weight: 600; }
  .both[aria-pressed='true']:hover:not(:disabled) { background: var(--accent-hover); color: var(--on-accent); }
  .mid { flex: 1; min-height: 0; display: flex; }
  .screen { position: relative; flex: 1; min-width: 0; }
  .xterm-host { position: absolute; inset: 16px 8px 8px 20px; }
  .xterm-host.off { visibility: hidden; }
  .xterm-host :global(.xterm) { height: 100%; }
  .xterm-host :global(.xterm-viewport) { background: transparent !important; } /* the screen behind has the theme's colour */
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
  /* What does not fit next to the buttons is left out, the numbers of the VPS
     first; see VpsStats. Below about 420px it has a line to itself. */
  .fl-left { flex: 1 1 420px; container: foot / inline-size; display: flex; align-items: center; gap: 4px 20px; min-width: 0; height: 34px; white-space: nowrap; overflow: hidden; }
  @container foot (max-width: 859px) { .logging { display: none; } }
  .st { display: flex; align-items: center; gap: 8px; color: var(--text); }
  .sdot { width: 8px; height: 8px; border-radius: 50%; }
  .tgt { font-size: 12.5px; min-width: 0; overflow: hidden; text-overflow: ellipsis; }
  .num { font-variant-numeric: tabular-nums; }
  .fl-right { flex: none; display: flex; align-items: center; gap: 2px; }
  /* Narrower windows: icons without their names, the least used ones first. */
  @media (max-width: 1599px) { .lb.first { display: none; } }
  @media (max-width: 1099px) { footer :global(.lb) { display: none; } }
  .fb { display: flex; align-items: center; gap: 7px; height: 34px; padding: 0 11px; }
  .fb[aria-pressed='true'] { background: var(--bg-ghost-hover); color: var(--text); }
  .pal { display: flex; gap: 3px; }
  .pal i { width: 8px; height: 8px; border-radius: 50%; }
  .pickwrap { position: relative; }
  .pickbox {
    position: absolute; right: -80px; bottom: calc(100% + 10px); z-index: 20; width: min(500px, calc(100vw - 40px)); padding: 14px;
    border-radius: var(--r-card); background: var(--bg-panel); border: 1px solid var(--line-mid); box-shadow: 0 10px 28px rgb(0 0 0 / 50%);
  }
  .ghosttext { position: absolute; z-index: 3; pointer-events: none; white-space: pre; overflow: hidden; opacity: 0.45; }
  .sugs {
    position: absolute; z-index: 4; min-width: 260px; max-width: min(640px, calc(100% - 40px)); padding: 5px;
    border-radius: var(--r-box); background: var(--bg-panel); border: 1px solid var(--line-mid); box-shadow: 0 8px 22px rgb(0 0 0 / 45%);
  }
  .sug { display: block; width: 100%; height: 28px; padding: 0 10px; border: 0; border-radius: 6px; background: transparent; color: var(--text-3); font-size: 13px; text-align: left; white-space: pre; overflow: hidden; text-overflow: ellipsis; }
  .sug b { color: var(--text); font-weight: 600; }
  .sug:hover, .sug.on { background: var(--bg-ghost-hover); color: var(--text); }
  .sughint { padding: 6px 10px 3px; font-size: 12px; color: var(--text-4); }
  .cmdbox { right: -120px; padding: 12px 8px 10px; }
  .fa { width: 36px; height: 34px; padding: 0; font-weight: 600; }
  .size { min-width: 22px; text-align: center; }
</style>
