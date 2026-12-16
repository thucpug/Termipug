<script lang="ts">
  import { tick } from 'svelte';
  import Confirm from '../components/Confirm.svelte';
  import DistroLogo from '../components/DistroLogo.svelte';
  import GroupDialog from '../components/GroupDialog.svelte';
  import Icon from '../components/Icon.svelte';
  import Menu, { type MenuItem } from '../components/Menu.svelte';
  import Pug from '../components/Pug.svelte';
  import { api, errText } from '../lib/api';
  import { lazy } from '../lib/lazy';
  import { sortable } from '../lib/sortable';
  import {
    app,
    attempt,
    closePanel,
    filterHosts,
    go,
    loadList,
    NO_GROUP,
    openHost,
    openPanel,
    openQuick,
    toInput,
    toast,
  } from '../lib/state.svelte';
  import { fmtLastUsed, isQuickTarget } from '../lib/text';
  import type { GroupView, HostView } from '../lib/types';

  const HostForm = lazy(() => import('./HostForm.svelte'));
  const SharePanel = lazy(() => import('./SharePanel.svelte'));
  const JoinPanel = lazy(() => import('./JoinPanel.svelte'));

  let searchEl = $state<HTMLInputElement>();
  let confirm = $state<{ title: string; text: string; action: string; run: () => Promise<unknown> } | null>(null);

  let dialog = $state<GroupView>(); // the group whose ⋮ is open
  let adding = $state(false); // typing the name of a new group
  let groupName = $state('');
  let groupErr = $state('');
  let groupBusy = $state(false);

  const panelOpen = $derived(app.panel.kind !== 'none');
  const shown = $derived(filterHosts(app.hosts, app.group, app.query));
  const quick = $derived(isQuickTarget(app.query));
  const openIds = $derived(new Set(app.tabs.map((t) => t.hostId)));
  const editingId = $derived(app.panel.kind === 'edit' ? app.panel.id : '');
  const blank = $derived(app.listLoaded && app.hosts.length === 0 && app.groups.length === 0);
  const loose = $derived(app.hosts.filter((h) => !h.groupId).length);
  const ownGroups = $derived(app.groups.filter((g) => !g.readOnly));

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
      else if (shown.length === 1) void openHost(shown[0]);
    } else if (e.key === 'Escape' && app.query) {
      e.stopPropagation();
      app.query = '';
    }
  }

  function connectQuick() {
    void openQuick(app.query.trim());
  }

  function hostMenu(h: HostView): MenuItem[] {
    const items: MenuItem[] = [{ label: 'Sửa', run: () => openPanel({ kind: 'edit', id: h.id }) }];
    if (openIds.has(h.id)) items.push({ label: 'Mở thêm phiên', run: () => openHost(h, true) });
    items.push({ label: 'Nhân bản', run: () => duplicate(h) });
    items.push({
      label: 'Chuyển nhóm',
      sub: [
        ...ownGroups.map((g) => ({ label: g.name, current: g.id === h.groupId, run: () => move(h, g.id) })),
        { label: 'Chưa có nhóm', current: !h.groupId, run: () => move(h, '') },
      ],
    });
    items.push({
      label: 'Xóa',
      danger: true,
      run: () =>
        (confirm = {
          title: `Xóa ${h.name}?`,
          text: 'Host này sẽ bị xóa khỏi danh sách, kể cả mật khẩu đã lưu. Không hoàn tác được.',
          action: 'Xóa host',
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

  async function move(h: HostView, groupId: string) {
    if (h.groupId === groupId) return;
    const ok = await attempt(() => api.SaveHost(toInput(h, { groupId })));
    if (ok) {
      await loadList();
      const g = groupId ? app.groupById(groupId)?.name : '';
      toast(g ? `Đã chuyển ${h.name} sang nhóm ${g}.` : `Đã đưa ${h.name} ra khỏi nhóm.`);
    }
  }

  function removeGroup(g: GroupView) {
    const n = g.count;
    confirm = {
      title: `Xóa nhóm ${g.name}?`,
      text:
        (n ? `${n} VPS trong nhóm không bị xóa, chỉ chuyển về mục Chưa có nhóm.` : 'Nhóm này đang trống.') +
        (g.shared ? ` Việc chia sẻ với ${g.recipients.join(', ')} cũng dừng lại.` : ''),
      action: 'Xóa nhóm',
      run: async () => {
        if (g.shared) await api.Unshare(g.id, '');
        await api.DeleteGroup(g.id);
        await loadList();
        app.group = n ? NO_GROUP : '';
        toast(n ? `Đã xóa nhóm ${g.name}. ${n} VPS chuyển về Chưa có nhóm.` : `Đã xóa nhóm ${g.name}.`);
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
      groupErr = 'Nhập tên nhóm.';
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
      title: `Rời nhóm ${g.name}?`,
      text: `Bạn sẽ không còn thấy các host do ${g.sharedBy || 'người kia'} chia sẻ. Muốn xem lại phải nhập mã chia sẻ lần nữa.`,
      action: 'Rời nhóm',
      run: async () => {
        await api.LeaveShare(g.id);
        app.group = '';
        await loadList();
      },
    };
  }

  function shareText(g: GroupView): string {
    if (g.readOnly) return `${g.sharedBy || 'Một người'} chia sẻ cho bạn, chỉ xem và kết nối`;
    if (g.shared && g.recipients.length) return `Đang chia sẻ với ${g.recipients.join(', ')}`;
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
    <h1 class="sr-only">Hosts</h1>
    {#if blank}
      <div class="blank">
        <div class="blank-in">
          <Pug size={68} />
          <div class="blank-text">
            <h2>Chưa có VPS nào</h2>
            <p>Thêm VPS đầu tiên, lần sau chỉ cần bấm vào là mở terminal.</p>
          </div>
          <div class="btns">
            <button class="btn primary" type="button" onclick={() => openPanel({ kind: 'add' })}><Icon name="plus" size={15} width={2.6} />Thêm host</button>
            <button class="btn" type="button" onclick={() => openPanel({ kind: 'join' })}>Nhập mã chia sẻ</button>
          </div>
          {#if app.sync.state === 'off'}
            <button class="linkbtn" type="button" onclick={() => go('settings')}>Bật đồng bộ Google</button>
          {/if}
        </div>
      </div>
    {:else}
      {#if !panelOpen}
        <div class="toolbar">
          <div class="search">
            <Icon name="search" size={17} stroke="#9DA0A8" />
            <label for="q" class="sr-only">Tìm host hoặc kết nối nhanh</label>
            <input
              id="q"
              bind:this={searchEl}
              type="text"
              bind:value={app.query}
              onkeydown={onSearchKey}
              placeholder="Tìm host, hoặc gõ user@ip để kết nối"
              autocomplete="off"
              spellcheck="false"
            />
            {#if quick}
              <button class="connect" type="button" onclick={connectQuick}>Kết nối</button>
            {/if}
          </div>
          <button class="add" type="button" onclick={() => openPanel({ kind: 'add' })}><Icon name="plus" size={15} width={2.6} />Thêm host</button>
        </div>
      {/if}

      <div class="chips" role="group" aria-label="Lọc theo nhóm" use:sortable={sort}>
        <button class="chip" type="button" aria-pressed={app.group === ''} onclick={() => (app.group = '')}>Tất cả<span class="n">{app.hosts.length}</span></button>
        {#each app.groups as g (g.id)}
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div class="chip gchip" class:on={app.group === g.id} data-sort oncontextmenu={(e) => { e.preventDefault(); if (!panelOpen) dialog = g; }}>
            <button class="gname" type="button" aria-pressed={app.group === g.id} title={shareText(g) || undefined} onclick={() => (app.group = g.id)}>
              {g.name}<span class="n">{g.count}</span>
              {#if g.shared}<Icon name="people" size={15} stroke="#7CC4D8" label={shareText(g)} />{/if}
              {#if g.readOnly}<Icon name="people" size={15} stroke="#A3A6AE" label={shareText(g)} />{/if}
            </button>
            {#if !panelOpen}
              <button class="gmore" type="button" data-nodrag aria-label="Tùy chọn nhóm {g.name}" aria-haspopup="dialog" onclick={() => (dialog = g)}>
                <svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="12" cy="5" r="1.9" /><circle cx="12" cy="12" r="1.9" /><circle cx="12" cy="19" r="1.9" /></svg>
              </button>
            {/if}
          </div>
        {/each}
        {#if loose && app.groups.length}
          <button class="chip" type="button" aria-pressed={app.group === NO_GROUP} onclick={() => (app.group = NO_GROUP)}>Chưa có nhóm<span class="n">{loose}</span></button>
        {/if}
        {#if !panelOpen}
          {#if adding}
            <span class="gedit">
              <label for="group-name" class="sr-only">Tên nhóm mới</label>
              <input id="group-name" class="input" bind:value={groupName} onkeydown={groupKey} placeholder="Tên nhóm" disabled={groupBusy} autocomplete="off" aria-invalid={!!groupErr} aria-describedby="group-err" />
              <button class="ghost gbtn" type="button" onclick={saveGroup} disabled={groupBusy}>Tạo</button>
              <button class="ghost gbtn" type="button" onclick={() => (adding = false)}>Hủy</button>
            </span>
          {:else}
            <button class="ghost gh" type="button" onclick={startAdd}><Icon name="plus" size={14} width={2.2} />Nhóm</button>
          {/if}
          <button class="ghost gh" type="button" onclick={() => openPanel({ kind: 'join' })}><Icon name="people" size={15} />Nhập mã chia sẻ</button>
        {/if}
      </div>
      {#if adding && groupErr}<p class="err" id="group-err" role="alert">{groupErr}</p>{/if}

      <div class="grid" class:compact={panelOpen}>
        {#each shown as h (h.id)}
          {@const open = openIds.has(h.id)}
          <div class="cell">
            <button class="card host" class:editing={editingId === h.id} type="button" onclick={() => openHost(h)} title="Kết nối {h.name}">
              <DistroLogo os={h.os} />
              <span class="txt">
                <span class="name">{h.name}</span>
                <span class="addr mono">{h.user}@{h.addr}{h.port !== 22 ? `:${h.port}` : ''}</span>
                {#if !panelOpen}
                  <span class="note" class:open>
                    {#if open}<span class="dot"></span>Đang mở{:else}{fmtLastUsed(h.lastUsed)}{/if}
                  </span>
                {/if}
              </span>
            </button>
            {#if !panelOpen && !h.readOnly}
              <div class="more"><Menu label="Sửa, chuyển nhóm hoặc xóa {h.name}" items={hostMenu(h)} /></div>
            {/if}
          </div>
        {/each}
      </div>

      {#if shown.length === 0 && app.listLoaded}
        <div class="empty">
          {#if quick}
            <strong>Kết nối nhanh tới {app.query.trim()}</strong>
            <span>Bấm Kết nối. Bạn có thể lưu host này sau khi vào được.</span>
          {:else if app.query.trim()}
            <strong>Không có host nào khớp</strong>
            <span>Thử tên khác, hoặc gõ user@ip để kết nối nhanh.</span>
          {:else}
            <strong>Nhóm này chưa có host</strong>
            <span>Bấm ⋯ trên một host rồi chọn Chuyển nhóm, hoặc chọn nhóm khi thêm host.</span>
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

  .grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 280px), 1fr)); gap: 12px; }
  .grid.compact { grid-template-columns: repeat(auto-fill, minmax(min(100%, 260px), 1fr)); }
  .cell { position: relative; min-width: 0; }
  .host {
    width: 100%; display: flex; align-items: center; gap: 14px; padding: 14px 48px 14px 14px; border-radius: var(--r-card);
    color: var(--text); text-align: left;
  }
  .compact .host { padding: 14px; }
  .host.editing { border-color: var(--accent); }
  .txt { min-width: 0; display: flex; flex-direction: column; gap: 3px; }
  .name { font-size: 15px; font-weight: 600; overflow-wrap: anywhere; }
  .addr { font-size: 12.5px; color: var(--text-3); overflow-wrap: anywhere; }
  .note { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--text-4); }
  .note.open { color: var(--info-text); }
  .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--info); }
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
