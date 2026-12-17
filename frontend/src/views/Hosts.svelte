<script lang="ts" module>
  // Closing the renewal reminder lasts until the app starts again.
  let dueDismissed = false;
</script>

<script lang="ts">
  import { tick } from 'svelte';
  import Confirm from '../components/Confirm.svelte';
  import DistroLogo from '../components/DistroLogo.svelte';
  import ExportHosts from '../components/ExportHosts.svelte';
  import GroupDialog from '../components/GroupDialog.svelte';
  import ImportHosts from '../components/ImportHosts.svelte';
  import Icon from '../components/Icon.svelte';
  import Menu, { type MenuItem } from '../components/Menu.svelte';
  import Pug from '../components/Pug.svelte';
  import { api, errText } from '../lib/api';
  import { isRdp, RDP_PORT } from '../lib/distro';
  import { t } from '../lib/i18n.svelte';
  import { lazy } from '../lib/lazy';
  import { sortable } from '../lib/sortable';
  import {
    app,
    attempt,
    checkHosts,
    closePanel,
    filterHosts,
    go,
    loadList,
    NO_GROUP,
    openHost,
    openPanel,
    openQuick,
    openWsl,
    toInput,
    toast,
  } from '../lib/state.svelte';
  import { expiry, today, type Expiry } from '../lib/expiry';
  import { fmtClock, fmtLastUsed, fmtSyncTime, isQuickTarget } from '../lib/text';
  import type { GroupView, HostView, HostCheckState } from '../lib/types';

  const HostForm = lazy(() => import('./HostForm.svelte'));
  const SharePanel = lazy(() => import('./SharePanel.svelte'));
  const JoinPanel = lazy(() => import('./JoinPanel.svelte'));

  let searchEl = $state<HTMLInputElement>();
  let confirm = $state<{ title: string; text: string; action: string; run: () => Promise<unknown> } | null>(null);

  let exporting = $state(false);
  let importFile = $state(''); // the name of the file whose password is asked

  async function pickImport() {
    await attempt(async () => (importFile = await api.PickImport()));
  }

  let dialog = $state<GroupView>(); // the group whose ⋮ is open
  let adding = $state(false); // typing the name of a new group
  let groupName = $state('');
  let groupErr = $state('');
  let groupBusy = $state(false);

  const panelOpen = $derived(app.panel.kind !== 'none');
  const shown = $derived(filterHosts(app.hosts, app.group, app.query));
  const quick = $derived(isQuickTarget(app.query));
  const openIds = $derived(new Set(app.tabs.map((x) => x.hostId)));
  const editingId = $derived(app.panel.kind === 'edit' ? app.panel.id : '');
  const blank = $derived(app.listLoaded && app.hosts.length === 0 && app.groups.length === 0);
  const loose = $derived(app.hosts.filter((h) => !h.groupIds.length).length);
  // WSL has no group and no edit panel: only in the full list, after the hosts.
  const locals = $derived(
    app.group || panelOpen ? [] : app.wsl.filter((d) => !app.query.trim() || `wsl ${d.name}`.toLowerCase().includes(app.query.trim().toLowerCase())),
  );
  const ownGroups = $derived(app.groups.filter((g) => !g.readOnly));
  // The chosen group is one the user shares, with hosts its recipients do not see yet.
  const picked = $derived(app.groupById(app.group));
  const unshared = $derived(
    picked && !picked.readOnly && picked.shared && (picked.unshared ?? 0) > 0 && !(app.panel.kind === 'share' && app.panel.groupId === picked.id) ? picked : undefined,
  );

  // Renewal: the local date, checked every few minutes so the counts move on at midnight.
  let day = $state(today());
  $effect(() => {
    const timer = setInterval(() => (day = today()), 5 * 60000);
    return () => clearInterval(timer);
  });
  const exp = $derived(new Map(app.hosts.flatMap((h): [string, Expiry][] => {
    const e = !h.readOnly && h.expiresAt ? expiry(h.expiresAt, day) : null;
    return e ? [[h.id, e]] : [];
  })));
  const due = $derived(
    app.hosts.filter((h) => exp.get(h.id)?.urgent).sort((a, b) => exp.get(a.id)!.days - exp.get(b.id)!.days || a.name.localeCompare(b.name)),
  );
  let dismissed = $state(dueDismissed);
  function dismissDue() {
    dismissed = dueDismissed = true;
  }

  // When the "Chưa có nhóm" chip is not there, show everything.
  $effect(() => {
    if (app.group === NO_GROUP && app.listLoaded && !(loose && app.groups.length)) app.group = '';
  });

  $effect(() => {
    if (app.focusSearch) tick().then(() => searchEl?.focus());
  });

  function onSearchKey(e: KeyboardEvent) {
    if (e.key === 'Enter') {
      e.preventDefault();
      if (quick) void openQuick(app.query.trim());
      else if (shown.length === 1 && !locals.length) void openHost(shown[0]);
      else if (!shown.length && locals.length === 1) void openWsl(locals[0]);
    } else if (e.key === 'Escape' && app.query) {
      e.stopPropagation();
      app.query = '';
    }
  }

  function connectQuick() {
    void openQuick(app.query.trim());
  }

  /** A host of a group shared with this user: edit it, or remove it for everybody. */
  function theirMenu(h: HostView): MenuItem[] {
    const g = app.groupById(h.groupIds[0]);
    const items: MenuItem[] = [];
    if (h.canEdit) items.push({ label: t('Sửa'), run: () => openPanel({ kind: 'edit', id: h.id }) });
    if (openIds.has(h.id)) items.push({ label: t('Mở thêm phiên'), run: () => openHost(h, true) });
    if (h.canDelete)
      items.push({
        label: t('Xóa khỏi nhóm'),
        danger: true,
        run: () =>
          (confirm = {
            title: t('Xóa {0} khỏi nhóm {1}?', h.name, g?.name ?? ''),
            text: t('Mọi người trong nhóm {0} sẽ mất host này, kể cả mật khẩu đã lưu. Không hoàn tác được.', g?.name ?? ''),
            action: t('Xóa khỏi nhóm'),
            run: async () => {
              await api.DeleteHost(h.id);
              if (editingId === h.id) closePanel();
              await loadList();
            },
          }),
      });
    return items;
  }

  function hostMenu(h: HostView): MenuItem[] {
    if (h.readOnly) return theirMenu(h);
    const items: MenuItem[] = [{ label: t('Sửa'), run: () => openPanel({ kind: 'edit', id: h.id }) }];
    if (openIds.has(h.id)) items.push({ label: t('Mở thêm phiên'), run: () => openHost(h, true) });
    items.push({ label: t('Nhân bản'), run: () => duplicate(h) });
    if (ownGroups.length)
      items.push({ label: t('Nhóm'), sub: ownGroups.map((g) => ({ label: g.name, keep: true, current: h.groupIds.includes(g.id), run: () => toggleGroup(h, g.id) })) });
    items.push({
      label: t('Xóa'),
      danger: true,
      run: () =>
        (confirm = {
          title: t('Xóa {0}?', h.name),
          text: t('Host này sẽ bị xóa khỏi danh sách, kể cả mật khẩu đã lưu. Không hoàn tác được.'),
          action: t('Xóa host'),
          run: async () => {
            await api.DeleteHost(h.id);
            if (editingId === h.id) closePanel();
            await loadList();
          },
        }),
    });
    return items;
  }

  async function duplicate(h: HostView) {
    try {
      const v = await api.DuplicateHost(h.id);
      await loadList();
      openPanel({ kind: 'edit', id: v.id });
    } catch (e) {
      toast(errText(e));
    }
  }

  let moving = false;

  async function toggleGroup(h: HostView, g: string) {
    if (moving) return;
    moving = true;
    const groupIds = h.groupIds.includes(g) ? h.groupIds.filter((x) => x !== g) : [...h.groupIds, g];
    if (await attempt(() => api.SaveHost(toInput(h, { groupIds })))) await loadList();
    moving = false;
  }

  function checkText(h: HostView, c: HostCheckState): string {
    if (c.state === 'wait') return t('Đang kiểm tra…');
    if (isRdp(h)) {
      if (c.state === 'up') return t('Remote Desktop hoạt động, {0} ms (kiểm tra lúc {1})', c.ms, fmtClock(c.at));
      return t('Không vào được Remote Desktop: {0} (kiểm tra lúc {1})', c.message, fmtClock(c.at));
    }
    if (c.state === 'up') return t('SSH hoạt động, {0} ms (kiểm tra lúc {1})', c.ms, fmtClock(c.at));
    return t('Không vào được SSH: {0} (kiểm tra lúc {1})', c.message, fmtClock(c.at));
  }

  /** What the corner of a card says. */
  function groupNames(h: HostView): string {
    return h.groupIds.map((id) => app.groupById(id)?.name).filter(Boolean).join(' · ');
  }

  function removeGroup(g: GroupView) {
    const n = g.count;
    const alone = app.hosts.filter((h) => h.groupIds.length === 1 && h.groupIds[0] === g.id).length;
    confirm = {
      title: t('Xóa nhóm {0}?', g.name),
      text:
        (n ? t('{0} VPS trong nhóm không bị xóa. VPS không còn nhóm nào khác sẽ về mục Chưa có nhóm.', n) : t('Nhóm này đang trống.')) +
        (g.shared ? ' ' + t('Việc chia sẻ với {0} cũng dừng lại.', g.recipients.join(', ')) : ''),
      action: t('Xóa nhóm'),
      run: async () => {
        if (g.shared) await api.Unshare(g.id, '');
        await api.DeleteGroup(g.id);
        await loadList();
        app.group = alone ? NO_GROUP : '';
        toast(() => (alone ? t('Đã xóa nhóm {0}. {1} VPS chuyển về Chưa có nhóm.', g.name, alone) : t('Đã xóa nhóm {0}.', g.name)));
      },
    };
  }

  async function startAdd() {
    adding = true;
    groupName = '';
    groupErr = '';
    await tick();
    document.getElementById('group-name')?.focus();
  }

  async function saveGroup() {
    const name = groupName.trim();
    if (!name) {
      groupErr = t('Nhập tên nhóm.');
      return;
    }
    groupBusy = true;
    groupErr = '';
    try {
      const g = await api.SaveGroup('', name);
      adding = false;
      await loadList();
      app.group = g.id;
    } catch (e) {
      groupErr = errText(e);
    } finally {
      groupBusy = false;
    }
  }

  function groupKey(e: KeyboardEvent) {
    if (e.key === 'Enter') {
      e.preventDefault();
      void saveGroup();
    } else if (e.key === 'Escape') {
      e.stopPropagation();
      adding = false;
    }
  }

  function leave(g: GroupView) {
    confirm = {
      title: t('Rời nhóm {0}?', g.name),
      text: g.sharedBy
        ? t('Bạn sẽ không còn thấy các host do {0} chia sẻ. Muốn xem lại phải nhập mã chia sẻ lần nữa.', g.sharedBy)
        : t('Bạn sẽ không còn thấy các host do người kia chia sẻ. Muốn xem lại phải nhập mã chia sẻ lần nữa.'),
      action: t('Rời nhóm'),
      run: async () => {
        await api.LeaveShare(g.id);
        app.group = '';
        await loadList();
      },
    };
  }

  /** The card's tooltip: what a click does, and who changed it last. */
  function cardTitle(h: HostView): string {
    const go = isRdp(h) ? t('Mở {0} bằng Remote Desktop', h.name) : t('Kết nối {0}', h.name);
    return h.editedBy ? `${go}\n${t('{0} sửa lúc {1}', h.editedBy, fmtSyncTime(h.editedAt))}` : go;
  }

  function shareText(g: GroupView): string {
    if (g.readOnly) {
      if (g.canAdd) return g.sharedBy ? t('{0} chia sẻ cho bạn, quyền Sửa: thêm và sửa host được', g.sharedBy) : t('Được chia sẻ cho bạn, quyền Sửa: thêm và sửa host được');
      return g.sharedBy ? t('{0} chia sẻ cho bạn, quyền Xem: kết nối được', g.sharedBy) : t('Được chia sẻ cho bạn, quyền Xem: kết nối được');
    }
    if (g.shared && g.recipients.length) return t('Đang chia sẻ với {0}', g.recipients.join(', '));
    return '';
  }

  /** Closes the group dialog, then does the next thing. */
  function fromDialog(next: (g: GroupView) => void) {
    const g = dialog;
    dialog = undefined;
    if (g) next(g);
  }

  function openShare(g: GroupView) {
    app.group = g.id;
    openPanel({ kind: 'share', groupId: g.id });
  }

  const sort = {
    move: (from: number, to: number) => {
      const [g] = app.groups.splice(from, 1);
      app.groups.splice(to, 0, g);
    },
    drop: () => void attempt(() => api.ReorderGroups(app.groups.map((g) => g.id))),
  };
</script>

<div class="layout" class:with-panel={panelOpen}>
  <main class="main">
    <h1 class="sr-only">{t('Hosts')}</h1>
    {#if blank}
      <div class="blank">
        <div class="blank-in">
          <Pug size={68} />
          <div class="blank-text">
            <h2>{t('Chưa có VPS nào')}</h2>
            <p>{t('Thêm VPS đầu tiên, lần sau chỉ cần bấm vào là mở terminal.')}</p>
          </div>
          <div class="btns">
            <button class="btn primary" type="button" onclick={() => openPanel({ kind: 'add' })}><Icon name="plus" size={15} width={2.6} />{t('Thêm host')}</button>
            <button class="btn" type="button" onclick={() => openPanel({ kind: 'join' })}>{t('Nhập mã chia sẻ')}</button>
            <button class="btn" type="button" onclick={pickImport}>{t('Nhập từ file')}</button>
          </div>
          {#if app.sync.state === 'off'}
            <button class="linkbtn" type="button" onclick={() => go('settings')}>{t('Bật đồng bộ Google')}</button>
          {/if}
        </div>
      </div>
    {:else}
      {#if !panelOpen}
        <div class="toolbar">
          <div class="search">
            <Icon name="search" size={17} stroke="#9DA0A8" />
            <label for="q" class="sr-only">{t('Tìm host hoặc kết nối nhanh')}</label>
            <input
              id="q"
              bind:this={searchEl}
              type="text"
              bind:value={app.query}
              onkeydown={onSearchKey}
              placeholder={t('Tìm host, hoặc gõ user@ip để kết nối')}
              autocomplete="off"
              spellcheck="false"
            />
            {#if quick}
              <button class="connect" type="button" onclick={connectQuick}>{t('Kết nối')}</button>
            {/if}
          </div>
          <button class="add" type="button" onclick={() => openPanel({ kind: 'add' })}><Icon name="plus" size={15} width={2.6} />{t('Thêm host')}</button>
        </div>
      {/if}

      <div class="chips" role="group" aria-label={t('Lọc theo nhóm')} use:sortable={sort}>
        <button class="chip" type="button" aria-pressed={app.group === ''} onclick={() => (app.group = '')}>{t('Tất cả')}<span class="n">{app.hosts.length}</span></button>
        {#each app.groups as g (g.id)}
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div class="chip gchip" class:on={app.group === g.id} data-sort oncontextmenu={(e) => { e.preventDefault(); if (!panelOpen) dialog = g; }}>
            <button class="gname" type="button" aria-pressed={app.group === g.id} title={shareText(g) || undefined} onclick={() => (app.group = g.id)}>
              {g.name}<span class="n">{g.count}</span>
              {#if g.shared}<Icon name="people" size={15} stroke="#7CC4D8" label={shareText(g)} />{/if}
              {#if g.readOnly}<Icon name="people" size={15} stroke="#A3A6AE" label={shareText(g)} />{/if}
            </button>
            {#if !panelOpen}
              <button class="gmore" type="button" data-nodrag aria-label={t('Tùy chọn nhóm {0}', g.name)} aria-haspopup="dialog" onclick={() => (dialog = g)}>
                <svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="12" cy="5" r="1.9" /><circle cx="12" cy="12" r="1.9" /><circle cx="12" cy="19" r="1.9" /></svg>
              </button>
            {/if}
          </div>
        {/each}
        {#if loose && app.groups.length}
          <button class="chip" type="button" aria-pressed={app.group === NO_GROUP} onclick={() => (app.group = NO_GROUP)}>{t('Chưa có nhóm')}<span class="n">{loose}</span></button>
        {/if}
        {#if !panelOpen}
          {#if adding}
            <span class="gedit">
              <label for="group-name" class="sr-only">{t('Tên nhóm mới')}</label>
              <input id="group-name" class="input" bind:value={groupName} onkeydown={groupKey} placeholder={t('Tên nhóm')} disabled={groupBusy} autocomplete="off" aria-invalid={!!groupErr} aria-describedby="group-err" />
              <button class="ghost gbtn" type="button" onclick={saveGroup} disabled={groupBusy}>{t('Tạo')}</button>
              <button class="ghost gbtn" type="button" onclick={() => (adding = false)}>{t('Hủy')}</button>
            </span>
          {:else}
            <button class="ghost gh" type="button" onclick={startAdd}><Icon name="plus" size={14} width={2.2} />{t('Nhóm')}</button>
          {/if}
          <button class="ghost gh" type="button" onclick={() => openPanel({ kind: 'join' })}><Icon name="people" size={15} />{t('Nhập mã chia sẻ')}</button>
        {/if}
        {#if shown.length}
          <button class="chip checkbtn" type="button" onclick={() => checkHosts(shown.map((h) => h.id))} disabled={app.checking} title={t('Thử cổng kết nối của từng VPS đang hiện, không đăng nhập')}>
            {#if app.checking}<span class="spin"></span>{t('Đang kiểm tra…')}{:else}<Icon name="refresh" size={15} />{t('Kiểm tra')}{/if}
          </button>
        {/if}
        {#if !panelOpen}
          <Menu
            label={t('Xuất hoặc nhập VPS bằng file')}
            icon="transfer"
            size={36}
            items={[...(app.hosts.some((h) => !h.readOnly) ? [{ label: t('Xuất VPS ra file…'), run: () => (exporting = true) }] : []), { label: t('Nhập VPS từ file…'), run: () => void pickImport() }]}
          />
        {/if}
      </div>
      {#if adding && groupErr}<p class="err" id="group-err" role="alert">{groupErr}</p>{/if}

      {#if !panelOpen && !dismissed && due.length}
        <div class="note-warn due">
          <p>
            {t('{0} VPS cần gia hạn:', due.length)}
            {#each due.slice(0, 3) as h, i (h.id)}{i ? ', ' : ''}<button class="linkbtn" type="button" title={t('Sửa {0}', h.name)} onclick={() => openPanel({ kind: 'edit', id: h.id })}>{h.name}</button>&nbsp;<span class="nw">({exp.get(h.id)?.text})</span>{/each}{#if due.length > 3}{' '}{t('và {0} VPS khác', due.length - 3)}{/if}
          </p>
          <button class="ghost icon-btn x" type="button" aria-label={t('Ẩn nhắc gia hạn đến lần mở app sau')} title={t('Ẩn đến lần mở app sau')} onclick={dismissDue}><Icon name="close" size={15} /></button>
        </div>
      {/if}

      {#if unshared}
        <p class="unshared">
          <Icon name="people" size={15} stroke="#7CC4D8" />
          <span>{t('{0} VPS trong nhóm này chưa chia sẻ.', unshared.unshared)}</span>
          <button class="linkbtn" type="button" onclick={() => openShare(unshared)}>{t('Chọn VPS chia sẻ')}</button>
        </p>
      {/if}

      <div class="grid" class:compact={panelOpen}>
        {#each shown as h (h.id)}
          {@const open = openIds.has(h.id)}
          {@const tag = groupNames(h)}
          {@const check = app.checks[h.id]}
          <div class="cell">
            <button class="card host" class:editing={editingId === h.id} type="button" onclick={() => openHost(h)} title={cardTitle(h)}>
              {#if tag}<span class="gtag" title={tag}>{tag}</span>{/if}
              <span class="logo">
                <DistroLogo os={h.os} />
                {#if check}<span class="alive" class:bad={check.state === 'down'} class:wait={check.state === 'wait'} title={checkText(h, check)}><span class="sr-only">{checkText(h, check)}</span></span>{/if}
              </span>
              <span class="txt">
                <span class="name">{h.name}</span>
                <span class="addr mono">{h.user}@{h.addr}{h.port !== (isRdp(h) ? RDP_PORT : 22) ? `:${h.port}` : ''}</span>
                {#if !panelOpen}
                  {@const e = exp.get(h.id)}
                  <span class="note">
                    <span class="when" class:open>{#if open}<span class="dot"></span>{t('Đang mở')}{:else}{fmtLastUsed(h.lastUsed)}{/if}</span>
                    {#if e}<span class="exp" class:urgent={e.urgent}><span aria-hidden="true">·</span> {e.text}</span>{/if}
                  </span>
                {/if}
              </span>
            </button>
            {#if !panelOpen && !h.readOnly}
              <div class="more"><Menu label={t('Sửa, chọn nhóm hoặc xóa {0}', h.name)} items={hostMenu(h)} /></div>
            {:else if !panelOpen && (h.canEdit || h.canDelete)}
              <div class="more"><Menu label={h.canDelete ? t('Sửa hoặc xóa {0}', h.name) : t('Sửa {0}', h.name)} items={hostMenu(h)} /></div>
            {/if}
          </div>
        {/each}
      </div>

      {#if locals.length}
        <section class="local" aria-labelledby="wsl-title">
          <h2 id="wsl-title">{t('Linux trên máy này (WSL)')}</h2>
          <div class="grid">
            {#each locals as d (d.id)}
              <button class="card host wsl" type="button" onclick={() => openWsl(d)} title={t('Mở {0}', d.name)}>
                <DistroLogo os={d.os} />
                <span class="txt">
                  <span class="name">{d.name}</span>
                  <span class="note" class:open={openIds.has(d.id)}>
                    {#if openIds.has(d.id)}<span class="dot"></span>{t('Đang mở')}{:else}{t('Không cần SSH')}{/if}
                  </span>
                </span>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      {#if shown.length === 0 && !locals.length && app.listLoaded}
        <div class="empty">
          {#if quick}
            <strong>{t('Kết nối nhanh tới {0}', app.query.trim())}</strong>
            <span>{t('Bấm Kết nối. Bạn có thể lưu host này sau khi vào được.')}</span>
          {:else if app.query.trim()}
            <strong>{t('Không có host nào khớp')}</strong>
            <span>{t('Thử tên khác, hoặc gõ user@ip để kết nối nhanh.')}</span>
          {:else}
            <strong>{t('Nhóm này chưa có host')}</strong>
            {#if picked?.readOnly}
              {#if picked.canAdd}<span>{t('Bấm Thêm host để thêm VPS cho cả nhóm.')}</span>{/if}
            {:else}
              <span>{t('Bấm ⋯ trên một host rồi chọn Nhóm, hoặc chọn nhóm khi thêm host.')}</span>
            {/if}
          {/if}
        </div>
      {/if}
    {/if}
  </main>

  {#if app.panel.kind === 'add' || app.panel.kind === 'edit'}
    {#await HostForm() then M}
      {#key app.panel.kind === 'edit' ? app.panel.id : 'add'}
        <M.default id={app.panel.kind === 'edit' ? app.panel.id : ''} />
      {/key}
    {/await}
  {:else if app.panel.kind === 'share'}
    {#await SharePanel() then M}
      {#key app.panel.groupId}<M.default groupId={app.panel.groupId} />{/key}
    {/await}
  {:else if app.panel.kind === 'join'}
    {#await JoinPanel() then M}<M.default />{/await}
  {/if}
</div>

{#if dialog}
  <GroupDialog
    group={dialog}
    onshare={() => fromDialog(openShare)}
    ondelete={() => fromDialog(removeGroup)}
    onleave={() => fromDialog(leave)}
    onclose={() => (dialog = undefined)}
  />
{/if}

{#if confirm}
  <Confirm {...confirm} onclose={() => (confirm = null)} />
{/if}

{#if exporting}<ExportHosts onclose={() => (exporting = false)} />{/if}
{#if importFile}<ImportHosts file={importFile} onclose={() => (importFile = '')} />{/if}

<style>
  .layout { flex: 1; min-width: 0; display: flex; }
  .main { flex: 1; min-width: 0; overflow-y: auto; padding: 18px 24px 28px; display: flex; flex-direction: column; gap: 18px; }
  .with-panel .main { padding-top: 22px; }
  @media (max-width: 1099px) {
    .with-panel .main { display: none; }
    .with-panel :global(.panel) { flex: 1 1 auto; width: auto; }
  }

  .toolbar { display: flex; flex-wrap: wrap; gap: 10px; }
  .search {
    flex: 1 1 300px; display: flex; align-items: center; gap: 10px; height: 44px; padding: 0 6px 0 14px;
    background: var(--bg-card); border: 1px solid var(--line-mid); border-radius: var(--r-box);
  }
  .search:focus-within { border-color: var(--accent); }
  .search input { flex: 1; min-width: 0; height: 100%; border: 0; outline: 0; background: transparent; color: var(--text); font-size: 15px; }
  .search input::placeholder { color: #8b8e97; }
  .connect { display: flex; align-items: center; height: 32px; padding: 0 14px; border: 0; border-radius: var(--r-ghost); background: var(--accent); color: var(--on-accent); font-weight: 600; }
  .connect:hover { background: var(--accent-hover); }
  .add {
    display: flex; align-items: center; gap: 8px; height: 44px; padding: 0 18px; border: 0; border-radius: var(--r-box);
    background: var(--accent); color: var(--on-accent); font-weight: 600;
  }
  .add:hover { background: var(--accent-hover); }

  .chips { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
  .gh { display: flex; align-items: center; gap: 7px; height: 36px; padding: 0 12px; }
  .gedit { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
  .gedit .input { width: 180px; height: 36px; }
  .gbtn { height: 36px; padding: 0 10px; }
  .gbtn:first-of-type { color: var(--accent); font-weight: 600; }

  /* A group: its name, then ⋯ at the edge. Drag it to change the order. */
  .gchip { gap: 0; padding: 0; }
  .gchip.on { background: var(--bg-chip-on); border-color: var(--line-on); }
  .gname { display: flex; align-items: center; gap: 8px; height: 100%; padding: 0 4px 0 14px; border: 0; background: transparent; color: inherit; font-weight: inherit; border-radius: inherit; }
  .gname:last-child { padding-right: 14px; }
  .gmore { display: grid; place-items: center; width: 26px; height: 28px; margin-right: 3px; padding: 0; border: 0; border-radius: var(--r-ghost); background: transparent; color: var(--text-4); }
  .gmore:hover { background: var(--bg-ghost-hover); color: var(--text); }
  .gchip:global(.dragging) { position: relative; z-index: 2; background: var(--bg-chip-on); box-shadow: 0 4px 14px rgb(0 0 0 / 45%); cursor: grabbing; }

  /* Room for the group names on the top edge of the cards. */
  .grid { row-gap: 20px !important; }
  .local .grid { row-gap: 12px !important; }
  .logo { position: relative; flex: none; display: flex; }
  .alive { position: absolute; right: -4px; bottom: -4px; width: 14px; height: 14px; border-radius: 50%; border: 3px solid var(--bg-card); background: #4cc38a; }
  .host:hover .alive { border-color: var(--bg-card-hover); }
  .alive.bad { background: #f0524f; }
  .alive.wait { background: var(--text-4); animation: pulse 1s ease-in-out infinite; }
  @keyframes pulse { 50% { opacity: 0.35; } }
  @media (prefers-reduced-motion: reduce) { .alive.wait { animation: none; } }
  .checkbtn { margin-left: auto; display: flex; align-items: center; gap: 8px; }
  .gtag {
    position: absolute; top: -9px; left: 13px; max-width: calc(100% - 64px); height: 18px; padding: 0 8px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
    border: 1px solid var(--line-mid); border-radius: 6px; background: var(--bg); color: var(--text-2); font-size: 11.5px; line-height: 16px; font-weight: 600;
  }
  .host:hover .gtag { border-color: var(--line-on); color: var(--text); }
  .grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 280px), 1fr)); gap: 12px; }
  .grid.compact { grid-template-columns: repeat(auto-fill, minmax(min(100%, 260px), 1fr)); }
  .cell { position: relative; min-width: 0; }
  .local { display: flex; flex-direction: column; gap: 10px; }
  .local h2 { font-size: 13px; font-weight: 600; color: var(--text-3); }
  .host.wsl { padding: 11px 14px; }
  .host {
    width: 100%; height: 100%; display: flex; align-items: center; gap: 14px; padding: 14px 48px 14px 14px; border-radius: var(--r-card);
    color: var(--text); text-align: left;
  }
  .compact .host { padding: 14px; }
  .host.editing { border-color: var(--accent); }
  .txt { min-width: 0; display: flex; flex-direction: column; gap: 3px; }
  .name { font-size: 15px; font-weight: 600; overflow-wrap: anywhere; }
  .addr { font-size: 12.5px; color: var(--text-3); overflow-wrap: anywhere; }
  /* One line whatever it holds: it may run under the ⋯ button, and the time gives way to the renewal. */
  .note { display: flex; align-items: center; gap: 6px; margin-right: -34px; font-size: 12px; color: var(--text-4); white-space: nowrap; }
  .when { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
  .when.open { color: var(--info-text); }
  .dot { display: inline-block; width: 7px; height: 7px; margin-right: 6px; border-radius: 50%; background: var(--info); vertical-align: 1px; }
  .exp { flex: none; }
  .exp.urgent { color: var(--danger); font-weight: 600; }

  .unshared { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; margin: -6px 0 -4px; font-size: 13px; color: var(--text-3); }
  .unshared .linkbtn { font-size: 13px; }
  .due { align-items: center; padding: 8px 8px 8px 14px; }
  .due p { flex: 1; min-width: 0; }
  .due .nw { white-space: nowrap; }
  .due .x { flex: none; width: 30px; height: 30px; color: var(--danger-fg); }
  .more { position: absolute; top: 10px; right: 8px; }

  .empty { display: flex; flex-direction: column; align-items: flex-start; gap: 6px; padding: 24px; border: 1px dashed var(--line-mid); border-radius: var(--r-card); }
  .empty strong { font-size: 16px; }
  .empty span { color: var(--text-3); }

  .blank { flex: 1; display: flex; align-items: center; justify-content: center; }
  .blank-in { max-width: 420px; display: flex; flex-direction: column; align-items: flex-start; gap: 16px; }
  .blank-text { display: flex; flex-direction: column; gap: 8px; }
  .blank-text h2 { font-size: 26px; font-weight: 600; line-height: 1.25; }
  .blank-text p { font-size: 15px; line-height: 1.55; color: var(--text-2); }
  .btns { display: flex; flex-wrap: wrap; gap: 10px; }
</style>
