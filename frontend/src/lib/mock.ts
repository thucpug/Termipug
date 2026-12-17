// Sample backend for running the UI in a plain browser (npm run dev). Loaded only when
// window.go is missing. Example names, example.com emails and 203.0.113.x addresses only.
// ?screen=<name> opens a given screen or state (see SCENARIOS at the bottom).
// ?stats=none: no VPS can tell its CPU, RAM and disk use.

import type {
  Backend,
  GoApp,
  GroupView,
  HostInput,
  HostView,
  KeyView,
  KnownHostView,
  LogView,
  MachineKey,
  SessionStateEvent,
  Settings,
  ShareInfo,
  RemoteEntry,
  ShareRecipient,
  SyncState,
  TunnelView,
  WailsRuntime,
} from './types';
import { addDays, today as dayToday } from './expiry';
import { t } from './i18n.svelte';

const params = new URLSearchParams(location.search);
const screen = params.get('screen') ?? 'main';

const MIN = 60000;
const DAY = 86400000;
const today = (h: number, m: number) => {
  const d = new Date();
  d.setHours(h, m, 0, 0);
  return d.getTime();
};
const daysAgo = (n: number, h: number, m: number) => today(h, m) - n * DAY;
/** Rental end n days from today. */
const expiresIn = (n: number) => addDays(dayToday(), n);

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));
const fail = (msg: string) => Promise.reject(msg);

// ---------- data ----------

let groups: { id: string; name: string }[] = [
  { id: 'g-game', name: 'Game' },
  { id: 'g-web', name: 'Web' },
  { id: 'g-new', name: 'Mới' },
];
const shares: Record<string, ShareRecipient[]> = {
  'g-game': [
    { email: 'banbe@example.com', addedAt: daysAgo(1, 21, 30), canEdit: true },
    { email: 'ketoan@example.com', addedAt: daysAgo(3, 10, 5), canEdit: false },
  ],
};
const shareCode: Record<string, string> = { 'g-game': 'TPUG1-9f2KxQ7mVb3LrT8dYwZc4NhE6sJpA1uG' };
/** Ticked hosts of each shared group: the ones its recipients see. */
const sharedHosts: Record<string, Set<string>> = { 'g-game': new Set(['h1', 'h3']) };
/** Hosts a recipient put into one of my groups. */
const addedBy: Record<string, string> = {};

function host(id: string, name: string, user: string, addr: string, os: string, groupId: string, lastUsed: number, extra: Partial<HostView> = {}): HostView {
  return {
    id, name, addr, port: 22, user, groupIds: groupId ? [groupId] : [], auth: 'password', keyId: '', os, osManual: false, note: '',
    legacyAlgos: false, expiresAt: '', lastUsed, hasPassword: true, readOnly: false, sharedBy: '',
    canEdit: true, canDelete: true, editedBy: '', editedAt: 0, hasPrevPassword: false, ...extra,
  };
}

let hosts: HostView[] = [
  host('h1', 'Game 01', 'root', '203.0.113.10', 'ubuntu', 'g-game', today(9, 2)),
  host('h2', 'CDN Singapore', 'debian', '203.0.113.24', 'debian', 'g-web', today(8, 55)),
  host('h3', 'Game 02', 'root', '203.0.113.11', 'almalinux', 'g-game', today(8, 12), { expiresAt: expiresIn(12), editedBy: 'banbe@example.com', editedAt: today(7, 48), hasPrevPassword: true }),
  host('h4', 'Web chính', 'root', '203.0.113.40', 'debian', 'g-web', daysAgo(1, 22, 47), { port: 2222 }),
  host('h5', 'Database + Admin', 'admin', '203.0.113.41', 'rocky', 'g-web', daysAgo(2, 9, 30), { auth: 'vault', keyId: 'k1', hasPassword: false }),
  host('h6', 'Game test', 'root', '203.0.113.18', 'centos', 'g-game', daysAgo(5, 16, 5), { auth: 'machine', hasPassword: false }),
  host('h7', 'CDN Hà Nội', 'debian', '203.0.113.31', 'ubuntu', 'g-web', daysAgo(6, 13, 20)),
  host('h8', 'Proxy', 'root', '203.0.113.77', 'alpine', 'g-new', daysAgo(14, 20, 11), { note: 'Gói 1 GB, gia hạn theo năm', expiresAt: '2027-03-20' }),
  host('h10', 'Windows Server', 'Administrator', '203.0.113.50', 'windows', 'g-new', daysAgo(3, 10, 12), { port: 3389, osManual: true }),
  host('h9', 'VPS mới mua', 'root', '203.0.113.199', '', 'g-new', 0),
];

// Two groups shared with me: Đối tác with the Edit role, Kế toán with View.
const inboxGroups: { id: string; name: string; sharedBy: string; canAdd: boolean }[] = [
  { id: 'inbox:i1', name: 'Đối tác', sharedBy: 'doitac@example.com', canAdd: true },
  { id: 'inbox:i2', name: 'Kế toán', sharedBy: 'ketoan@example.com', canAdd: false },
];
const theirs = (id: string, name: string, addr: string, os: string, extra: Partial<HostView> = {}) => {
  const g = id.split(':').slice(0, 2).join(':');
  const edit = inboxGroups.find((x) => x.id === g)!.canAdd;
  return host(id, name, 'deploy', addr, os, g, 0, { readOnly: true, sharedBy: inboxGroups.find((x) => x.id === g)!.sharedBy, canEdit: edit, canDelete: false, ...extra });
};
let inboxHosts: HostView[] = [
  theirs('inbox:i1:a', 'Đối tác API', '203.0.113.120', 'debian', { editedBy: 'doitac@example.com', editedAt: daysAgo(1, 17, 20) }),
  theirs('inbox:i1:b', 'Đối tác Worker', '203.0.113.121', 'ubuntu', { editedBy: 'nhanvien@example.com', editedAt: today(8, 5), hasPrevPassword: true }),
  theirs('inbox:i1:c', 'Staging của tôi', '203.0.113.122', 'debian', { canDelete: true }),
  theirs('inbox:i2:a', 'Kế toán Web', '203.0.113.130', 'ubuntu'),
];
let inbox = screen.startsWith('inbox') || screen === 'add-picker' || screen.startsWith('dialog');

let keys: KeyView[] = [
  { id: 'k1', name: 'Key nhóm Game', type: 'ssh-ed25519', public: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleOnly game', fingerprint: 'SHA256:b7RwX2pLk9TzQ1mNc4VdY8sHf3GjE6uAo5Qm4sLd', usedBy: 2 },
];

let machine: MachineKey = {
  exists: true,
  path: 'C:\\Users\\toi\\.ssh\\id_ed25519',
  type: 'ssh-ed25519',
  comment: 'may-nha',
  public: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyOnlyForDesign0000000000 may-nha',
  sha256: 'SHA256:Kq3vT8mZpL5xRb7nYc2WdF9hJs4GtA6uEo1Vw29xTe',
  md5: '4e:a1:07:9c:d3:5b:28:f6:71:0e:bb:94:c2:3d:88:15',
  encrypted: false,
  createdAt: new Date(2026, 2, 12).getTime(),
};

let known: KnownHostView[] = [
  { id: 'kh1', addr: '203.0.113.10:22', hostName: 'Game 01', type: 'ssh-ed25519', fingerprint: 'SHA256:m2XcV9bN4kLq8WzR1tYp6HsD3fGj7aUe5oIwQx0BvCM', addedAt: new Date(2026, 2, 12).getTime() },
  { id: 'kh2', addr: '203.0.113.11:22', hostName: 'Game 02', type: 'ssh-ed25519', fingerprint: 'SHA256:Zt5RqW8nB1xKe4VmL7yHc2PdS9gJf6uAo3TiXw0NrEk', addedAt: new Date(2026, 2, 12).getTime() },
  { id: 'kh3', addr: '203.0.113.40:2222', hostName: 'Web chính', type: 'ecdsa-sha2-nistp256', fingerprint: 'SHA256:p8LkJh3GfD6sAq1WeRt5YuI9oZx2CvBn7MmQw4EzTyU', addedAt: new Date(2026, 4, 2).getTime() },
  { id: 'kh4', addr: '203.0.113.18:22', hostName: 'Game test', type: 'ssh-rsa', fingerprint: 'SHA256:c4VbNm7LkJ2hGf9DsAq6WeRt1YuIo8PzXc3QwErTy5M', addedAt: new Date(2026, 7, 19).getTime() },
];

const logs: (LogView & { text: string })[] = [
  { id: 'l1', kind: 'session', title: 'Game 01', target: 'root@203.0.113.10:22', start: today(9, 2), end: 0, ok: true, result: 'Đang mở, 14 phút', hasOutput: true, text: 'root@game-01:~# docker compose ps\nbackup   Restarting (1) 8s ago\nroot@game-01:~# docker logs --tail 3 backup\n[INFO]  Bắt đầu sao lưu database\n[ERROR] /backup: No space left on device\nroot@game-01:~# df -h /backup\n/dev/vdb1   20G   20G   0  100%  /backup' },
  { id: 'l2', kind: 'session', title: 'CDN Singapore', target: 'debian@203.0.113.24:22', start: today(8, 55), end: 0, ok: true, result: 'Đang mở, 21 phút', hasOutput: true, text: 'debian@cdn-sg:~$ sudo nginx -t\nnginx: configuration file /etc/nginx/nginx.conf test is successful\ndebian@cdn-sg:~$ sudo systemctl reload nginx' },
  { id: 'l3', kind: 'sync', title: 'Đồng bộ Google Drive', target: '', start: today(8, 40), end: today(8, 40), ok: true, result: 'Đã tải lên 2 thay đổi', hasOutput: false, text: '' },
  { id: 'l4', kind: 'session', title: 'Game 02', target: 'root@203.0.113.11:22', start: today(8, 12), end: today(8, 44), ok: true, result: 'Xong, 32 phút', hasOutput: true, text: 'root@game-02:~# uptime\n 08:12:40 up 41 days,  3:07,  1 user\nroot@game-02:~# exit\nlogout' },
  { id: 'l5', kind: 'session', title: 'Game 02', target: 'root@203.0.113.11:22', start: today(8, 10), end: today(8, 10), ok: false, result: 'Sai mật khẩu', hasOutput: false, text: '' },
  { id: 'l6', kind: 'session', title: 'Web chính', target: 'root@203.0.113.40:2222', start: daysAgo(1, 22, 47), end: daysAgo(1, 23, 52), ok: true, result: 'Xong, 1 giờ 5 phút', hasOutput: true, text: 'root@web:~# tail -f /var/log/nginx/access.log' },
  { id: 'l7', kind: 'share', title: 'Chia sẻ nhóm Game', target: '', start: daysAgo(1, 21, 30), end: 0, ok: true, result: 'Đã cấp quyền xem', hasOutput: false, text: '' },
  { id: 'l8', kind: 'session', title: 'Database + Admin', target: 'admin@203.0.113.41:22', start: daysAgo(2, 9, 28), end: 0, ok: false, result: 'Không kết nối được', hasOutput: false, text: '' },
];

let settings: Settings = {
  fontFamily: 'Cascadia Mono', fontSize: 15, termTheme: '', noSuggest: false, noHighlight: false, noStats: false, copyOnSelect: true, logOutput: true, logKeepDays: 90, remember: true,
  dataPath: '%APPDATA%\\Termipug\\vault.tpv',
};

let sync: SyncState = { state: 'idle', email: 'toi@example.com', lastSync: today(8, 40), message: '' };
let vaultState: 'new' | 'locked' | 'open' = 'open';

// ---------- events ----------

const listeners = new Map<string, Set<(d: unknown) => void>>();
function emit(name: string, data?: unknown) {
  for (const cb of listeners.get(name) ?? []) cb(data);
}
const changed = () => setTimeout(() => emit('hosts:changed'), 0);
function setSync(s: Partial<SyncState>) {
  sync = { ...sync, ...s };
  emit('sync:state', sync);
}

// ---------- sessions ----------

interface Sim {
  sid: string;
  host: HostView;
  prompt: string;
  line: string;
  startedAt: number;
  stage: 'auth' | 'open' | 'lost' | 'closed';
}
const sims = new Map<string, Sim>();
let sidSeq = 0;
const enc = new TextEncoder();
const b64 = (s: string) => {
  const b = enc.encode(s);
  let bin = '';
  for (const x of b) bin += String.fromCharCode(x);
  return btoa(bin);
};
const out = (sid: string, s: string) => emit('session:data', { sid, b64: b64(s.replace(/\n/g, '\r\n')) });
const st = (e: SessionStateEvent) => emit('session:state', e);

const Y = '\x1b[1;33m', C = '\x1b[1;36m', G = '\x1b[32m', R = '\x1b[31m', D = '\x1b[90m', Z = '\x1b[0m';

function banner(s: Sim): string {
  const p = s.prompt;
  if (s.host.name === 'Game 01')
    return `Welcome to Ubuntu 24.04.3 LTS (GNU/Linux 6.8.0-71-generic x86_64)

  System load:  0.42               Processes:             187
  Usage of /:   38.1% of 78.62GB   Users logged in:       0
  Memory usage: 46%                IPv4 address for eth0: ${s.host.addr}

Last login: Wed Dec 16 08:12:33 2026 from 203.0.113.200
${p}docker compose ps
${D}NAMES          STATUS                  PORTS${Z}
game-server    ${G}Up 12 days${Z}              0.0.0.0:7777->7777/tcp
game-login     ${G}Up 12 days${Z}              0.0.0.0:7001->7001/tcp
mariadb        ${G}Up 12 days (healthy)${Z}    127.0.0.1:3306->3306/tcp
backup         ${R}Restarting (1) 8s ago${Z}
${p}docker logs --tail 3 backup
2026-12-16 08:58:02 [INFO]  Bắt đầu sao lưu database
2026-12-16 08:58:02 ${R}[ERROR] /backup: No space left on device${Z}
2026-12-16 08:58:02 [INFO]  Thoát với mã 1
${p}df -h /backup
${D}Filesystem      Size  Used Avail Use% Mounted on${Z}
/dev/vdb1        20G   20G     0 ${R}100%${Z} /backup
${p}`;
  return `Linux ${s.host.name.toLowerCase().replace(/\s+/g, '-')} 6.1.0-28-amd64 x86_64\n\nLast login: Wed Dec 16 08:12:33 2026 from 203.0.113.200\n${p}`;
}

function promptFor(h: HostView) {
  const hn = (h.name || 'vps').toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/[^a-z0-9]+/g, '-');
  const end = h.user === 'root' ? '#' : '$';
  return `${Y}${h.user}@${hn}${Z}:${C}~${Z}${end} `;
}

function openShell(s: Sim) {
  s.stage = 'open';
  s.startedAt = Date.now() - (s.host.name === 'Game 01' && screen === 'term' ? 14 * MIN : 0);
  st({ sid: s.sid, state: 'open', message: '', startedAt: s.startedAt });
  out(s.sid, banner(s));
  setTimeout(() => emit('session:latency', { sid: s.sid, ms: 24 }), 300);
}

function begin(s: Sim) {
  const n = s.host.name;
  // emitted before OpenSession resolves, to exercise the replay buffer
  st({ sid: s.sid, state: 'connecting', message: 'Đang mở kết nối' });
  if (n === 'Database + Admin') {
    setTimeout(() => st({ sid: s.sid, state: 'lost', message: `Không có phản hồi từ ${s.host.addr}:22 sau 15 giây.` }), 900);
    return;
  }
  if (screen === 'conn-wait') {
    setTimeout(() => st({ sid: s.sid, state: 'connecting', message: 'Đang đăng nhập' }), 300);
    return;
  }
  if (n === 'VPS mới mua' || !s.host.id) {
    setTimeout(() => st({ sid: s.sid, state: 'hostkey', message: '', hostKey: { addr: `${s.host.addr}:22`, type: 'ssh-ed25519', fingerprint: 'SHA256:m2XcV9bN4kLq8WzR1tYp6HsD3fGj7aUe5oIwQx0BvCM', oldFingerprint: '', oldAddedAt: 0 } }), 500);
    return;
  }
  if (n === 'Web chính') {
    setTimeout(() => st({ sid: s.sid, state: 'hostkey-changed', message: '', hostKey: { addr: `${s.host.addr}:2222`, type: 'ecdsa-sha2-nistp256', fingerprint: 'SHA256:T7uJk3LmN9bVc5XzQ1wEr8TyU2iOp6AsDf4GhJkL0Zx', oldFingerprint: 'SHA256:p8LkJh3GfD6sAq1WeRt5YuI9oZx2CvBn7MmQw4EzTyU', oldAddedAt: new Date(2026, 4, 2).getTime() } }), 500);
    return;
  }
  if (n === 'Game 02') {
    setTimeout(() => st({ sid: s.sid, state: 'connecting', message: 'Đang đăng nhập' }), 200);
    setTimeout(() => st({ sid: s.sid, state: 'password', message: `VPS từ chối mật khẩu của ${s.host.user}`, canSave: true }), 700);
    return;
  }
  if (n === 'Game test') {
    setTimeout(() => st({ sid: s.sid, state: 'password', message: 'Key của máy này có mật khẩu. Nhập mật khẩu của key để đăng nhập.', canSave: false }), 600);
    return;
  }
  setTimeout(() => st({ sid: s.sid, state: 'connecting', message: 'Đang đăng nhập' }), 200);
  setTimeout(() => openShell(s), 600);
}

function input(s: Sim, text: string) {
  if (s.stage !== 'open') return;
  // drop escape sequences (arrows, bracketed paste markers)
  text = text.replace(/\x1b\[[0-9;]*[A-Za-z~]/g, '');
  for (const ch of text) {
    if (ch === '\r') {
      const cmd = s.line.trim();
      s.line = '';
      if (cmd === 'exit') {
        out(s.sid, '\nlogout\n');
        s.stage = 'closed';
        setTimeout(() => st({ sid: s.sid, state: 'closed', message: '' }), 150);
        return;
      }
      let res = '';
      if (cmd === 'uptime') res = ' 09:16:02 up 41 days,  3:07,  1 user,  load average: 0.42, 0.38, 0.35\n';
      else if (cmd === 'whoami') res = `${s.host.user}\n`;
      else if (cmd === 'date') res = `${new Date().toString()}\n`;
      else if (cmd === 'lost') {
        out(s.sid, '\n');
        s.stage = 'lost';
        setTimeout(() => st({ sid: s.sid, state: 'lost', message: 'Máy bạn đang không có mạng', startedAt: s.startedAt }), 100);
        return;
      } else if (cmd) res = `${cmd.split(' ')[0]}: lệnh mẫu, đây là dữ liệu giả\n`;
      out(s.sid, `\n${res}${s.prompt}`);
    } else if (ch === '\x7f') {
      if (s.line) {
        s.line = [...s.line].slice(0, -1).join('');
        out(s.sid, '\b \b');
      }
    } else if (ch >= ' ' || ch === '\t') {
      s.line += ch;
      out(s.sid, ch);
    }
  }
}

function startSim(h: HostView): string {
  const sid = `s${++sidSeq}`;
  const s: Sim = { sid, host: h, prompt: promptFor(h), line: '', startedAt: 0, stage: 'auth' };
  sims.set(sid, s);
  begin(s);
  if (h.id) h.lastUsed = Date.now();
  return sid;
}

// ---------- the App ----------

function groupViews(): GroupView[] {
  const list = groups.map((g) => {
    const shared = (shares[g.id] ?? []).length > 0;
    const inside = hosts.filter((h) => h.groupIds.includes(g.id));
    return {
      id: g.id,
      name: g.name,
      count: inside.length,
      shared,
      recipients: (shares[g.id] ?? []).map((r) => r.email),
      readOnly: false,
      sharedBy: '',
      canAdd: true,
      unshared: shared ? inside.filter((h) => !sharedHosts[g.id]?.has(h.id)).length : 0,
    };
  });
  const received = inboxGroups.map((g) => ({
    id: g.id, name: g.name, count: inboxHosts.filter((h) => h.groupIds[0] === g.id).length, shared: false, recipients: [],
    readOnly: true, sharedBy: g.sharedBy, canAdd: g.canAdd, unshared: 0,
  }));
  return inbox ? [...list, ...received] : list;
}

/** Files of every VPS; null is a directory. */
const files: Record<string, string | null> = {
  '/': null, '/etc': null, '/etc/nginx': null, '/etc/nginx/conf.d': null, '/etc/nginx/sites-enabled': null, '/root': null,
  '/etc/hosts': '127.0.0.1 localhost\n',
  '/etc/nginx/nginx.conf': 'user www-data;\nworker_processes auto;\n\nevents {\n  worker_connections 1024;\n}\n\nhttp {\n  include mime.types;\n  sendfile on;\n  client_max_body_size 20m;\n\n  server {\n    listen 80;\n    server_name example.com;\n    root /var/www/html;\n  }\n}\n',
  '/etc/nginx/mime.types': 'types {\n  text/html html;\n}\n',
  '/etc/nginx/backup.tar.gz': 'x'.repeat(48213),
  '/etc/nginx/fastcgi_params': 'fastcgi_param QUERY_STRING $query_string;\n',
  '/etc/nginx/sites-enabled/default': 'server {}\n',
};

const app: GoApp = {
  Ready: async () => {},
  Status: async () => ({ state: vaultState, sync, version: '1.1.0-mock', lang: new URLSearchParams(location.search).get('lang') ?? 'vi' }),
  SetLanguage: async () => {},
  CreateVault: async (pw) => {
    await wait(400);
    if (pw.length < 4) return fail('Mật khẩu chính quá ngắn. Hãy dùng ít nhất 8 ký tự.');
    vaultState = 'open';
    hosts = [];
    groups = [];
    return 'K7QF-2MXA-9TRE-WH4C-P3ZD-6VNY';
  },
  Unlock: async (secret) => {
    await wait(400);
    if (secret === 'sai') return fail('Sai mật khẩu chính. Kiểm tra bộ gõ và phím Caps Lock rồi thử lại.');
    vaultState = 'open';
  },
  Lock: async () => {
    vaultState = 'locked';
    settings = { ...settings, remember: false };
  },
  SetRemember: async (on) => {
    settings = { ...settings, remember: on };
  },
  ChangePassword: async (old) => {
    await wait(300);
    if (old === 'sai') return fail('Mật khẩu hiện tại chưa đúng.');
  },
  NewRecoveryCode: async (pw) => {
    await wait(300);
    if (pw === 'sai') return fail('Sai mật khẩu chính.');
    return 'R2DX-8KQM-4TVA-NW7C-Y3PH-6ZFE';
  },
  SaveRecoveryFile: async () => {},

  List: async () => ({ groups: groupViews(), hosts: inbox ? [...hosts, ...inboxHosts] : [...hosts] }),
  SaveHost: async (inp: HostInput) => {
    await wait(200);
    if (!inp.addr) return fail('Thiếu IP hoặc tên miền.');
    const into = inboxGroups.find((g) => inp.groupIds.includes(g.id));
    if (inp.id.startsWith('inbox:') || into) {
      // A host of a group shared with me: everybody in the group sees the change.
      if (into && inp.groupIds.length > 1) return fail('Một host không thể vừa ở nhóm của bạn vừa ở nhóm được chia sẻ.');
      if (inp.auth === 'machine') return fail('Host trong nhóm được chia sẻ không dùng được key của máy này.');
      const prev = inboxHosts.find((h) => h.id === inp.id);
      const v: HostView = {
        ...(prev ?? theirs(`${into!.id}:n${Date.now()}`, '', '', '', { canDelete: true })),
        ...inp,
        id: prev?.id ?? `${into!.id}:n${Date.now()}`,
        groupIds: prev?.groupIds ?? [into!.id],
        name: inp.name || inp.addr,
        note: '',
        expiresAt: '',
        editedBy: '',
        editedAt: Date.now(),
        hasPassword: inp.password === null ? (prev?.hasPassword ?? false) : inp.password !== '',
      };
      inboxHosts = prev ? inboxHosts.map((h) => (h.id === v.id ? v : h)) : [...inboxHosts, v];
      changed();
      return v;
    }
    const prev = hosts.find((h) => h.id === inp.id);
    const v: HostView = {
      ...(prev ?? host('', '', '', '', '', '', 0)),
      ...inp,
      id: inp.id || `h${Date.now()}`,
      name: inp.name || inp.addr,
      hasPassword: inp.password === null ? (prev?.hasPassword ?? false) : inp.password !== '',
      readOnly: false,
      sharedBy: '',
      editedBy: '',
      editedAt: Date.now(),
    };
    hosts = prev ? hosts.map((h) => (h.id === v.id ? v : h)) : [...hosts, v];
    changed();
    return v;
  },
  DeleteHost: async (id) => {
    hosts = hosts.filter((h) => h.id !== id);
    inboxHosts = inboxHosts.filter((h) => h.id !== id);
    changed();
  },
  DuplicateHost: async (id) => {
    const h = hosts.find((x) => x.id === id);
    if (!h) return fail('Không tìm thấy host.');
    const v = { ...h, id: `h${Date.now()}`, name: `${h.name} (bản sao)`, lastUsed: 0, expiresAt: '' };
    hosts = [...hosts, v];
    changed();
    return v;
  },
  RevealPassword: async () => {
    await wait(150);
    return 'matkhaumau';
  },
  RestorePassword: async (id) => {
    await wait(300);
    const fix = (h: HostView) => (h.id === id ? { ...h, hasPrevPassword: false, editedBy: '', editedAt: Date.now() } : h);
    hosts = hosts.map(fix);
    inboxHosts = inboxHosts.map(fix);
    changed();
  },
  ReorderGroups: async () => {},
  ExportHosts: async () => {
    await wait(400);
    return 'termipug-vps-20261217.tpvps';
  },
  PickImport: async () => 'termipug-vps-20261217.tpvps',
  ImportHosts: async (pw) => {
    await wait(400);
    if (pw === 'sai') return fail('Mật khẩu của file không đúng.');
    hosts = [...hosts, host('h20', 'Từ máy khác', 'root', '203.0.113.90', 'debian', '', 0)];
    changed();
    return { added: 1, known: 2, skipped: 0 };
  },
  Commands: async () => [
    { id: 'c1', name: 'Restart game', text: 'cd /root/mu && docker compose restart game-server', confirm: true, scope: 'group', groupId: 'g-game', group: 'Game', shared: true, readOnly: false },
    { id: 'c2', name: 'Xem log game', text: 'docker compose logs -f --tail 100 game-server', confirm: false, scope: 'group', groupId: 'g-game', group: 'Game', shared: true, readOnly: false },
    { id: 'c3', name: 'Ai đang dò mật khẩu', text: 'lastb | head -20', confirm: false, scope: 'all', groupId: '', group: '', shared: false, readOnly: false },
    { id: 'c4', name: 'Ổ đĩa đầy vì đâu', text: 'du -xh / 2>/dev/null | sort -h | tail -20', confirm: false, scope: 'all', groupId: '', group: '', shared: false, readOnly: false },
  ],
  SaveCommand: async () => {},
  DeleteCommand: async () => {},
  WSLDistros: async () => [
    { id: 'wsl:Ubuntu-22.04', name: 'Ubuntu-22.04', os: 'ubuntu' },
    { id: 'wsl:AlmaLinux-9', name: 'AlmaLinux-9', os: 'almalinux' },
  ],
  CommandHistory: async () => [{ cmd: 'docker compose logs -f backup', host: '' }],
  AddCommand: async () => {},
  ClearHistory: async () => {},
  SaveGroup: async (id, name) => {
    if (groups.some((g) => g.name.toLowerCase() === name.toLowerCase() && g.id !== id)) return fail(`Đã có nhóm tên ${name}.`);
    if (id) groups = groups.map((g) => (g.id === id ? { ...g, name } : g));
    else groups = [...groups, { id: `g${Date.now()}`, name }];
    const g = groupViews().find((x) => x.name === name)!;
    changed();
    return g;
  },
  DeleteGroup: async (id) => {
    groups = groups.filter((g) => g.id !== id);
    hosts = hosts.map((h) => ({ ...h, groupIds: h.groupIds.filter((g) => g !== id) }));
    changed();
  },

  MachineKey: async () => machine,
  CreateMachineKey: async (comment) => {
    await wait(300);
    machine = { ...machine, exists: true, comment: comment || 'may-nha', createdAt: Date.now() };
    return machine;
  },
  Keys: async () => keys,
  SaveMachineKeyToVault: async () => {
    const k: KeyView = { id: `k${Date.now()}`, name: `Key máy ${machine.comment}`, type: machine.type, public: machine.public, fingerprint: machine.sha256, usedBy: 0 };
    keys = [...keys, k];
    return k;
  },
  ImportKey: async (name) => {
    await wait(500);
    if (name === 'huy') return { id: '', name: '', type: '', public: '', fingerprint: '', usedBy: 0 };
    const k: KeyView = { id: `k${Date.now()}`, name: name || 'id_ed25519', type: 'ssh-ed25519', public: '', fingerprint: 'SHA256:Qe8Vt2NkL5mRb9XcW3yZa7HdJ4sGf6uPo1Ti0EwRnM', usedBy: 0 };
    keys = [...keys, k];
    return k;
  },
  DeleteKey: async (id) => {
    keys = keys.filter((k) => k.id !== id);
  },
  InstallKey: async (hostID) => {
    await wait(800);
    if (hostID === 'h5') return fail('Không vào được Database + Admin để cài key: VPS từ chối đăng nhập.');
  },

  KnownHosts: async () => known,
  DeleteKnownHost: async (id) => {
    known = known.filter((k) => k.id !== id);
  },

  OpenRDP: async () => {},
  OpenSession: async (hostID) => {
    const h = hosts.find((x) => x.id === hostID) ?? inboxHosts.find((x) => x.id === hostID);
    if (!h) return fail('Không tìm thấy host.');
    const sid = startSim(h);
    await wait(60);
    return sid;
  },
  OpenQuick: async (target) => {
    const m = /^([^@]+)@(.+?)(?::(\d+))?$/.exec(target);
    if (!m) return fail('Địa chỉ chưa đúng dạng user@ip.');
    const sid = startSim(host('', m[2], m[1], m[2], '', '', 0));
    await wait(60);
    return sid;
  },
  Reconnect: async (sid) => {
    const s = sims.get(sid);
    if (!s) return fail('Phiên đã đóng.');
    s.stage = 'auth';
    st({ sid, state: 'connecting', message: 'Đang kết nối lại', startedAt: s.startedAt });
    setTimeout(() => {
      s.stage = 'open';
      st({ sid, state: 'open', message: '', startedAt: Date.now() });
      out(sid, `\nĐã kết nối lại.\n${s.prompt}`);
    }, 900);
  },
  AutoReconnect: async () => {},
  CheckHosts: async (ids) => {
    await Promise.all(ids.map(async (id, i) => { await new Promise((r) => setTimeout(r, 150 + i * 90)); emit('host:check', { id, ok: i % 4 !== 2, ms: 20 + i * 7, message: 'Máy chủ không phản hồi trong thời gian chờ.' }); }));
  },
  SessionInput: async (sid, data) => {
    const s = sims.get(sid);
    if (!s) return;
    const bin = atob(data);
    const bytes = Uint8Array.from(bin, (c) => c.charCodeAt(0));
    input(s, new TextDecoder().decode(bytes));
  },
  SessionResize: async () => {},
  SessionAck: async () => {},
  CloseSession: async (sid) => {
    sims.delete(sid);
  },
  AnswerHostKey: async (sid, trust) => {
    const s = sims.get(sid);
    if (!s) return;
    if (!trust) {
      sims.delete(sid);
      return;
    }
    st({ sid, state: 'connecting', message: 'Đang đăng nhập' });
    setTimeout(() => openShell(s), 500);
  },
  AnswerPassword: async (sid, pw, _save, ok) => {
    const s = sims.get(sid);
    if (!s || !ok) return;
    await wait(300);
    if (pw === 'sai') {
      st({ sid, state: 'password', message: `VPS vẫn từ chối mật khẩu của ${s.host.user}`, canSave: true });
      return;
    }
    st({ sid, state: 'connecting', message: 'Đang đăng nhập' });
    setTimeout(() => openShell(s), 400);
  },
  SessionStats: async (sid) => {
    await wait(60);
    const s = sims.get(sid);
    if (!s || s.stage !== 'open' || params.get('stats') === 'none') return { ok: false, cpu: -1, cores: 0, load1: 0, memUsed: 0, memTotal: 0, swapUsed: 0, swapTotal: 0, disks: [] };
    return simStats(s);
  },
  Tunnels: async (sid) => tunnelsOf(sid).map((x) => ({ ...x })),
  SaveTunnel: async (sid, inp) => {
    const list = tunnelsOf(sid);
    if (!inp.localPort) return fail('Cổng trên máy này phải là số từ 1 đến 65535.');
    if (!inp.port) return fail('Cổng trên VPS phải là số từ 1 đến 65535.');
    if (list.some((x) => x.localPort === inp.localPort && x.id !== inp.id)) return fail(`VPS này đã có tunnel dùng cổng ${inp.localPort}. Hãy chọn cổng khác.`);
    let v = list.find((x) => x.id === inp.id);
    if (!v) list.push((v = { id: `tn${Date.now()}`, localPort: 0, host: '', port: 0, running: false, message: '' }));
    Object.assign(v, { localPort: inp.localPort, host: inp.host || '127.0.0.1', port: inp.port });
    return { ...v };
  },
  DeleteTunnel: async (sid, id) => void tunnelSims.set(sid, tunnelsOf(sid).filter((x) => x.id !== id)),
  StartTunnel: async (sid, id) => {
    const v = tunnelsOf(sid).find((x) => x.id === id);
    if (!v) return;
    if (v.localPort === 3306) return fail('Cổng 3306 trên máy này đang bận. Hãy sửa tunnel sang cổng khác, ví dụ 3307.');
    v.running = true;
    emit('tunnel:state', { ...v, sid });
    // Only MySQL runs on this VPS.
    if (v.port !== 3306) setTimeout(() => emit('tunnel:state', { ...Object.assign(v, { message: 'Trên VPS không có dịch vụ nào trả lời ở địa chỉ này. Kiểm tra dịch vụ đã chạy chưa và cổng có đúng không.' }), sid }), 400);
  },
  StopTunnel: async (sid, id) => {
    const v = tunnelsOf(sid).find((x) => x.id === id);
    if (v) emit('tunnel:state', { ...Object.assign(v, { running: false, message: '' }), sid });
  },
  SaveQuickHost: async (sid, name) => {
    const s = sims.get(sid);
    if (!s) return fail('Phiên đã đóng.');
    const v: HostView = { ...s.host, id: `h${Date.now()}`, name: name || s.host.addr, lastUsed: Date.now() };
    hosts = [...hosts, v];
    changed();
    return v;
  },

  PrepareUpload: async (sid, paths) => {
    await wait(300);
    const names = paths.map(baseName);
    if (names.includes('khoa.sys')) return fail('Không có quyền đọc khoa.sys trên máy này.');
    const host = sims.get(sid)?.host.user ?? 'root';
    return {
      dir: host === 'root' ? '/root/mu' : `/home/${host}`,
      guessed: names.some((n) => n.startsWith('doan')),
      writable: !names.some((n) => n.startsWith('cam')),
      files: names.length,
      bytes: names.length * 24_500_000,
      existing: names.filter((n) => n.startsWith('trung')),
    };
  },
  StartUpload: async (sid, paths) => {
    const id = `u${Date.now()}`;
    void simUpload(id, sid, paths.map(baseName));
    return id;
  },
  CancelUpload: async (id) => void cancelled.add(id),

  ListFiles: async (_sid, dir) => {
    await wait(150);
    const d = !dir || dir === '~' ? '/etc/nginx' : dir.replace(/(.)\/+$/, '$1');
    if (files[d] !== null) return fail(`Không có ${d} trên VPS.`);
    const pre = d === '/' ? '/' : `${d}/`;
    const entries = Object.entries(files)
      .filter(([p]) => p !== '/' && p.startsWith(pre) && !p.slice(pre.length).includes('/'))
      .map(([p, text]): RemoteEntry => ({
        name: p.slice(pre.length), kind: text === null ? 'dir' : 'file', link: p.includes('sites-enabled/'), size: text?.length ?? 0,
        mod: daysAgo(3, 9, 12), mode: text === null ? 'drwxr-xr-x' : '-rw-r--r--', perm: text === null ? 0o755 : 0o644, odd: false,
      }))
      .sort((a, b) => a.kind.localeCompare(b.kind) || a.name.localeCompare(b.name));
    return { dir: d, entries, more: 0 };
  },
  ReadFile: async (_sid, path) => {
    await wait(150);
    if (path.endsWith('.gz')) return fail('Đây không phải file chữ UTF-8 nên không sửa trong app được. Hãy tải về để xem.');
    return { text: files[path] ?? '', crlf: false, stamp: 's' };
  },
  SaveFile: async (_sid, path, text, _crlf, stamp) => {
    await wait(250);
    if (path.endsWith('mime.types') && stamp) return { stamp: '', changed: true };
    files[path] = text;
    return { stamp: 's', changed: false };
  },
  MakeDir: async (_sid, dir, name) => void (files[`${dir}/${name}`] = null),
  RenameFile: async (_sid, path, name) => {
    const to = path.replace(/[^/]*$/, name);
    if (to in files) return fail(`Ở đây đã có ${name}. Hãy chọn tên khác.`);
    files[to] = files[path];
    delete files[path];
  },
  DeleteFiles: async (_sid, paths) => paths.forEach((p) => delete files[p]),
  ChangeMode: async (_sid, _paths, perm) => (perm === 0 ? fail('User đang đăng nhập không có quyền với /etc/nginx.') : undefined),
  Extract: async (_sid, path, here) => {
    await wait(900);
    if (here) return '';
    files[path.replace('.tar.gz', '')] = null;
    return baseName(path).replace(/.*\//, '').replace('.tar.gz', '');
  },
  PrepareUploadTo: async (sid, paths, dir) => ({ ...(await app.PrepareUpload(sid, paths)), dir, guessed: false }),
  Download: async (sid, [path]) => {
    const id = `d${Date.now()}`;
    void (async () => {
      for (let i = 0; i <= 20; i++) {
        if (cancelled.has(id)) return emit('download:state', { id, sid, name: baseName(path), done: i, total: 20, files: 3, filesDone: 1, state: 'cancelled', message: '' });
        emit('download:state', { id, sid, name: baseName(path), done: i, total: 20, files: 3, filesDone: Math.floor(i / 7), state: 'running', message: '' });
        await wait(250);
      }
      emit('download:state', { id, sid, name: baseName(path), done: 20, total: 20, files: 3, filesDone: 3, state: 'done', message: '' });
    })();
    return id;
  },
  DownloadZip: async (sid, [path]) => {
    const id = `z${Date.now()}`;
    void (async () => {
      const e = { id, sid, total: 0, message: '' };
      emit('download:state', { ...e, name: `${baseName(path)}.zip`, done: 0, files: 0, filesDone: 0, state: 'running', message: 'VPS đang nén' });
      for (let i = 1; i <= 20; i++) {
        await wait(250);
        if (cancelled.has(id)) return emit('download:state', { ...e, name: 'x.zip', done: i, files: i * 40, filesDone: i * 40, state: 'cancelled' });
        emit('download:state', { ...e, name: `file-${i}.log`, done: i * 3_100_000, files: i * 40, filesDone: i * 40, state: 'running' });
      }
      emit('download:state', { ...e, name: `${path.replace(/.*\//, '')}.zip`, done: 62_000_000, files: 800, filesDone: 800, state: 'done' });
    })();
    return id;
  },
  CancelDownload: async (id) => void cancelled.add(id),
  PickUpload: async (folder) => (folder ? ['C:\\du-lieu'] : ['C:\\server.cfg', 'C:\\start.sh']),

  Logs: async () => logs.map(({ text: _t, ...l }) => l),
  ReadLog: async (id) => logs.find((l) => l.id === id)?.text ?? '',
  ExportLog: async () => {},
  GetSettings: async () => settings,
  SaveSettings: async (s) => {
    settings = { ...s };
  },
  OpenDataFolder: async () => {},
  ExportBackup: async () => {},

  GoogleLogin: async () => {
    await wait(1200);
    if (params.get('google') === 'none') return fail('Bản Termipug này chưa được cấu hình Google. Xem docs/google-setup.md để tạo OAuth client rồi build lại.');
    setSync({ state: 'idle', email: 'toi@example.com', lastSync: Date.now() });
  },
  GoogleLogout: async () => setSync({ state: 'off', email: '', lastSync: 0, message: '' }),
  GoogleRestore: async () => {
    await wait(1200);
    if (params.get('google') === 'none') return fail('Bản Termipug này chưa được cấu hình Google. Xem docs/google-setup.md để tạo OAuth client rồi build lại.');
    vaultState = 'locked';
    return { found: true, email: 'toi@example.com' };
  },
  CancelGoogle: async () => {},
  SyncNow: async () => {
    setSync({ state: 'syncing' });
    await wait(900);
    setSync({ state: 'idle', lastSync: Date.now() });
  },
  LinkForeign: async (pw) => {
    await wait(500);
    if (pw === 'sai') return fail('Sai mật khẩu chính của danh sách trên Drive.');
    setSync({ state: 'idle', lastSync: Date.now(), message: '' });
  },
  ShareInfo: async (gid) => info(gid),
  ShareGroup: async (gid, email, hostIds, canEdit) => {
    await wait(400);
    if (email.startsWith('loi')) return fail(`Google Drive không chia sẻ được cho ${email}. Kiểm tra lại địa chỉ.`);
    if (!(shares[gid] ?? []).length) sharedHosts[gid] = new Set(hostIds);
    (shares[gid] ??= []).push({ email, addedAt: Date.now(), canEdit });
    shareCode[gid] ??= 'TPUG1-4hT8wQ2nXk7RbM5cVd9LsZ3yPf6GjA1eUo';
    changed();
    return info(gid);
  },
  SetRecipientRole: async (gid, email, canEdit) => {
    await wait(350);
    if (screen === 'share-fail') return fail('Không đổi được quyền trên Google Drive. Kiểm tra mạng rồi thử lại.');
    shares[gid] = (shares[gid] ?? []).map((r) => (r.email === email ? { ...r, canEdit } : r));
    return info(gid);
  },
  SetSharedHosts: async (gid, hostIds) => {
    await wait(450);
    if (screen === 'share-fail') return fail('Không ghi được lên Google Drive. Kiểm tra mạng rồi thử lại.');
    sharedHosts[gid] = new Set(hostIds);
    changed();
    return info(gid);
  },
  Unshare: async (gid, email) => {
    await wait(300);
    shares[gid] = email ? (shares[gid] ?? []).filter((r) => r.email !== email) : [];
    shareCode[gid] = shares[gid].length ? 'TPUG1-Nw3Rk8TqZ5mXb2Lc7VyD4sHf9GjE6uAp1Q' : '';
    changed();
    return info(gid);
  },
  JoinShare: async (code) => {
    await wait(1200);
    if (!code.startsWith('TPUG1-')) return fail('Mã chia sẻ không đúng. Mã bắt đầu bằng TPUG1-.');
    inbox = true;
    changed();
  },
  ImportShareFile: async (code) => {
    await wait(600);
    if (!code.startsWith('TPUG1-')) return fail('Mã chia sẻ không đúng. Mã bắt đầu bằng TPUG1-.');
    inbox = true;
    changed();
  },
  LeaveShare: async () => {
    inbox = false;
    changed();
  },
};

function info(gid: string): ShareInfo {
  const g = groups.find((x) => x.id === gid);
  const shared = (shares[gid] ?? []).length > 0;
  return {
    groupId: gid,
    name: g?.name ?? '',
    code: shareCode[gid] ?? '',
    hosts: hosts
      .filter((h) => h.groupIds.includes(gid))
      .map((h) => ({ id: h.id, name: h.name, addr: h.addr, shared: shared && !!sharedHosts[gid]?.has(h.id), blocked: h.auth === 'machine', addedBy: addedBy[h.id] ?? '' })),
    recipients: shares[gid] ?? [],
    blockedHosts: hosts.filter((h) => h.groupIds.includes(gid) && h.auth === 'machine').map((h) => ({ id: h.id, name: h.name })),
  };
}

// ---------- uploads ----------

const tunnelSims = new Map<string, TunnelView[]>();
function tunnelsOf(sid: string): TunnelView[] {
  let list = tunnelSims.get(sid);
  if (!list) {
    const v = (id: string, localPort: number, port: number) => ({ id, localPort, host: '127.0.0.1', port, running: false, message: '' });
    list = sims.get(sid)?.host.name === 'Game 01' && screen !== 'tunnel-new' ? [v('tn1', 13306, 3306), v('tn2', 16379, 6379), v('tn3', 3306, 3306)] : [];
    tunnelSims.set(sid, list);
  }
  return list;
}

const baseName = (p: string) => p.slice(p.lastIndexOf('\\') + 1);
const cancelled = new Set<string>();

// Numbers that move a little. Game 01 has a full /backup, CDN Singapore a busy CPU.
const statsCalls = new Map<string, number>();
function simStats(s: Sim) {
  const n = (statsCalls.get(s.sid) ?? 0) + 1;
  statsCalls.set(s.sid, n);
  const GB = 1024 ** 3;
  const wave = (base: number, amp: number) => base + amp * Math.sin(Date.now() / 7000) + (Math.random() - 0.5) * amp;
  const p = s.host.name === 'Game 01'
    ? { cpu: wave(14, 6), cores: 4, mem: 8 * GB, memPct: wave(46, 2), swap: 2 * GB, swapUsed: 0.25 * GB, disks: [{ mount: '/', used: 30 * GB, total: 78.6 * GB }, { mount: '/backup', used: 19.6 * GB, total: 19.6 * GB }, { mount: '/boot/efi', used: 0.006 * GB, total: 0.1 * GB }] }
    : s.host.name === 'CDN Singapore'
      ? { cpu: wave(87, 3), cores: 2, mem: 2 * GB, memPct: wave(71, 1), swap: 0, swapUsed: 0, disks: [{ mount: '/', used: 20.6 * GB, total: 39.4 * GB }] }
      : { cpu: wave(6, 3), cores: 1, mem: 1 * GB, memPct: wave(35, 1), swap: 0, swapUsed: 0, disks: [{ mount: '/', used: 5.2 * GB, total: 24.5 * GB }] };
  return {
    ok: true,
    cpu: n === 1 ? -1 : Math.round(Math.min(Math.max(p.cpu, 0), 100) * 10) / 10,
    cores: p.cores,
    load1: Math.round((p.cpu / 100) * p.cores * 100) / 100,
    memUsed: Math.round((p.mem * p.memPct) / 100),
    memTotal: p.mem,
    swapUsed: p.swapUsed,
    swapTotal: p.swap,
    disks: p.disks.map((d) => ({ mount: d.mount, used: Math.round(d.used), total: Math.round(d.total) })),
  };
}

async function simUpload(id: string, sid: string, names: string[]) {
  const size = 24_500_000;
  const total = size * names.length;
  const e = { id, sid, total, files: names.length, message: '' };
  for (let done = 0; done < total; done += 490_000) {
    if (cancelled.has(id)) return emit('upload:state', { ...e, name: '', done, filesDone: 0, state: 'cancelled' });
    const i = Math.floor(done / size);
    if (names[i].startsWith('loi')) return emit('upload:state', { ...e, name: '', done, filesDone: i, state: 'error', message: 'VPS đã hết dung lượng đĩa.' });
    emit('upload:state', { ...e, name: names[i], done, filesDone: i, state: 'running' });
    await wait(100);
  }
  emit('upload:state', { ...e, name: '', done: total, filesDone: names.length, state: 'done' });
}

/** Drops made-up files on the terminal in front. */
export function mockDrop(names: string[], type = 'drop') {
  const dt = new DataTransfer();
  for (const n of names) dt.items.add(new File(['x'], n));
  const el = [...document.querySelectorAll('[data-drop]')].find((x) => x.clientHeight > 0);
  el?.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, dataTransfer: dt }));
}

const runtime: WailsRuntime = {
  EventsOnMultiple(name, cb) {
    const set = listeners.get(name) ?? new Set();
    set.add(cb as (d: unknown) => void);
    listeners.set(name, set);
    return () => set.delete(cb as (d: unknown) => void);
  },
  WindowMinimise() {},
  WindowToggleMaximise() {},
  Quit() {},
  ClipboardGetText: async () => (navigator.clipboard ? navigator.clipboard.readText().catch(() => '') : ''),
  ClipboardSetText: async (t) => {
    await navigator.clipboard?.writeText(t).catch(() => {});
    return true;
  },
  OnFileDrop(cb) {
    window.addEventListener('drop', (e) => {
      const paths = [...(e.dataTransfer?.files ?? [])].map((f) => `C:\\Users\\toi\\${f.name}`);
      setTimeout(() => cb(e.x, e.y, paths), 0);
    });
  },
};

// ---------- scenarios ----------

// Status before start() reads it.
if (screen.startsWith('start')) {
  vaultState = 'new';
  sync = { state: 'off', email: '', lastSync: 0, message: '' };
}
if (screen.startsWith('unlock')) vaultState = 'locked';
if (screen === 'empty') {
  hosts = [];
  groups = [];
  machine = { ...machine, exists: false };
  sync = { state: 'off', email: '', lastSync: 0, message: '' };
}
if (screen === 'expiry') {
  // every state of the reminder: overdue, today, urgent, soon, far
  const exp: Record<string, number> = { h1: 3, h2: -1, h4: 0, h6: 6, h7: 25 };
  hosts = hosts.map((h) => (h.id in exp ? { ...h, expiresAt: expiresIn(exp[h.id]) } : h));
}
if (screen.startsWith('share') || screen === 'unshared' || screen === 'add-unshared') {
  // Game: 10 VPS, 8 ticked, one blocked (Game test logs in with this computer's key), one added by a recipient.
  const more = ['Game 03', 'Game 04', 'Game 05', 'Game 06', 'Game 07', 'Game 08', 'Game sự kiện'];
  more.forEach((n, i) => hosts.push(host(`hg${i}`, n, 'root', `203.0.113.${50 + i}`, i % 2 ? 'debian' : 'ubuntu', 'g-game', daysAgo(i + 1, 10, 15))));
  addedBy.hg6 = 'banbe@example.com';
  sharedHosts['g-game'] = new Set(['h1', 'h3', 'hg0', 'hg1', 'hg2', 'hg3', 'hg5', 'hg6']);
}
if (screen.startsWith('share-60')) {
  groups.push({ id: 'g-farm', name: 'Cụm máy' });
  for (let i = 1; i <= 60; i++) hosts.push(host(`f${i}`, `Node ${String(i).padStart(2, '0')}`, 'root', `203.0.113.${100 + i}`, 'ubuntu', 'g-farm', 0, i === 7 ? { auth: 'machine', hasPassword: false } : {}));
  shares['g-farm'] = [{ email: 'banbe@example.com', addedAt: daysAgo(4, 9, 0), canEdit: true }];
  shareCode['g-farm'] = 'TPUG1-Fm4Kx8QwT2nLb7RcV5yZd3HsJ9gE1uAo6P';
  sharedHosts['g-farm'] = new Set(hosts.filter((h) => h.groupIds[0] === 'g-farm' && h.id !== 'f7' && Number(h.id.slice(1)) <= 50).map((h) => h.id));
  addedBy.f12 = 'banbe@example.com';
}
if (screen === 'keys-none') machine = { ...machine, exists: false };
if (screen === 'offline' || screen === 'conn-lost') sync = { ...sync, state: 'offline' };
if (screen === 'settings-foreign') sync = { ...sync, state: 'foreign' };
if (screen === 'settings-off' || screen === 'join-off') sync = { state: 'off', email: '', lastSync: 0, message: '' };

export function createMockBackend(): Backend {
  return { app, runtime, mock: true };
}

const tick = () => new Promise((r) => setTimeout(r, 50));
/** text is the Vietnamese label; it is looked up in the current language (&lang=en). */
async function clickText(text: string) {
  const label = t(text);
  for (let i = 0; i < 40; i++) {
    const el = [...document.querySelectorAll<HTMLElement>('button')].find((b) => b.textContent?.trim().startsWith(label));
    if (el) {
      el.click();
      return el;
    }
    await tick();
  }
}
async function typeInto(sel: string, value: string) {
  for (let i = 0; i < 40; i++) {
    const el = document.querySelector<HTMLInputElement>(sel);
    if (el) {
      el.value = value;
      el.dispatchEvent(new Event('input', { bubbles: true }));
      return;
    }
    await tick();
  }
}

/** Puts the UI into the state named by ?screen=. Called by App after start(). */
export async function applyScenario() {
  const s = await import('./state.svelte');
  const { app: st, openPanel, go, openHost } = s;
  const byName = (n: string) => st.hosts.find((h) => h.name === n)!;
  const bgTabs = async () => {
    await openHost(byName('Game 01'));
    await openHost(byName('CDN Singapore'));
    st.active = 'hosts';
  };
  switch (screen) {
    case 'startpass':
      await clickText('Tạo danh sách mới');
      break;
    case 'startcode':
      await clickText('Tạo danh sách mới');
      await typeInto('#p1', 'matkhaumau123');
      await typeInto('#p2', 'matkhaumau123');
      await clickText('Tiếp tục');
      break;
    case 'unlock-google':
      st.restoreEmail = 'toi@example.com';
      break;
    case 'main':
    case 'offline':
      await bgTabs();
      break;
    case 'group':
      await bgTabs();
      st.group = 'g-game';
      break;
    case 'inbox':
      st.group = 'inbox:i1';
      break;
    case 'inbox-view':
      st.group = 'inbox:i2';
      break;
    case 'inbox-menu':
    case 'inbox-delete': {
      st.group = 'inbox:i1';
      await wait(150);
      const name = 'Staging của tôi';
      (document.querySelector(`button[aria-label="${t('Sửa hoặc xóa {0}', name)}"]`) as HTMLButtonElement | null)?.click();
      if (screen === 'inbox-delete') await clickText('Xóa khỏi nhóm');
      break;
    }
    case 'inbox-edit':
      st.group = 'inbox:i1';
      openPanel({ kind: 'edit', id: 'inbox:i1:b' });
      break;
    case 'inbox-add':
      st.group = 'inbox:i1';
      openPanel({ kind: 'add' });
      break;
    case 'add-picker':
      openPanel({ kind: 'add' });
      await wait(150);
      (document.getElementById('hg') as HTMLButtonElement | null)?.click();
      break;
    case 'edit-prev':
      openPanel({ kind: 'edit', id: 'h3' });
      break;
    case 'dialog-own':
    case 'dialog-edit':
    case 'dialog-view': {
      await wait(150);
      const name = screen === 'dialog-own' ? 'Game' : screen === 'dialog-edit' ? 'Đối tác' : 'Kế toán';
      (document.querySelector(`button[aria-label="${t('Tùy chọn nhóm {0}', name)}"]`) as HTMLButtonElement | null)?.click();
      break;
    }
    case 'unshared':
      st.group = 'g-game';
      break;
    case 'add-unshared':
      st.group = 'g-game';
      openPanel({ kind: 'add' });
      await typeInto('#hi', '203.0.113.60');
      await clickText('Lưu');
      break;
    case 'share-new':
      st.group = 'g-web';
      openPanel({ kind: 'share', groupId: 'g-web' });
      break;
    case 'share-queue':
    case 'share-queue-sent':
    case 'share-queue-close': {
      st.group = 'g-game';
      openPanel({ kind: 'share', groupId: 'g-game' });
      await wait(500);
      await typeInto('#sm', 'anh@example.com, loi.chinh.ta@example.com; chi@example.com ');
      // the second one goes in as Edit
      document.querySelector<HTMLButtonElement>('.queue li:nth-child(2) .seg button:last-child')?.click();
      if (screen === 'share-queue') {
        await typeInto('#sm', 'banbe@example.com');
        document.querySelector<HTMLInputElement>('#sm')?.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
      } else if (screen === 'share-queue-sent') {
        document.querySelector<HTMLButtonElement>('.add .btn.primary')?.click();
      } else {
        document.querySelector<HTMLButtonElement>(`.panel-head button[aria-label="${t('Đóng')}"]`)?.click();
      }
      break;
    }
    case 'share-60':
    case 'share-60-list':
      st.group = 'g-farm';
      openPanel({ kind: 'share', groupId: 'g-farm' });
      if (screen === 'share-60-list') {
        await wait(500);
        document.querySelector('.panel')?.scrollTo(0, 9999);
        document.querySelector('.vlist')?.scrollTo(0, 260);
      }
      break;
    case 'share-list':
      st.group = 'g-game';
      openPanel({ kind: 'share', groupId: 'g-game' });
      await wait(500);
      document.querySelector('.panel')?.scrollTo(0, 9999);
      document.querySelector('.vlist')?.scrollTo(0, 9999);
      break;
    case 'share-fail':
    case 'share-busy':
      st.group = 'g-game';
      openPanel({ kind: 'share', groupId: 'g-game' });
      await wait(700);
      // tick Game 07, then (busy) two more quick ticks
      for (const n of screen === 'share-busy' ? ['Game 07', 'Game 05', 'Game 03'] : ['Game 07']) {
        const box = [...document.querySelectorAll<HTMLLabelElement>('.vlist label')].find((l) => l.textContent?.includes(n))?.querySelector('input');
        box?.click();
      }
      if (screen === 'share-fail') {
        await wait(100);
        const roleBtn = document.querySelector<HTMLButtonElement>('.people li:nth-child(2) .seg button:last-child');
        roleBtn?.click();
      }
      break;
    case 'search':
      st.query = 'game';
      break;
    case 'quick':
      st.query = 'root@203.0.113.50';
      break;
    case 'menu':
      await bgTabs();
      (document.querySelector('.more button') as HTMLButtonElement | null)?.click();
      break;
    case 'add':
      await bgTabs();
      openPanel({ kind: 'add' });
      break;
    case 'expiry':
      await bgTabs();
      break;
    case 'edit-rdp':
      openPanel({ kind: 'edit', id: 'h10' });
      break;
    case 'edit':
      await bgTabs();
      openPanel({ kind: 'edit', id: 'h3' });
      break;
    case 'share':
      await bgTabs();
      st.group = 'g-game';
      openPanel({ kind: 'share', groupId: 'g-game' });
      break;
    case 'join':
    case 'join-off':
      await bgTabs();
      openPanel({ kind: 'join' });
      break;
    case 'keys':
    case 'keys-none':
      await bgTabs();
      go('keys');
      break;
    case 'known':
      await bgTabs();
      go('known');
      break;
    case 'logs':
      await bgTabs();
      go('logs');
      break;
    case 'settings':
    case 'settings-foreign':
    case 'settings-off':
      await bgTabs();
      go('settings');
      break;
    case 'term':
      await openHost(byName('Game 01'));
      await openHost(byName('CDN Singapore'));
      st.active = st.tabs[0].key;
      break;
    case 'files':
    case 'files-edit':
      await openHost(byName('Game 01'));
      await wait(1200);
      await clickText('File');
      await wait(500);
      if (screen === 'files-edit') (document.querySelector('.files [title^="nginx.conf"]') as HTMLElement | null)?.click();
      break;
    case 'upload-over':
    case 'upload':
    case 'upload-done':
    case 'upload-ask':
    case 'upload-guess':
    case 'upload-denied':
    case 'upload-error':
      await openHost(byName('Game 01'));
      await wait(1200);
      if (screen === 'upload-over') setInterval(() => mockDrop(['server.cfg'], 'dragover'), 200);
      else if (screen === 'upload') mockDrop(['server.cfg', 'ban-do.zip', 'start.sh']);
      else if (screen === 'upload-done') mockDrop(['s']);
      else if (screen === 'upload-ask') mockDrop(['trung-server.cfg', 'trung-data', 'start.sh']);
      else if (screen === 'upload-guess') mockDrop(['doan.zip']);
      else if (screen === 'upload-denied') mockDrop(['cam.zip']);
      else mockDrop(['loi.zip']);
      break;
    case 'tunnel':
    case 'tunnel-new':
      await openHost(byName('Game 01'));
      await wait(1200);
      await clickText('Tunnel');
      await wait(200);
      if (screen === 'tunnel-new') await clickText('MySQL');
      else for (const p of [13306, 16379, 3306]) document.querySelector<HTMLButtonElement>(`button[aria-label="${t('Bật tunnel {0}', p)}"]`)?.click();
      break;
    case 'conn-wait':
      await openHost(byName('CDN Singapore'));
      break;
    case 'conn-first':
      await openHost(byName('VPS mới mua'));
      break;
    case 'conn-changed':
      await openHost(byName('Web chính'));
      break;
    case 'conn-auth':
      await openHost(byName('Game 02'));
      break;
    case 'conn-pass':
      await openHost(byName('Game test'));
      break;
    case 'conn-fail':
      await openHost(byName('Database + Admin'));
      break;
    case 'conn-lost': {
      await openHost(byName('Game 01'));
      await wait(900);
      const t = st.tabs[0];
      out(t.sid, 'du -sh /backup/* | sort -h | tail -3\n2.1G    /backup/2026-12-13\n2.2G    /backup/2026-12-14\n2.2G    /backup/2026-12-15\n' + promptFor(byName('Game 01')));
      const sim = sims.get(t.sid)!;
      sim.stage = 'lost';
      st0(t.sid, sim.startedAt);
      break;
    }
  }
}

function st0(sid: string, startedAt: number) {
  st({ sid, state: 'lost', message: 'Máy bạn đang không có mạng', startedAt });
}
