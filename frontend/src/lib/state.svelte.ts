// App state with runes. Views read from `app`; actions live here so the views stay small.

import { setLang, t, type Lang } from './i18n.svelte';
import type { HistoryEntry } from './suggest';
import { api, b64ToBytes, errText, on } from './api';
import type {
  GroupView,
  HostInput,
  HostKeyInfo,
  HostView,
  MachineKey,
  SessionStateEvent,
  SessionStateKind,
  Settings,
  SyncState,
  WSLDistro,
  HostCheckState,
} from './types';
import { isRdp } from './distro';
import { MAX_PANES, Split } from './split.svelte';
import { fold } from './text';

export type View = 'hosts' | 'keys' | 'known' | 'logs' | 'settings';
export type Panel =
  | { kind: 'none' }
  | { kind: 'add' }
  | { kind: 'edit'; id: string }
  | { kind: 'share'; groupId: string }
  | { kind: 'join' };

let tabSeq = 0;

/** One terminal tab. Reactive fields drive the UI; bytes go through `sink`. */
export class Tab {
  readonly key = `t${++tabSeq}`;
  sid = $state('');
  hostId = $state('');
  title = $state('');
  os = $state('');
  target = $state('');
  quick = $state(false);
  state = $state<SessionStateKind>('connecting');
  message = $state('');
  hostKey = $state<HostKeyInfo | null>(null);
  canSave = $state(true);
  startedAt = $state(0);
  connectingSince = $state(Date.now());
  lostAt = $state(0);
  latency = $state(0);
  /** The terminal has shown a shell at least once. */
  everOpen = $state(false);
  /** When the next automatic reconnect starts; 0 for none. */
  retryAt = $state(0);
  retries = 0;
  retryTimer = 0;
  /** A file of this VPS is being edited and not saved yet. */
  unsaved = false;

  // Not reactive: output waiting for the terminal, and the writer it installs.
  pending: Uint8Array[] = [];
  sink: ((b: Uint8Array) => void) | null = null;
  /** Types text as if pasted; installed by the terminal, like the next two. */
  paste: ((s: string) => void) | null = null;
  /** Takes keys typed in another pane. */
  typeIn: ((s: string) => void) | null = null;
  /** Types a saved command. False when a full-screen program is in the way. */
  command: ((text: string, run: boolean) => boolean) | null = null;

  constructor(init: { hostId: string; title: string; os: string; target: string; quick: boolean }) {
    this.hostId = init.hostId;
    this.title = init.title;
    this.os = init.os;
    this.target = init.target;
    this.quick = init.quick;
  }

  write(b: Uint8Array) {
    if (this.sink) this.sink(b);
    else this.pending.push(b);
  }
}

const EMPTY_SYNC: SyncState = { state: 'off', email: '', lastSync: 0, message: '' };

class AppState {
  phase = $state<'loading' | 'new' | 'locked' | 'open'>('loading');
  /** Email found by GoogleRestore, shown on the unlock screen. */
  restoreEmail = $state('');
  /** Unlock screen: the remember box starts checked after Lock(). */
  sync = $state<SyncState>({ ...EMPTY_SYNC });
  version = $state('');

  hosts = $state<HostView[]>([]);
  groups = $state<GroupView[]>([]);
  listLoaded = $state(false);
  machineKey = $state<MachineKey | null>(null);
  settings = $state<Settings | null>(null);

  view = $state<View>('hosts');
  /** Suggestions as a list (F2) instead of grey text. */
  /** Results of checkHosts by host id, until the next check. */
  checks = $state<Record<string, HostCheckState>>({});
  checking = $state(false);
  /** Linux systems on this computer. */
  wsl = $state.raw<WSLDistro[]>([]);
  suggestList = $state(localStorage.getItem('suggestList') === '1');
  panel = $state<Panel>({ kind: 'none' });
  group = $state(''); // '' = all hosts
  query = $state('');

  tabs = $state<Tab[]>([]);
  active = $state('hosts'); // 'hosts' or a Tab.key
  termFontSize = $state(15);
  /** Tabs that show several terminals. */
  splits = $state<Split[]>([]);
  /** Height of the footer below the panes. */
  footHeight = $state(45);

  /** A function is called while rendering, so the text follows a language switch. */
  toast = $state<{ id: number; text: string | (() => string) } | null>(null);
  /** Bumped to ask the hosts view to focus its search box. */
  focusSearch = $state(0);

  get activeTab(): Tab | undefined {
    return this.tabs.find((t) => t.key === this.active);
  }

  splitOf(key: string): Split | undefined {
    return this.splits.find((s) => s.panes.includes(key));
  }

  /** On screen: the active tab, or in a split with it. */
  shown(key: string): boolean {
    return this.active === key || !!this.splitOf(key)?.panes.includes(this.active);
  }

  /** What the tab bar shows: a split counts once, as its first pane. */
  get bar(): Tab[] {
    return this.tabs.filter((t) => (this.splitOf(t.key)?.panes[0] ?? t.key) === t.key);
  }

  hostById(id: string): HostView | undefined {
    return this.hosts.find((h) => h.id === id);
  }

  groupById(id: string): GroupView | undefined {
    return this.groups.find((g) => g.id === id);
  }
}

export const app = new AppState();

// ---------- toast ----------

let toastTimer = 0;
export function toast(text: string | (() => string)) {
  clearTimeout(toastTimer);
  app.toast = { id: Date.now(), text };
  toastTimer = window.setTimeout(() => (app.toast = null), 4500);
}

/** Runs an action and shows its error in a toast; returns false on error. */
export async function attempt(fn: () => Promise<unknown>): Promise<boolean> {
  try {
    await fn();
    return true;
  } catch (e) {
    toast(errText(e));
    return false;
  }
}

// ---------- startup ----------

let readySent = false;
/** Tells Go the first useful screen is painted (used for benchmarks). */
export function markReady() {
  if (readySent) return;
  readySent = true;
  requestAnimationFrame(() => setTimeout(() => void api.Ready().catch(() => {}), 0));
}

export async function chooseLang(l: Lang) {
  try {
    await Promise.all([setLang(l), api.SetLanguage(l)]);
  } catch (e) {
    toast(errText(e));
  }
}

let eventsBound = false;
export async function start() {
  const st = await api.Status();
  if (st.lang) await setLang(st.lang === 'en' ? 'en' : 'vi');
  else await chooseLang(navigator.languages.some((l) => l.startsWith('vi')) ? 'vi' : 'en');
  app.version = st.version;
  app.sync = st.sync ?? { ...EMPTY_SYNC };
  bindEvents();
  if (st.state === 'open') await enterOpen();
  else app.phase = st.state;
}

function bindEvents() {
  if (eventsBound) return;
  eventsBound = true;
  on('hosts:changed', () => void loadList());
  on('sync:state', (s) => (app.sync = s));
  on('host:check', (c) => (app.checks[c.id] = { state: c.ok ? 'up' : 'down', ms: c.ms, message: c.message.replace(/\.$/, ''), at: Date.now() }));
  on('session:state', (e) => route(e.sid, { k: 'state', e }));
  on('session:data', (e) => route(e.sid, { k: 'data', b64: e.b64 }));
  on('session:latency', (e) => route(e.sid, { k: 'lat', ms: e.ms }));
}

/** After create or unlock: load what the main screen needs. */
export async function enterOpen() {
  const list = loadList();
  const settings = api.GetSettings().then((s) => {
    app.settings = s;
    app.termFontSize = s.fontSize || 15;
  });
  void loadMachineKey();
  await Promise.allSettled([list, settings]);
  app.phase = 'open';
  // Asking WSL takes a moment: not before the list is on screen.
  setTimeout(() => void api.WSLDistros().then((l) => (app.wsl = l ?? [])).catch(() => {}), 300);
}

let listInFlight: Promise<void> | null = null;
let listAgain = false;
export function loadList(): Promise<void> {
  if (listInFlight) {
    listAgain = true;
    return listInFlight;
  }
  listInFlight = (async () => {
    try {
      do {
        listAgain = false;
        const l = await api.List();
        app.hosts = l.hosts ?? [];
        app.groups = l.groups ?? [];
        app.listLoaded = true;
        if (app.group && app.group !== NO_GROUP && !app.groups.some((g) => g.id === app.group)) app.group = '';
      } while (listAgain);
    } catch (e) {
      toast(errText(e));
    } finally {
      listInFlight = null;
    }
  })();
  return listInFlight;
}

export async function loadMachineKey() {
  try {
    app.machineKey = await api.MachineKey();
  } catch {
    app.machineKey = null;
  }
}

export async function saveSettings(patch: Partial<Settings>) {
  if (!app.settings) return;
  const next = { ...app.settings, ...patch };
  const prev = app.settings;
  app.settings = next;
  try {
    await api.SaveSettings(next);
  } catch (e) {
    app.settings = prev;
    toast(errText(e));
  }
}

// ---------- command suggestions ----------

let history: HistoryEntry[] | null = null;
let historyLoad: Promise<void> | null = null;

/** Commands typed before, oldest first. Empty until loaded. */
export function commandHistory(): readonly HistoryEntry[] {
  if (!history && !historyLoad) {
    historyLoad = api
      .CommandHistory()
      .then((h) => void (history = h ?? []))
      .catch(() => {})
      .finally(() => (historyLoad = null));
  }
  return history ?? [];
}

export function setSuggestList(on: boolean) {
  app.suggestList = on;
  localStorage.setItem('suggestList', on ? '1' : '0');
}

export function rememberCommand(host: string, cmd: string) {
  if (history) {
    history = history.filter((e) => e.cmd !== cmd || e.host !== host);
    history.push({ cmd, host });
  }
  void api.AddCommand(host, cmd).catch(() => {});
}

export async function clearHistory() {
  await api.ClearHistory();
  history = null;
}

export async function lockNow() {
  history = null;
  for (const t of [...app.tabs]) closeTab(t);
  await api.Lock();
  app.restoreEmail = '';
  app.panel = { kind: 'none' };
  app.view = 'hosts';
  app.phase = 'locked';
}

// ---------- navigation ----------

// A panel holding input that is not saved yet can stop it being closed: its guard
// returns true when it takes over, and runs `next` itself once the user agrees.
let panelGuard: ((next: () => void) => boolean) | null = null;

/** Installs the guard of the open panel; returns the function that removes it. */
export function guardPanel(fn: (next: () => void) => boolean): () => void {
  panelGuard = fn;
  return () => {
    if (panelGuard === fn) panelGuard = null;
  };
}

function leavePanel(next: () => void) {
  if (app.panel.kind !== 'none' && panelGuard?.(next)) return;
  next();
}

export function go(view: View) {
  leavePanel(() => {
    app.view = view;
    app.active = 'hosts';
    app.panel = { kind: 'none' };
  });
}

export function openPanel(p: Panel) {
  leavePanel(() => {
    app.view = 'hosts';
    app.active = 'hosts';
    app.panel = p;
  });
}

export function closePanel() {
  leavePanel(() => (app.panel = { kind: 'none' }));
}

// ---------- sessions ----------

type Routed = { k: 'state'; e: SessionStateEvent } | { k: 'data'; b64: string } | { k: 'lat'; ms: number };

const bySid = new Map<string, Tab>();
// Events can arrive before OpenSession returns the sid: keep them and replay.
const early = new Map<string, { at: number; items: Routed[] }>();

function route(sid: string, item: Routed) {
  const tab = bySid.get(sid);
  if (tab) return apply(tab, item);
  const now = Date.now();
  for (const [k, v] of early) if (now - v.at > 60000) early.delete(k);
  const box = early.get(sid) ?? { at: now, items: [] };
  box.items.push(item);
  early.set(sid, box);
}

function register(tab: Tab, sid: string) {
  tab.sid = sid;
  bySid.set(sid, tab);
  const box = early.get(sid);
  early.delete(sid);
  if (box) for (const it of box.items) apply(tab, it);
}

function apply(tab: Tab, it: Routed) {
  if (it.k === 'data') {
    tab.write(b64ToBytes(it.b64));
    return;
  }
  if (it.k === 'lat') {
    tab.latency = it.ms;
    return;
  }
  const e = it.e;
  const was = tab.state;
  tab.state = e.state;
  tab.message = e.message ?? '';
  tab.hostKey = e.hostKey ?? null;
  tab.canSave = e.canSave ?? true;
  if (e.startedAt) {
    tab.startedAt = e.startedAt;
    tab.everOpen = true;
  }
  if (e.state === 'connecting' && was !== 'connecting') tab.connectingSince = Date.now();
  if (e.state === 'open') {
    tab.retries = 0;
    tab.everOpen = true;
    if (!tab.startedAt) tab.startedAt = Date.now();
  }
  if (e.state === 'lost') {
    // Its next shell starts in another directory: typing to all must not go on there by itself.
    app.splitOf(tab.key)?.tick(tab.key, false);
    if (!tab.retries) tab.lostAt = Date.now(); // keep the time of the first loss
    if (!e.startedAt) tab.startedAt = 0;
  }
  if (e.state === 'lost' && e.retry && tab.everOpen && (e.startedAt || tab.retries)) scheduleRetry(tab);
  if (e.state === 'closed') {
    if (tab.unsaved) {
      // Logged out by itself, say. Connecting again starts a new session.
      bySid.delete(tab.sid);
      tab.sid = '';
      tab.state = 'lost';
      tab.lostAt = Date.now();
      tab.message = e.message || t('VPS đã đóng phiên này');
      return;
    }
    // The shell exited normally: the tab closes itself.
    if (e.message) toast(e.message);
    removeTab(tab);
  }
}

// ---------- automatic reconnect ----------

const WAITS = [2, 4, 8, 15, 30]; // seconds, the last one repeats
const MAX_RETRIES = 120; // about an hour

function scheduleRetry(tab: Tab) {
  if (tab.retries >= MAX_RETRIES) return stopRetry(tab);
  const s = WAITS[Math.min(tab.retries, WAITS.length - 1)];
  tab.retries++;
  tab.retryAt = Date.now() + s * 1000;
  clearTimeout(tab.retryTimer);
  tab.retryTimer = window.setTimeout(() => void autoRetry(tab), s * 1000);
}

async function autoRetry(tab: Tab) {
  clearTimeout(tab.retryTimer);
  tab.retryAt = 0;
  if (!app.tabs.includes(tab) || tab.state !== 'lost') return;
  tab.state = 'connecting';
  tab.message = '';
  tab.connectingSince = Date.now();
  try {
    await api.AutoReconnect(tab.sid);
  } catch (e) {
    tab.state = 'lost';
    tab.message = errText(e);
    stopRetry(tab);
  }
}

export function stopRetry(tab: Tab) {
  clearTimeout(tab.retryTimer);
  tab.retryAt = 0;
  tab.retries = 0;
}

// The network is back: no need to sit out the wait.
window.addEventListener('online', () => {
  for (const t of app.tabs) if (t.retryAt) void autoRetry(t);
});

/** Rough terminal size before xterm has measured anything. */
function estimateSize(): { cols: number; rows: number } {
  const fs = app.termFontSize || 15;
  const w = Math.max(400, window.innerWidth - 40);
  const h = Math.max(200, window.innerHeight - 44 - 45 - 32);
  return { cols: Math.max(40, Math.floor(w / (fs * 0.6))), rows: Math.max(10, Math.floor(h / (fs * 1.2))) };
}

export function targetOf(h: HostView): string {
  return `${h.user}@${h.addr}:${h.port}`;
}

/**
 * Opens a terminal tab for a saved host, or a Remote Desktop window of its own for a Windows one.
 * An open tab for it is focused unless fresh is set.
 */
export async function openHost(h: HostView, fresh = false) {
  if (isRdp(h)) {
    await attempt(() => api.OpenRDP(h.id));
    return;
  }
  if (!fresh) {
    const t = app.tabs.find((x) => x.hostId === h.id);
    if (t) {
      app.active = t.key;
      return;
    }
  }
  const tab = new Tab({ hostId: h.id, title: h.name, os: h.os, target: targetOf(h), quick: false });
  app.tabs.push(tab);
  app.active = tab.key;
  await dial(tab);
}

/** Knocks on the SSH or Remote Desktop port of each host; the dots on the cards follow. */
export async function checkHosts(ids: string[]) {
  if (app.checking) return;
  if (!navigator.onLine) return toast(() => t('Máy này đang không có mạng nên chưa kiểm tra được.'));
  app.checking = true;
  for (const id of ids) app.checks[id] = { state: 'wait', ms: 0, message: '', at: 0 };
  try {
    await api.CheckHosts(ids);
  } catch (e) {
    toast(errText(e));
  } finally {
    for (const id of ids) if (app.checks[id]?.state === 'wait') delete app.checks[id];
    app.checking = false;
  }
}

/** Opens a Linux of this computer, or its open tab unless fresh is set. */
export async function openWsl(d: WSLDistro, fresh = false) {
  const open = fresh ? undefined : app.tabs.find((x) => x.hostId === d.id);
  if (open) {
    app.active = open.key;
    return;
  }
  const tab = new Tab({ hostId: d.id, title: d.name, os: d.os, target: 'WSL', quick: false });
  app.tabs.push(tab);
  app.active = tab.key;
  await dial(tab);
}

// ---------- panes ----------

/** Puts an open tab next to another one. */
export function joinPane(tab: Tab, to: Tab) {
  if (tab === to || (app.splitOf(to.key)?.panes.length ?? 1) >= MAX_PANES) return;
  leaveSplit(tab);
  let s = app.splitOf(to.key);
  if (!s) {
    app.splits.push(new Split());
    s = app.splits[app.splits.length - 1];
    s.panes.push(to.key);
  }
  s.panes.push(tab.key);
  if (s.together) s.tick(tab.key, false);
  arrange(app.bar);
  app.active = tab.key;
}

/** Opens a new session next to a terminal. */
export async function openBeside(h: HostView | WSLDistro, to: Tab) {
  if ((app.splitOf(to.key)?.panes.length ?? 1) >= MAX_PANES) return;
  const tab = new Tab({ hostId: h.id, title: h.name, os: h.os, target: 'addr' in h ? targetOf(h) : 'WSL', quick: false });
  app.tabs.push(tab);
  joinPane(app.tabs[app.tabs.length - 1], to);
  await dial(tab);
}

/** Gives a pane a tab of its own again. */
export function leaveSplit(tab: Tab) {
  const s = app.splitOf(tab.key);
  if (!s) return;
  s.panes = s.panes.filter((k) => k !== tab.key);
  s.off = s.off.filter((k) => k !== tab.key);
  if (s.panes.length < 2) app.splits = app.splits.filter((x) => x !== s);
}

/** Puts app.tabs in the order of the bar, the panes of a split together. */
function arrange(bar: Tab[]) {
  app.tabs = bar.flatMap((t) => app.splitOf(t.key)?.panes.map((k) => app.tabs.find((x) => x.key === k)!) ?? [t]);
}

/** Shows a tab of the bar, with the pane that was used last. */
export function showTab(key: string) {
  const s = app.splitOf(key);
  app.active = s ? (s.panes.includes(s.last) ? s.last : s.panes[0]) : key;
}

/** The active tab as the bar knows it. */
export function activeBarKey(): string {
  return app.splitOf(app.active)?.panes[0] ?? app.active;
}

/** Connects to user@host[:port] typed in the search box. */
export async function openQuick(target: string) {
  const t = target.trim();
  const full = t.includes(':') && !t.endsWith(']') ? t : `${t}:22`;
  const saved = app.hosts.find((h) => !h.readOnly && targetOf(h) === full);
  if (saved) return openHost(saved);
  const tab = new Tab({ hostId: '', title: t, os: '', target: full, quick: true });
  app.tabs.push(tab);
  app.active = tab.key;
  await dial(tab, t);
}

async function dial(tab: Tab, quick?: string) {
  const { cols, rows } = tab.sid ? { cols: 0, rows: 0 } : estimateSize();
  tab.state = 'connecting';
  tab.message = '';
  tab.connectingSince = Date.now();
  try {
    const sid = quick !== undefined ? await api.OpenQuick(quick, cols, rows) : await api.OpenSession(tab.hostId, cols, rows);
    if (!app.tabs.includes(tab)) {
      void api.CloseSession(sid).catch(() => {});
      return;
    }
    register(tab, sid);
  } catch (e) {
    tab.state = 'lost';
    tab.message = errText(e);
    tab.lostAt = Date.now();
  }
}

/** Retry after lost: Reconnect when Go knows the session, otherwise open again. */
export async function retry(tab: Tab, cols: number, rows: number) {
  stopRetry(tab);
  if (!tab.sid) {
    if (tab.quick) await dial(tab, tab.title);
    else await dial(tab);
    return;
  }
  tab.state = 'connecting';
  tab.message = '';
  tab.connectingSince = Date.now();
  try {
    await api.Reconnect(tab.sid, cols, rows);
  } catch (e) {
    tab.state = 'lost';
    tab.message = errText(e);
  }
}

function removeTab(tab: Tab) {
  const i = app.tabs.indexOf(tab);
  if (i < 0) return;
  const s = app.splitOf(tab.key);
  leaveSplit(tab);
  stopRetry(tab);
  if (tab.sid) bySid.delete(tab.sid);
  tab.sink = null;
  tab.pending = [];
  app.tabs.splice(i, 1);
  if (app.active === tab.key) {
    const next = app.tabs[i] ?? app.tabs[i - 1];
    app.active = s?.panes[0] ?? next?.key ?? 'hosts';
  }
}

/** Closes the tab and its session. */
export function closeTab(tab: Tab) {
  if (tab.sid && tab.state !== 'closed') void api.CloseSession(tab.sid).catch(() => {});
  removeTab(tab);
}

/** Moves a terminal tab by one place or more; Hosts always stays first. */
export function moveTab(key: string, delta: number) {
  const bar = app.bar;
  const i = bar.findIndex((t) => t.key === key);
  const j = i + delta;
  if (i < 0 || j < 0 || j >= bar.length) return false;
  const [t] = bar.splice(i, 1);
  bar.splice(j, 0, t);
  arrange(bar);
  return true;
}

export function switchTab(delta: number) {
  const keys = ['hosts', ...app.bar.map((t) => t.key)];
  const i = keys.indexOf(activeBarKey());
  showTab(keys[(i + delta + keys.length) % keys.length]);
}

export function switchToIndex(n: number) {
  const keys = ['hosts', ...app.bar.map((t) => t.key)];
  const key = n >= 9 ? keys[keys.length - 1] : keys[n - 1];
  if (key) showTab(key);
}

// ---------- hosts ----------

/** A HostInput that keeps everything of h, including its saved password (null). */
export function toInput(h: HostView, patch: Partial<HostInput> = {}): HostInput {
  return {
    id: h.id,
    name: h.name,
    addr: h.addr,
    port: h.port,
    user: h.user,
    groupIds: h.groupIds,
    auth: h.auth,
    keyId: h.keyId,
    password: null,
    os: h.os,
    osManual: h.osManual,
    note: h.note,
    legacyAlgos: h.legacyAlgos,
    expiresAt: h.expiresAt,
    ...patch,
  };
}

/** Hosts matching the search text (accents ignored) and the chosen group. */
/** Value of app.group that shows the hosts outside every group. */
export const NO_GROUP = '-';

export function filterHosts(hosts: HostView[], group: string, query: string): HostView[] {
  const words = fold(query.trim()).split(/\s+/).filter(Boolean);
  return hosts.filter((h) => {
    if (group === NO_GROUP ? h.groupIds.length : group && !h.groupIds.includes(group)) return false;
    if (!words.length) return true;
    const hay = fold(`${h.name} ${h.user}@${h.addr}:${h.port} ${h.note}`);
    return words.every((w) => hay.includes(w));
  });
}
