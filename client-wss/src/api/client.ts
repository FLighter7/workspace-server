import type {
	AppInfo,
	Autostart,
	ConfigChange,
	DataDirChange,
	DataDirCheck,
	DataDirVerdict,
	DeviceInfo,
	FolderAction,
	HandedOver,
	MachineInfo,
	NewApp,
	Pairing,
	Promoted,
	Refusal,
	Scope,
	Status,
	Unlinked,
	UpstreamStatus,
} from './types';

/**
 * An error of the API: the server's code ("invalid", "exists", …), or
 * "network". reason: why the upstream server refused, when code is "upstream".
 */
export class ApiError extends Error {
	constructor(
		readonly code: string,
		message: string,
		readonly reason = '',
	) {
		super(message);
		this.name = 'ApiError';
	}
}

/** The header every request carries: the server's guard refuses a write without it. */
export const MARKER_HEADER = 'X-Workspace-Server';

let outdated = (): void => {};

/**
 * Sets what happens when the server is no longer the one this page came from:
 * it has no folder open any more, or its page is on another port.
 */
export function onOutdated(run: () => void): void {
	outdated = run;
}

/**
 * Sends a request to the page's API. 201 and 204 resolve to null; any other
 * success to the parsed JSON. A failure rejects with ApiError: the server's
 * code and English message, or "network" when the server cannot be reached,
 * or "aborted" when signal gave the request up.
 */
export async function request<T>(
	method: string,
	path: string,
	body?: unknown,
	signal?: AbortSignal,
): Promise<T> {
	const headers: Record<string, string> = { [MARKER_HEADER]: '1' };
	const init: RequestInit = { method, headers, cache: 'no-store', signal, redirect: 'manual' };
	if (body !== undefined) {
		headers['Content-Type'] = 'application/json';
		init.body = JSON.stringify(body);
	}

	let response: Response;
	try {
		response = await fetch(path, init);
	} catch {
		throw new ApiError(signal?.aborted ? 'aborted' : 'network', '');
	}

	if (response.type === 'opaqueredirect') {
		// Only the page's port of a moment ago answers with a redirect, for a while.
		outdated();
		throw new ApiError('network', '');
	}
	if (response.status === 201 || response.status === 204) return null as T;

	let data: unknown = null;
	try {
		data = await response.json();
	} catch {
		// Not JSON.
	}

	if (!response.ok) {
		const error = (data ?? {}) as { error?: unknown; message?: unknown; reason?: unknown };
		if (error.error === 'noFolder') outdated();
		throw new ApiError(
			typeof error.error === 'string' && error.error ? error.error : 'internal',
			typeof error.message === 'string' && error.message ? error.message : response.statusText,
			typeof error.reason === 'string' ? error.reason : '',
		);
	}

	return data as T;
}

const app = (id: string): string => `/api/apps/${encodeURIComponent(id)}`;

/** path with the scope of a deletion; none is the server's default, the whole family. */
const scoped = (path: string, scope?: Scope): string => (scope ? `${path}?scope=${scope}` : path);

export const serverApi = {
	status: () => request<Status>('GET', '/api/status'),
	setConfig: (change: ConfigChange) => request<null>('PUT', '/api/config', change),
	/** Makes the server start at login, or not; it runs on either way. */
	setAutostart: (on: boolean) => request<Autostart>('PUT', '/api/autostart', { on }),
	checkDataDir: (path: string) =>
		request<DataDirCheck>('GET', `/api/data-dir?path=${encodeURIComponent(path)}`),
	/**
	 * Does action with the folder path, in which checkDataDir found verdict; the
	 * server refuses it ("changed") when the folder holds something else by now.
	 */
	setDataDir: (path: string, verdict: DataDirVerdict, action: FolderAction) =>
		request<DataDirChange>('PUT', '/api/data-dir', { path, verdict, action }),
	/**
	 * Shows the system's window to choose a folder in, titled title and open at
	 * start, on the computer the server runs on, and resolves once it is closed:
	 * the folder chosen, or null without a choice. Aborting signal closes it.
	 */
	pickFolder: (title: string, start: string, signal?: AbortSignal) =>
		request<{ path: string | null }>('POST', '/api/data-dir/pick', { title, start }, signal),
	/** Stops the server; it still starts at the next login if it did. */
	stop: () => request<unknown>('POST', '/api/server/stop'),
	reset: () => request<unknown>('DELETE', '/api/data'),
	deleteServer: () => request<unknown>('DELETE', '/api/server'),

	apps: () => request<AppInfo[]>('GET', '/api/apps'),
	addApp: (newApp: NewApp) => request<null>('POST', '/api/apps', newApp),
	/** Deletes the app from every server of the family, or, on a subordinate, only from this one. */
	deleteApp: (id: string, confirm: string, scope?: Scope) =>
		request<null>('DELETE', scoped(app(id), scope), { confirm }),
	/** Sets the app's quota in bytes, for every server of the family. */
	setQuota: (id: string, quota: number) => request<null>('PUT', app(id), { quota }),
	/** Opens the app's folder in the file manager of the computer the server runs on. */
	openFolder: (id: string) => request<null>('POST', `${app(id)}/open`),

	devices: () => request<DeviceInfo[]>('GET', '/api/devices'),
	/** Gives a linked server a name of the user's; the server keeps its own. */
	renameServer: (id: string, name: string) =>
		request<null>('PUT', `/api/devices/${encodeURIComponent(id)}`, { name }),
	/** Removes the device from every server of the family, or, on a subordinate, only from this one. */
	removeDevice: (id: string, scope?: Scope) =>
		request<null>('DELETE', scoped(`/api/devices/${encodeURIComponent(id)}`, scope)),
	/** Puts a device of an app on machine, or on a new machine for ""; answers with where it is now. */
	moveDevice: (id: string, machine: string) =>
		request<{ machine: string }>('POST', `/api/devices/${encodeURIComponent(id)}/move`, {
			machine,
		}),

	machines: () => request<MachineInfo[]>('GET', '/api/machines'),
	renameMachine: (id: string, name: string) =>
		request<null>('PUT', `/api/machines/${encodeURIComponent(id)}`, { name }),
	/** Removes every device paired on the machine, which goes with them; scope as for removeDevice. */
	removeMachine: (id: string, scope?: Scope) =>
		request<null>('DELETE', scoped(`/api/machines/${encodeURIComponent(id)}`, scope)),

	/** A code whose device joins machine, or a new machine for "". */
	issuePairing: (machine = '') => request<Pairing>('POST', '/api/pairing', { machine }),
	refusals: () => request<Refusal[]>('GET', '/api/pairing/refusals'),

	upstream: () => request<UpstreamStatus>('GET', '/api/upstream'),
	/** Answers once the pairing with the main is done, which can take a while. */
	link: (code: string) => request<UpstreamStatus>('POST', '/api/upstream', { code }),
	unlink: () => request<Unlinked>('DELETE', '/api/upstream'),
	/** Makes this server, a subordinate, the main: planned, or forced while the main is away. */
	promote: (force: boolean) => request<Promoted>('POST', '/api/upstream/promote', { force }),
	/** Asks the subordinate serverId to take the role of main over. */
	handOver: (serverId: string) =>
		request<HandedOver>('POST', '/api/upstream/hand-over', { serverId }),
	/** Resumes an app the write guard stopped; answers with the link, the app synced again. */
	resume: (app: string) => request<UpstreamStatus>('POST', '/api/upstream/resume', { app }),
};
