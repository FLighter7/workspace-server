// The JSON the server's API answers with: internal/web/web.go and api.go.

/** GET /api/status: what the Server section shows. */
export interface Status {
	name: string;
	serverId: string;
	mdnsName: string;
	mdnsRunning: boolean;
	/** The UDP port is open; false: devices cannot connect. */
	listening: boolean;
	addresses: string[];
	udpPort: number;
	httpPort: number;
	program: string;
	/**
	 * The server's folder, WSSData, with everything of it; "" while none is open,
	 * and then the page asks for one and most fields are empty.
	 */
	dataDir: string;
	/** While no folder is open: the one that opens by itself once it can, and why it does not. */
	wanted?: { path: string; reason: string };
	/** While no folder is open: the folder to offer first. */
	suggested: string;
	/** Bytes still free on the folder's volume; null when the system does not say. */
	dataFree: number | null;
	/** The computer's own server: autostart and the program file belong to it. */
	mainServer: boolean;
	autostart: Autostart;
	/** Why the last reset or change of the folder failed; "" when none did. */
	lastError: string;
	/** A subordinate while linked to an upstream server, else a main. */
	role: Role;
	/** The family's term: it goes up by one every time a subordinate becomes the main. */
	term: number;
	/** The server can show the system's window to choose a folder in, on this computer. */
	folderPicker: boolean;
}

/** Whether the computer starts the server at login, and what it starts then. */
export interface Autostart {
	/**
	 * Why this server never starts at login: a development build, a folder named in
	 * the command (-dir), or an unsupported system; "" when it can.
	 */
	unavailable: '' | 'development' | 'named' | 'system';
	on: boolean;
	/** The program file that starts, and the folder it opens; "" while off. */
	program: string;
	folder: string;
	/** What starts is not this program file with the open folder. */
	other: boolean;
	/** Why the system's entry cannot be read. */
	error: string;
}

export type Role = 'main' | 'subordinate';

/**
 * Where a deletion of an app or a device reaches: every server of the family
 * ("family"), or only this one ("here"), which a subordinate alone offers.
 */
export type Scope = 'family' | 'here';

/** PUT /api/config: the fields to change. */
export interface ConfigChange {
	name?: string;
	udpPort?: number;
	httpPort?: number;
}

/**
 * What a folder holds: the open server, nothing of a server, the apps' data
 * without a server, or a server; or it cannot be used.
 */
export type DataDirVerdict = 'same' | 'empty' | 'data' | 'server' | 'unavailable';

/** What to do with a folder: open its server, make a new one there, or move the open one there. */
export type FolderAction = 'open' | 'new' | 'move';

/** An app's data in a server's folder: the bytes of its files. */
export interface AppData {
	id: string;
	size: number;
}

/** GET /api/data-dir: what the folder path holds. */
export interface DataDirCheck {
	path: string;
	/** The WSSData folder a server has there. */
	folder: string;
	verdict: DataDirVerdict;
	message: string;
	/** The apps' data in the current folder. */
	current: AppData[];
	/** The apps' data already in path. */
	target: AppData[];
	/** The server in path; null unless the verdict is "server". copy: it is a copy of the open one. */
	server: { name: string; devices: number; copy: boolean } | null;
}

/** PUT /api/data-dir: whether the server restarts with the folder, and the port of its page then. */
export interface DataDirChange {
	restarting: boolean;
	httpPort: number;
}

/** GET /api/apps: a served app and the state of its data. */
export interface AppInfo {
	id: string;
	name: string;
	/** The most bytes the app's files may take together. */
	quota: number;
	/** The app's files. */
	files: number;
	/** Bytes of the app's files, against its quota. */
	size: number;
	/** The last write; null when there was none. */
	modified: string | null;
	devices: number;
	/** The app's folder, which POST /api/apps/{id}/open opens; "" while there is none (nothing written yet). */
	folder: string;
	/**
	 * The other server of each divergence that waits for a device's choice: on
	 * a main, each subordinate whose copy diverged; on a subordinate, its main.
	 */
	diverged: Divergence[];
	/** On a subordinate, why the app's sync with the main keeps failing: "quota". */
	failing?: string;
}

/** The other server of a divergence, and since when (RFC 3339). */
export interface Divergence {
	serverId: string;
	name: string;
	since: string;
}

/** POST /api/apps; a missing quota is the default. */
export interface NewApp {
	id: string;
	name?: string;
	quota?: number;
}

/** GET /api/devices: one paired device. */
export interface DeviceInfo {
	id: string;
	/** "" for a server-kind device. */
	app: string;
	/** "server": a server linked to this one, its subordinate. */
	kind?: 'server';
	/** What the user calls a server, or else what it announced; a device of an app's own. */
	name: string;
	/** The machine a device of an app is paired on (MachineInfo); absent for a server. */
	machine?: string;
	pairedAt: string;
	/** When a server of the family last saw it. */
	lastSeen: string;
	/** Connected to a server of the family now. */
	connected: boolean;
	/** The other servers it is connected through, while it is not connected to this one. */
	via?: string[];
	/** What a server-kind device announced; absent until it has. */
	server?: LinkedServer;
}

/**
 * GET /api/machines: a physical device of the user's, a phone or a laptop,
 * which devices of apps are paired on. The user says which pairings share
 * one: when the code is issued, or later by moving a pairing.
 */
export interface MachineInfo {
	id: string;
	name: string;
}

/** How devices reach a server linked to this one, as it announced it. */
export interface LinkedServer {
	serverId: string;
	name: string;
	port: number;
	hosts: string[];
}

/** POST /api/pairing. */
export interface Pairing {
	code: string;
	expiresAt: string;
	/** A data: URL of a PNG. */
	qr: string;
}

/** GET /api/pairing/refusals: a pairing refused for an app the server does not serve. */
export interface Refusal {
	app: string;
	device: string;
	at: string;
}

/** GET /api/upstream: the link to an upstream server (internal/upstream, Status). */
export interface UpstreamStatus {
	linked: boolean;
	/** The main's. */
	serverId?: string;
	name?: string;
	hosts?: string[];
	/** The main's UDP port. */
	port?: number;
	linkedAt?: string;
	connected: boolean;
	/** The link stopped until the server starts again; reason says why. */
	halted: boolean;
	reason?: string;
	lastError?: string;
	/** The last time a document moved between the two servers. */
	lastSync?: string;
	/** The apps synced now. */
	apps: string[];
	/** The apps the write guard stopped until they are resumed or the server starts again. */
	stopped?: string[];
	/** The apps whose files diverged from the main's and wait for a device's choice. */
	diverged?: string[];
	/** Per app, why its sync with the main keeps failing: "quota". */
	failing?: Record<string, string>;
	/** The main's devices this server admits. */
	devices?: number;
	/** The servers linked to this one: a main with any does not link. */
	subordinates: number;
	/** The family's term as this server knows it. */
	term: number;
	/** On a main that took the role over: the servers it waits for to follow it. */
	waiting?: { serverId: string; name: string }[];
	/** This server is becoming the main now. */
	promoting?: boolean;
}

/** POST /api/upstream/promote. */
export interface Promoted {
	/** The former main follows this server already; false after a forced switch. */
	followed: boolean;
}

/** POST /api/upstream/hand-over. */
export interface HandedOver {
	/** This server follows the new main already. */
	done: boolean;
}

/** DELETE /api/upstream. */
export interface Unlinked {
	/** The main no longer knows this server: it was told, or had removed it already. */
	forgotten: boolean;
}
