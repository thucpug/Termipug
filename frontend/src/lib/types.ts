// Types shared with the Go side. See docs/architecture.md, "Giao diện gọi Go".
// Ids are opaque strings (received ones look like inbox:<inboxId>:<hostId>).

import type { HistoryEntry } from './suggest';

export type VaultState = 'new' | 'locked' | 'open';
export type SyncKind = 'off' | 'idle' | 'syncing' | 'offline' | 'error' | 'foreign';

export interface SyncState {
  state: SyncKind;
  email: string;
  lastSync: number;
  message: string;
}

export interface Status {
  state: VaultState;
  sync: SyncState;
  version: string;
  lang: string;
}

export type AuthKind = 'password' | 'machine' | 'vault';

export interface HostView {
  id: string;
  name: string;
  addr: string;
  port: number;
  user: string;
  /** Empty = in no group. */
  groupIds: string[];
  auth: AuthKind;
  keyId: string;
  os: string;
  osManual: boolean;
  note: string;
  legacyAlgos: boolean;
  /** Rental end, "YYYY-MM-DD"; empty = unknown. */
  expiresAt: string;
  lastUsed: number;
  hasPassword: boolean;
  /** Received from somebody else (no own groups, note or renewal date). */
  readOnly: boolean;
  sharedBy: string;
  /** Can be changed: own hosts, and received ones with the Edit role. */
  canEdit: boolean;
  /** Can be deleted: own hosts, and received ones this user added. */
  canDelete: boolean;
  /** Email of somebody else who changed it last; empty when it was this user. */
  editedBy: string;
  /** Milliseconds. */
  editedAt: number;
  /** Somebody else changed the password and the one before can be restored. */
  hasPrevPassword: boolean;
}

export interface HostCheck {
  id: string;
  ok: boolean;
  ms: number;
  message: string;
}

/** The last check of a host, as shown on its card. */
export interface HostCheckState {
  state: 'wait' | 'up' | 'down';
  ms: number;
  message: string;
  at: number;
}

export type CommandScope = 'host' | 'group' | 'all';

export interface CommandView {
  id: string;
  name: string;
  text: string;
  confirm: boolean;
  scope: CommandScope;
  groupId: string;
  group: string;
  shared: boolean;
  readOnly: boolean;
}

export interface CommandInput {
  id: string;
  name: string;
  text: string;
  confirm: boolean;
  scope: CommandScope;
  groupId: string;
  hostId: string;
}

/** A Linux on this computer. */
export interface WSLDistro {
  id: string;
  name: string;
  os: string;
}

export interface HostInput {
  id: string;
  name: string;
  addr: string;
  port: number;
  user: string;
  /** Empty = in no group. */
  groupIds: string[];
  auth: AuthKind;
  keyId: string;
  /** null keeps the saved password. */
  password: string | null;
  os: string;
  osManual: boolean;
  note: string;
  legacyAlgos: boolean;
  /** "YYYY-MM-DD" or empty. */
  expiresAt: string;
}

export interface GroupView {
  id: string;
  name: string;
  count: number;
  shared: boolean;
  recipients: string[];
  /** Received: cannot be renamed, deleted or shared. */
  readOnly: boolean;
  sharedBy: string;
  /** Hosts can be added: own groups, and received ones with the Edit role. */
  canAdd: boolean;
  /** Hosts of a shared group that the recipients do not see yet. */
  unshared: number;
}

export interface HostList {
  groups: GroupView[];
  hosts: HostView[];
}

export interface MachineKey {
  exists: boolean;
  path: string;
  type: string;
  comment: string;
  public: string;
  sha256: string;
  md5: string;
  encrypted: boolean;
  createdAt: number;
}

export interface KeyView {
  id: string;
  name: string;
  type: string;
  public: string;
  fingerprint: string;
  usedBy: number;
}

export interface KnownHostView {
  id: string;
  addr: string;
  hostName: string;
  type: string;
  fingerprint: string;
  addedAt: number;
}

export type LogKind = 'session' | 'sync' | 'share' | 'vault';

export interface LogView {
  id: string;
  kind: LogKind;
  title: string;
  target: string;
  start: number;
  end: number;
  ok: boolean;
  result: string;
  hasOutput: boolean;
}

export interface Settings {
  fontFamily: string;
  fontSize: number;
  termTheme: string;
  noSuggest: boolean;
  noHighlight: boolean;
  /** Hides CPU, RAM and disk use of the VPS in the terminal footer. */
  noStats: boolean;
  copyOnSelect: boolean;
  logOutput: boolean;
  logKeepDays: number;
  remember: boolean;
  dataPath: string;
}

export interface Restore {
  found: boolean;
  email: string;
}

/** A host of a group, as the share panel lists it. */
export interface ShareHost {
  id: string;
  name: string;
  addr: string;
  /** Ticked: the recipients see it. */
  shared: boolean;
  /** Logs in with the owner's personal key, so it cannot be shared. */
  blocked: boolean;
  /** Email of the recipient who added it; empty when the owner did. */
  addedBy: string;
}

export interface ShareRecipient {
  email: string;
  addedAt: number;
  /** Edit role: may add hosts and change them; otherwise view only. */
  canEdit: boolean;
}

export interface ShareInfo {
  groupId: string;
  name: string;
  code: string;
  hosts: ShareHost[];
  recipients: ShareRecipient[];
  blockedHosts: { id: string; name: string }[];
}

export type SessionStateKind =
  | 'connecting'
  | 'hostkey'
  | 'hostkey-changed'
  | 'password'
  | 'open'
  | 'closed'
  | 'lost';

export interface HostKeyInfo {
  addr: string;
  type: string;
  fingerprint: string;
  oldFingerprint: string;
  oldAddedAt: number;
}

export interface SessionStateEvent {
  sid: string;
  state: SessionStateKind;
  message: string;
  hostKey?: HostKeyInfo;
  startedAt?: number;
  canSave?: boolean;
  retry?: boolean;
}

export interface SessionDataEvent {
  sid: string;
  b64: string;
}

export interface SessionLatencyEvent {
  sid: string;
  ms: number;
}

/** Where dropped files would go. Guessed: the shell may be in another directory. */
export interface UploadPlan {
  dir: string;
  guessed: boolean;
  writable: boolean;
  files: number;
  bytes: number;
  existing: string[];
}

export interface UploadEvent {
  id: string;
  sid: string;
  name: string;
  done: number;
  total: number;
  files: number;
  filesDone: number;
  state: 'running' | 'done' | 'error' | 'cancelled';
  message: string;
}

/** Something in a directory of the VPS. kind is that of what a link points to. */
export interface RemoteEntry {
  name: string;
  kind: 'dir' | 'file' | 'other';
  link: boolean;
  size: number;
  mod: number;
  mode: string;
  /** The permissions as a number. */
  perm: number;
  /** Not UTF-8, so it can only be shown. */
  odd: boolean;
}

export interface RemoteList {
  dir: string;
  entries: RemoteEntry[];
  /** How many were left out. */
  more: number;
}

export interface RemoteText {
  text: string;
  crlf: boolean;
  stamp: string;
}

export interface SavedFile {
  stamp: string;
  /** Somebody else wrote the file meanwhile: nothing was saved. */
  changed: boolean;
}

export interface TunnelInput {
  /** Empty for a new one. */
  id: string;
  localPort: number;
  /** As the VPS sees it; empty for the VPS itself. */
  host: string;
  port: number;
}

/** A port of this computer that leads to host:port as seen from the VPS. */
export interface TunnelView {
  id: string;
  localPort: number;
  host: string;
  port: number;
  /** In this tab. */
  running: boolean;
  /** Why it does not get through; empty when it does. */
  message: string;
}

export interface TunnelEvent extends TunnelView {
  sid: string;
}

/** CPU, memory and disks of a connected VPS. ok false: it cannot tell, stop asking. */
export interface VpsStats {
  ok: boolean;
  /** Percent; -1 until two readings are there. */
  cpu: number;
  cores: number;
  load1: number;
  memUsed: number;
  memTotal: number;
  swapUsed: number;
  swapTotal: number;
  /** "/" first, then the fullest. */
  disks: VpsDisk[];
}

export interface VpsDisk {
  mount: string;
  used: number;
  total: number;
}

/** Every method the Go App object exposes to the frontend. */
export interface GoApp {
  Ready(): Promise<void>;
  Status(): Promise<Status>;
  SetLanguage(lang: string): Promise<void>;
  CreateVault(password: string, remember: boolean): Promise<string>;
  Unlock(secret: string, recovery: boolean, remember: boolean): Promise<void>;
  Lock(): Promise<void>;
  SetRemember(on: boolean): Promise<void>;
  ChangePassword(oldPassword: string, newPassword: string): Promise<void>;
  NewRecoveryCode(password: string): Promise<string>;
  SaveRecoveryFile(code: string): Promise<void>;

  List(): Promise<HostList>;
  SaveHost(input: HostInput): Promise<HostView>;
  DeleteHost(id: string): Promise<void>;
  DuplicateHost(id: string): Promise<HostView>;
  RevealPassword(id: string): Promise<string>;
  SaveGroup(id: string, name: string): Promise<GroupView>;
  ReorderGroups(ids: string[]): Promise<void>;
  /** Asks where to save; the name of the file, empty when that was cancelled. */
  ExportHosts(input: { ids: string[]; password: string; logins: boolean; notes: boolean }): Promise<string>;
  /** Asks for a file of ExportHosts; its name, empty when that was cancelled. */
  PickImport(): Promise<string>;
  /** Adds the hosts of the file picked last. */
  ImportHosts(password: string): Promise<{ added: number; known: number; skipped: number }>;
  DeleteGroup(id: string): Promise<void>;

  MachineKey(): Promise<MachineKey>;
  CreateMachineKey(comment: string, passphrase: string): Promise<MachineKey>;
  Keys(): Promise<KeyView[]>;
  SaveMachineKeyToVault(passphrase: string): Promise<KeyView>;
  ImportKey(name: string, passphrase: string): Promise<KeyView>;
  DeleteKey(id: string): Promise<void>;
  InstallKey(hostID: string, keyID: string): Promise<void>;

  KnownHosts(): Promise<KnownHostView[]>;
  DeleteKnownHost(id: string): Promise<void>;

  /** Opens the Remote Desktop window of Windows, or brings the open one forward. */
  OpenRDP(hostID: string): Promise<void>;
  OpenSession(hostID: string, cols: number, rows: number): Promise<string>;
  OpenQuick(target: string, cols: number, rows: number): Promise<string>;
  Reconnect(sid: string, cols: number, rows: number): Promise<void>;
  /** Answers arrive as host:check events. */
  CheckHosts(ids: string[]): Promise<void>;
  AutoReconnect(sid: string): Promise<void>;
  SessionInput(sid: string, b64: string): Promise<void>;
  SessionResize(sid: string, cols: number, rows: number): Promise<void>;
  SessionAck(sid: string, n: number): Promise<void>;
  CloseSession(sid: string): Promise<void>;
  AnswerHostKey(sid: string, trust: boolean): Promise<void>;
  AnswerPassword(sid: string, password: string, save: boolean, ok: boolean): Promise<void>;
  SaveQuickHost(sid: string, name: string): Promise<HostView>;
  SessionStats(sid: string): Promise<VpsStats>;

  Tunnels(sid: string): Promise<TunnelView[]>;
  SaveTunnel(sid: string, input: TunnelInput): Promise<TunnelView>;
  DeleteTunnel(sid: string, id: string): Promise<void>;
  StartTunnel(sid: string, id: string): Promise<void>;
  StopTunnel(sid: string, id: string): Promise<void>;

  PrepareUpload(sid: string, paths: string[]): Promise<UploadPlan>;
  StartUpload(sid: string, paths: string[], dir: string, overwrite: boolean): Promise<string>;
  CancelUpload(id: string): Promise<void>;

  /** An empty dir is where the shell is, or the home directory. */
  ListFiles(sid: string, dir: string): Promise<RemoteList>;
  ReadFile(sid: string, path: string): Promise<RemoteText>;
  /** An empty stamp overwrites whatever is there. */
  SaveFile(sid: string, path: string, text: string, crlf: boolean, stamp: string): Promise<SavedFile>;
  MakeDir(sid: string, dir: string, name: string): Promise<void>;
  RenameFile(sid: string, path: string, name: string): Promise<void>;
  DeleteFiles(sid: string, paths: string[]): Promise<void>;
  /** deep: also everything inside. */
  ChangeMode(sid: string, paths: string[], perm: number, deep: boolean): Promise<void>;
  /** Unpacks next to the archive: into a new folder, whose name is returned, or right there. */
  Extract(sid: string, path: string, here: boolean): Promise<string>;
  PrepareUploadTo(sid: string, paths: string[], dir: string): Promise<UploadPlan>;
  /** Asks where to save; empty when that was cancelled. Goes on as download:state events. */
  Download(sid: string, paths: string[]): Promise<string>;
  /** Like Download, into one zip file. Its total stays 0: nobody knows it before. Several paths have to be in one directory. */
  DownloadZip(sid: string, paths: string[]): Promise<string>;
  CancelDownload(id: string): Promise<void>;
  /** Asks for files, or for one folder; empty when that was cancelled. */
  PickUpload(folder: boolean): Promise<string[]>;

  Logs(): Promise<LogView[]>;
  ReadLog(id: string): Promise<string>;
  ExportLog(id: string): Promise<void>;
  GetSettings(): Promise<Settings>;
  Commands(hostId: string): Promise<CommandView[]>;
  SaveCommand(c: CommandInput): Promise<void>;
  DeleteCommand(id: string): Promise<void>;
  WSLDistros(): Promise<WSLDistro[]>;
  CommandHistory(): Promise<HistoryEntry[]>;
  AddCommand(hostId: string, cmd: string): Promise<void>;
  ClearHistory(): Promise<void>;
  SaveSettings(s: Settings): Promise<void>;
  OpenDataFolder(): Promise<void>;
  ExportBackup(): Promise<void>;

  GoogleLogin(): Promise<void>;
  GoogleLogout(): Promise<void>;
  GoogleRestore(): Promise<Restore>;
  CancelGoogle(): Promise<void>;
  SyncNow(): Promise<void>;
  LinkForeign(password: string): Promise<void>;
  ShareInfo(groupID: string): Promise<ShareInfo>;
  /** hostIDs: the hosts to share; ignored once the group is shared. */
  ShareGroup(groupID: string, email: string, hostIDs: string[], canEdit: boolean): Promise<ShareInfo>;
  SetRecipientRole(groupID: string, email: string, canEdit: boolean): Promise<ShareInfo>;
  SetSharedHosts(groupID: string, hostIDs: string[]): Promise<ShareInfo>;
  RestorePassword(hostID: string): Promise<void>;
  Unshare(groupID: string, email: string): Promise<ShareInfo>;
  JoinShare(code: string): Promise<void>;
  ImportShareFile(code: string): Promise<void>;
  LeaveShare(groupID: string): Promise<void>;
}

/** The part of window.runtime that Termipug uses. */
export interface WailsRuntime {
  EventsOnMultiple(name: string, cb: (...data: unknown[]) => void, max: number): () => void;
  WindowMinimise(): void;
  WindowToggleMaximise(): void;
  Quit(): void;
  ClipboardGetText(): Promise<string>;
  ClipboardSetText(text: string): Promise<boolean>;
  OnFileDrop(cb: (x: number, y: number, paths: string[]) => void, useDropTarget: boolean): void;
}

export interface EventMap {
  'session:data': SessionDataEvent;
  'session:state': SessionStateEvent;
  'session:latency': SessionLatencyEvent;
  'host:check': HostCheck;
  'upload:state': UploadEvent;
  'download:state': UploadEvent;
  'tunnel:state': TunnelEvent;
  'hosts:changed': undefined;
  'sync:state': SyncState;
}

/** What a backend (real Go or the browser mock) provides. */
export interface Backend {
  app: GoApp;
  runtime: WailsRuntime;
  mock: boolean;
}
