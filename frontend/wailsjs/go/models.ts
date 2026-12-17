export namespace gdrive {
	
	export class State {
	    state: string;
	    email: string;
	    lastSync: number;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new State(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.state = source["state"];
	        this.email = source["email"];
	        this.lastSync = source["lastSync"];
	        this.message = source["message"];
	    }
	}

}

export namespace main {
	
	export class BlockedHost {
	    id: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new BlockedHost(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	    }
	}
	export class CommandInput {
	    id: string;
	    name: string;
	    text: string;
	    confirm: boolean;
	    scope: string;
	    groupId: string;
	    hostId: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.text = source["text"];
	        this.confirm = source["confirm"];
	        this.scope = source["scope"];
	        this.groupId = source["groupId"];
	        this.hostId = source["hostId"];
	    }
	}
	export class CommandView {
	    id: string;
	    name: string;
	    text: string;
	    confirm: boolean;
	    scope: string;
	    groupId: string;
	    group: string;
	    shared: boolean;
	    readOnly: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CommandView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.text = source["text"];
	        this.confirm = source["confirm"];
	        this.scope = source["scope"];
	        this.groupId = source["groupId"];
	        this.group = source["group"];
	        this.shared = source["shared"];
	        this.readOnly = source["readOnly"];
	    }
	}
	export class ExportInput {
	    ids: string[];
	    password: string;
	    logins: boolean;
	    notes: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ExportInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ids = source["ids"];
	        this.password = source["password"];
	        this.logins = source["logins"];
	        this.notes = source["notes"];
	    }
	}
	export class GroupView {
	    id: string;
	    name: string;
	    count: number;
	    shared: boolean;
	    recipients: string[];
	    readOnly: boolean;
	    sharedBy: string;
	    canAdd: boolean;
	    unshared: number;
	
	    static createFrom(source: any = {}) {
	        return new GroupView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.count = source["count"];
	        this.shared = source["shared"];
	        this.recipients = source["recipients"];
	        this.readOnly = source["readOnly"];
	        this.sharedBy = source["sharedBy"];
	        this.canAdd = source["canAdd"];
	        this.unshared = source["unshared"];
	    }
	}
	export class HistoryEntry {
	    cmd: string;
	    host: string;
	
	    static createFrom(source: any = {}) {
	        return new HistoryEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cmd = source["cmd"];
	        this.host = source["host"];
	    }
	}
	export class HostInput {
	    id: string;
	    name: string;
	    addr: string;
	    port: number;
	    user: string;
	    groupIds: string[];
	    auth: string;
	    keyId: string;
	    password?: string;
	    os: string;
	    osManual: boolean;
	    note: string;
	    legacyAlgos: boolean;
	    expiresAt: string;
	
	    static createFrom(source: any = {}) {
	        return new HostInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.addr = source["addr"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.groupIds = source["groupIds"];
	        this.auth = source["auth"];
	        this.keyId = source["keyId"];
	        this.password = source["password"];
	        this.os = source["os"];
	        this.osManual = source["osManual"];
	        this.note = source["note"];
	        this.legacyAlgos = source["legacyAlgos"];
	        this.expiresAt = source["expiresAt"];
	    }
	}
	export class HostView {
	    id: string;
	    name: string;
	    addr: string;
	    port: number;
	    user: string;
	    groupIds: string[];
	    auth: string;
	    keyId: string;
	    os: string;
	    osManual: boolean;
	    note: string;
	    legacyAlgos: boolean;
	    expiresAt: string;
	    lastUsed: number;
	    hasPassword: boolean;
	    readOnly: boolean;
	    sharedBy: string;
	    canEdit: boolean;
	    canDelete: boolean;
	    editedBy: string;
	    editedAt: number;
	    hasPrevPassword: boolean;
	
	    static createFrom(source: any = {}) {
	        return new HostView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.addr = source["addr"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.groupIds = source["groupIds"];
	        this.auth = source["auth"];
	        this.keyId = source["keyId"];
	        this.os = source["os"];
	        this.osManual = source["osManual"];
	        this.note = source["note"];
	        this.legacyAlgos = source["legacyAlgos"];
	        this.expiresAt = source["expiresAt"];
	        this.lastUsed = source["lastUsed"];
	        this.hasPassword = source["hasPassword"];
	        this.readOnly = source["readOnly"];
	        this.sharedBy = source["sharedBy"];
	        this.canEdit = source["canEdit"];
	        this.canDelete = source["canDelete"];
	        this.editedBy = source["editedBy"];
	        this.editedAt = source["editedAt"];
	        this.hasPrevPassword = source["hasPrevPassword"];
	    }
	}
	export class HostList {
	    groups: GroupView[];
	    hosts: HostView[];
	
	    static createFrom(source: any = {}) {
	        return new HostList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.groups = this.convertValues(source["groups"], GroupView);
	        this.hosts = this.convertValues(source["hosts"], HostView);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class ImportResult {
	    added: number;
	    known: number;
	    skipped: number;
	
	    static createFrom(source: any = {}) {
	        return new ImportResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.added = source["added"];
	        this.known = source["known"];
	        this.skipped = source["skipped"];
	    }
	}
	export class KeyView {
	    id: string;
	    name: string;
	    type: string;
	    public: string;
	    fingerprint: string;
	    usedBy: number;
	
	    static createFrom(source: any = {}) {
	        return new KeyView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.type = source["type"];
	        this.public = source["public"];
	        this.fingerprint = source["fingerprint"];
	        this.usedBy = source["usedBy"];
	    }
	}
	export class KnownHostView {
	    id: string;
	    addr: string;
	    hostName: string;
	    type: string;
	    fingerprint: string;
	    addedAt: number;
	
	    static createFrom(source: any = {}) {
	        return new KnownHostView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.addr = source["addr"];
	        this.hostName = source["hostName"];
	        this.type = source["type"];
	        this.fingerprint = source["fingerprint"];
	        this.addedAt = source["addedAt"];
	    }
	}
	export class LogView {
	    id: string;
	    kind: string;
	    title: string;
	    target: string;
	    start: number;
	    end: number;
	    ok: boolean;
	    result: string;
	    hasOutput: boolean;
	
	    static createFrom(source: any = {}) {
	        return new LogView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.title = source["title"];
	        this.target = source["target"];
	        this.start = source["start"];
	        this.end = source["end"];
	        this.ok = source["ok"];
	        this.result = source["result"];
	        this.hasOutput = source["hasOutput"];
	    }
	}
	export class MachineKey {
	    exists: boolean;
	    path: string;
	    type: string;
	    comment: string;
	    public: string;
	    sha256: string;
	    md5: string;
	    encrypted: boolean;
	    createdAt: number;
	
	    static createFrom(source: any = {}) {
	        return new MachineKey(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.exists = source["exists"];
	        this.path = source["path"];
	        this.type = source["type"];
	        this.comment = source["comment"];
	        this.public = source["public"];
	        this.sha256 = source["sha256"];
	        this.md5 = source["md5"];
	        this.encrypted = source["encrypted"];
	        this.createdAt = source["createdAt"];
	    }
	}
	export class RecipientView {
	    email: string;
	    addedAt: number;
	    canEdit: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RecipientView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.email = source["email"];
	        this.addedAt = source["addedAt"];
	        this.canEdit = source["canEdit"];
	    }
	}
	export class Restore {
	    found: boolean;
	    email: string;
	
	    static createFrom(source: any = {}) {
	        return new Restore(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.found = source["found"];
	        this.email = source["email"];
	    }
	}
	export class SavedFile {
	    stamp: string;
	    changed: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SavedFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stamp = source["stamp"];
	        this.changed = source["changed"];
	    }
	}
	export class Settings {
	    fontFamily: string;
	    fontSize: number;
	    termTheme: string;
	    noSuggest: boolean;
	    noHighlight: boolean;
	    noStats: boolean;
	    copyOnSelect: boolean;
	    logOutput: boolean;
	    logKeepDays: number;
	    remember: boolean;
	    dataPath: string;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fontFamily = source["fontFamily"];
	        this.fontSize = source["fontSize"];
	        this.termTheme = source["termTheme"];
	        this.noSuggest = source["noSuggest"];
	        this.noHighlight = source["noHighlight"];
	        this.noStats = source["noStats"];
	        this.copyOnSelect = source["copyOnSelect"];
	        this.logOutput = source["logOutput"];
	        this.logKeepDays = source["logKeepDays"];
	        this.remember = source["remember"];
	        this.dataPath = source["dataPath"];
	    }
	}
	export class ShareHost {
	    id: string;
	    name: string;
	    addr: string;
	    shared: boolean;
	    blocked: boolean;
	    addedBy: string;
	
	    static createFrom(source: any = {}) {
	        return new ShareHost(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.addr = source["addr"];
	        this.shared = source["shared"];
	        this.blocked = source["blocked"];
	        this.addedBy = source["addedBy"];
	    }
	}
	export class ShareInfo {
	    groupId: string;
	    name: string;
	    code: string;
	    hosts: ShareHost[];
	    recipients: RecipientView[];
	    blockedHosts: BlockedHost[];
	
	    static createFrom(source: any = {}) {
	        return new ShareInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.groupId = source["groupId"];
	        this.name = source["name"];
	        this.code = source["code"];
	        this.hosts = this.convertValues(source["hosts"], ShareHost);
	        this.recipients = this.convertValues(source["recipients"], RecipientView);
	        this.blockedHosts = this.convertValues(source["blockedHosts"], BlockedHost);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Status {
	    state: string;
	    sync: gdrive.State;
	    google: boolean;
	    version: string;
	    lang: string;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.state = source["state"];
	        this.sync = this.convertValues(source["sync"], gdrive.State);
	        this.google = source["google"];
	        this.version = source["version"];
	        this.lang = source["lang"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TunnelInput {
	    id: string;
	    localPort: number;
	    host: string;
	    port: number;
	
	    static createFrom(source: any = {}) {
	        return new TunnelInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.localPort = source["localPort"];
	        this.host = source["host"];
	        this.port = source["port"];
	    }
	}
	export class TunnelView {
	    id: string;
	    localPort: number;
	    host: string;
	    port: number;
	    running: boolean;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new TunnelView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.localPort = source["localPort"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.running = source["running"];
	        this.message = source["message"];
	    }
	}
	export class UploadPlan {
	    dir: string;
	    guessed: boolean;
	    writable: boolean;
	    files: number;
	    bytes: number;
	    existing: string[];
	
	    static createFrom(source: any = {}) {
	        return new UploadPlan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dir = source["dir"];
	        this.guessed = source["guessed"];
	        this.writable = source["writable"];
	        this.files = source["files"];
	        this.bytes = source["bytes"];
	        this.existing = source["existing"];
	    }
	}
	export class VpsDisk {
	    mount: string;
	    used: number;
	    total: number;
	
	    static createFrom(source: any = {}) {
	        return new VpsDisk(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mount = source["mount"];
	        this.used = source["used"];
	        this.total = source["total"];
	    }
	}
	export class VpsStats {
	    ok: boolean;
	    cpu: number;
	    cores: number;
	    load1: number;
	    memUsed: number;
	    memTotal: number;
	    swapUsed: number;
	    swapTotal: number;
	    disks: VpsDisk[];
	
	    static createFrom(source: any = {}) {
	        return new VpsStats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.cpu = source["cpu"];
	        this.cores = source["cores"];
	        this.load1 = source["load1"];
	        this.memUsed = source["memUsed"];
	        this.memTotal = source["memTotal"];
	        this.swapUsed = source["swapUsed"];
	        this.swapTotal = source["swapTotal"];
	        this.disks = this.convertValues(source["disks"], VpsDisk);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class WSLDistro {
	    id: string;
	    name: string;
	    os: string;
	
	    static createFrom(source: any = {}) {
	        return new WSLDistro(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.os = source["os"];
	    }
	}

}

export namespace remote {
	
	export class Entry {
	    name: string;
	    kind: string;
	    link: boolean;
	    size: number;
	    mod: number;
	    mode: string;
	    perm: number;
	    odd: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.link = source["link"];
	        this.size = source["size"];
	        this.mod = source["mod"];
	        this.mode = source["mode"];
	        this.perm = source["perm"];
	        this.odd = source["odd"];
	    }
	}
	export class Listing {
	    dir: string;
	    entries: Entry[];
	    more: number;
	
	    static createFrom(source: any = {}) {
	        return new Listing(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dir = source["dir"];
	        this.entries = this.convertValues(source["entries"], Entry);
	        this.more = source["more"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Text {
	    text: string;
	    crlf: boolean;
	    stamp: string;
	
	    static createFrom(source: any = {}) {
	        return new Text(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.text = source["text"];
	        this.crlf = source["crlf"];
	        this.stamp = source["stamp"];
	    }
	}

}

