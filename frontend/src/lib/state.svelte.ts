// App state with runes. Views read from `app`; actions live here so the views stay small.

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
} from './types';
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

  // Not reactive: output waiting for the terminal, and the writer it installs.
  pending: Uint8Array[] = [];
  sink: ((b: Uint8Array) => void) | null = null;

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
  panel = $state<Panel>({ kind: 'none' });
  group = $state(''); // '' = all hosts
  query = $state('');

  tabs = $state<Tab[]>([]);
  active = $state('hosts'); // 'hosts' or a Tab.key
  termFontSize = $state(15);

  toast = $state<{ id: number; text: string } | null>(null);
  /** Bumped to ask the hosts view to focus its search box. */
  focusSearch = $state(0);

  get activeTab(): Tab | undefined {
    return this.tabs.find((t) => t.key === this.active);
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
export function toast(text: string) {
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

let eventsBound = false;
export async function start() {
  const st = await api.Status();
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

export async function lockNow() {
  for (const t of [...app.tabs]) closeTab(t);
  await api.Lock();
  app.restoreEmail = '';
  app.panel = { kind: 'none' };
  app.view = 'hosts';
  app.phase = 'locked';
}

// ---------- navigation ----------

export function go(view: View) {
  app.view = view;
  app.active = 'hosts';
  app.panel = { kind: 'none' };
}

export function openPanel(p: Panel) {
  app.view = 'hosts';
  app.active = 'hosts';
  app.panel = p;
}

export function closePanel() {
  app.panel = { kind: 'none' };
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
    tab.everOpen = true;
    if (!tab.startedAt) tab.startedAt = Date.now();
  }
  if (e.state === 'lost') {
    tab.lostAt = Date.now();
    if (!e.startedAt) tab.startedAt = 0;
  }
  if (e.state === 'closed') {
    // The shell exited normally: the tab closes itself.
    if (e.message) toast(e.message);
    removeTab(tab);
  }
}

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

/** Opens a terminal tab for a saved host. An open tab for it is focused unless fresh is set. */
export async function openHost(h: HostView, fresh = false) {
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
  if (tab.sid) bySid.delete(tab.sid);
  tab.sink = null;
  tab.pending = [];
  app.tabs.splice(i, 1);
  if (app.active === tab.key) {
    const next = app.tabs[i] ?? app.tabs[i - 1];
    app.active = next ? next.key : 'hosts';
  }
}

/** Closes the tab and its session. */
export function closeTab(tab: Tab) {
  if (tab.sid && tab.state !== 'closed') void api.CloseSession(tab.sid).catch(() => {});
  removeTab(tab);
}

/** Moves a terminal tab by one place or more; Hosts always stays first. */
export function moveTab(key: string, delta: number) {
  const i = app.tabs.findIndex((t) => t.key === key);
  const j = i + delta;
  if (i < 0 || j < 0 || j >= app.tabs.length) return false;
  const [t] = app.tabs.splice(i, 1);
  app.tabs.splice(j, 0, t);
  return true;
}

export function switchTab(delta: number) {
  const keys = ['hosts', ...app.tabs.map((t) => t.key)];
  const i = keys.indexOf(app.active);
  app.active = keys[(i + delta + keys.length) % keys.length];
}

export function switchToIndex(n: number) {
  const keys = ['hosts', ...app.tabs.map((t) => t.key)];
  app.active = n >= 9 ? keys[keys.length - 1] : (keys[n - 1] ?? app.active);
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
    groupId: h.groupId,
    auth: h.auth,
    keyId: h.keyId,
    password: null,
    os: h.os,
    osManual: h.osManual,
    note: h.note,
    legacyAlgos: h.legacyAlgos,
    ...patch,
  };
}

/** Hosts matching the search text (accents ignored) and the chosen group. */
/** Value of app.group that shows the hosts outside every group. */
export const NO_GROUP = '-';

export function filterHosts(hosts: HostView[], group: string, query: string): HostView[] {
  const words = fold(query.trim()).split(/\s+/).filter(Boolean);
  return hosts.filter((h) => {
    if (group && h.groupId !== (group === NO_GROUP ? '' : group)) return false;
    if (!words.length) return true;
    const hay = fold(`${h.name} ${h.user}@${h.addr}:${h.port} ${h.note}`);
    return words.every((w) => hay.includes(w));
  });
}
