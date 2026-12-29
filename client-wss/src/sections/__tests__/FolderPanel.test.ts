// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h } from 'vue';
import { serverApi } from '@/api/client';
import type { DataDirCheck, DataDirVerdict, Status } from '@/api/types';
import ConfirmDialog from '@/components/ConfirmDialog.vue';
import { stopped } from '@/composables/useSection';
import { recentFolders, rememberFolder } from '@/preferences';
import { mountPage, settle } from '@/testing/mountPage';
import FolderPanel from '../FolderPanel.vue';

const status: Status = {
	name: '',
	serverId: '',
	mdnsName: '',
	mdnsRunning: false,
	listening: false,
	addresses: [],
	udpPort: 0,
	httpPort: 47800,
	program: 'C:\\ws\\workspace-server.exe',
	dataDir: '',
	suggested: 'C:\\Users\\me\\workspace-server',
	dataFree: null,
	mainServer: true,
	autostart: { unavailable: '', on: false, program: '', folder: '', other: false, error: '' },
	lastError: '',
	role: 'main',
	term: 0,
	folderPicker: true,
};

const pagePort = Number(location.port || 80);

let readStatus: ReturnType<typeof vi.spyOn>;
let reload: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
	readStatus = vi.spyOn(serverApi, 'status').mockResolvedValue(status);
	reload = vi.spyOn(location, 'reload').mockImplementation(() => {});
});

afterEach(() => {
	vi.restoreAllMocks();
	vi.useRealTimers();
	localStorage.clear();
	document.body.innerHTML = '';
});

const text = (): string => document.body.textContent ?? '';

const button = (label: string, within: ParentNode = document): HTMLButtonElement =>
	[...within.querySelectorAll('button')].find(
		(b) => b.textContent?.trim() === label || b.getAttribute('aria-label') === label,
	) as HTMLButtonElement;

const dialogs = (): HTMLElement[] => [
	...document.querySelectorAll<HTMLElement>('[role="dialog"].v-overlay--active'),
];
const dialog = (): HTMLElement => dialogs().at(-1) as HTMLElement;

async function press(label: string, within: ParentNode = document): Promise<void> {
	button(label, within).click();
	await settle();
}

function check(verdict: DataDirVerdict, extra: Partial<DataDirCheck> = {}): DataDirCheck {
	return {
		path: 'D:\\data',
		folder: 'D:\\data\\WSSData',
		verdict,
		message: '',
		current: [],
		target: [],
		server: null,
		...extra,
	};
}

/** The panel with the page's one question, as App.vue holds them. */
async function open(now: Partial<Status> = {}): Promise<void> {
	const shown = { ...status, ...now };
	readStatus.mockResolvedValue(shown);
	mountPage(
		defineComponent({
			render: () => h('main', [h(FolderPanel, { status: shown }), h(ConfirmDialog)]),
		}),
	);
	await settle();
}

describe('FolderPanel', () => {
	it('asks for a folder, offering the suggested one, and says what is wrong with it', async () => {
		const checkDataDir = vi
			.spyOn(serverApi, 'checkDataDir')
			.mockResolvedValue(check('unavailable', { message: 'access denied' }));
		await open();
		expect(document.querySelector('h1')?.textContent?.trim()).toBe('Choose the server folder');
		expect(text()).not.toContain('Opened before');

		await press('Choose a folder');
		expect((dialog().querySelector('input') as HTMLInputElement).value).toBe(status.suggested);
		// Offered, not in effect: going on with it as it is does something.
		dialog().querySelector('form')?.dispatchEvent(new Event('submit'));
		await settle();
		expect(checkDataDir).toHaveBeenCalledWith(status.suggested);
		expect(dialog().textContent).toContain('This folder cannot be used. (access denied)');
	});

	it('makes a new server only after a question', async () => {
		vi.spyOn(serverApi, 'checkDataDir').mockResolvedValue(check('empty'));
		const setDataDir = vi
			.spyOn(serverApi, 'setDataDir')
			.mockResolvedValue({ restarting: true, httpPort: pagePort });
		await open();
		await press('Choose a folder');
		dialog().querySelector('form')?.dispatchEvent(new Event('submit'));
		await settle();
		expect(dialog().textContent).toContain('Start a new server here?');
		expect(dialog().textContent).not.toContain('Move');
		expect(setDataDir).not.toHaveBeenCalled();
		await press('Start a new server', dialog());
		expect(setDataDir).toHaveBeenCalledWith('D:\\data', 'empty', 'new');
		expect(recentFolders()).toEqual(['D:\\data\\WSSData']);
	});

	it('opens a folder opened before without a question, and goes to its port', async () => {
		rememberFolder('E:\\old\\WSSData');
		rememberFolder('D:\\data\\WSSData');
		vi.spyOn(serverApi, 'checkDataDir').mockResolvedValue(
			check('server', { server: { name: 'Attic', devices: 2, copy: false } }),
		);
		const setDataDir = vi
			.spyOn(serverApi, 'setDataDir')
			.mockResolvedValue({ restarting: true, httpPort: 48000 });
		const assign = vi.spyOn(location, 'assign').mockImplementation(() => {});
		await open();
		expect([...document.querySelectorAll('li code')].map((c) => c.textContent)).toEqual([
			'D:\\data\\WSSData',
			'E:\\old\\WSSData',
		]);
		await press('Open D:\\data\\WSSData');
		expect(dialogs()).toHaveLength(0);
		expect(setDataDir).toHaveBeenCalledWith('D:\\data', 'server', 'open');
		expect(assign).toHaveBeenCalledWith(`http://${location.hostname}:48000/#server`);
		expect(button('Open E:\\old\\WSSData').disabled).toBe(true);
	});

	it('says on the page why a folder opened before does not open', async () => {
		rememberFolder('D:\\data\\WSSData');
		vi.spyOn(serverApi, 'checkDataDir').mockResolvedValue(
			check('unavailable', { message: 'in use' }),
		);
		await open();
		await press('Open D:\\data\\WSSData');
		expect(text()).toContain('This folder cannot be used. (in use)');
		expect(button('Open D:\\data\\WSSData').disabled).toBe(false);
	});

	it('names the folder the server waits for, and becomes its page once it opens', async () => {
		vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
		const wanted = { path: 'E:\\ws\\WSSData', reason: 'its disk may not be connected' };
		const shown = { ...status, wanted, lastError: 'the last one failed' };
		readStatus.mockResolvedValue(shown);
		mountPage(FolderPanel, { status: shown });
		await vi.advanceTimersByTimeAsync(0);
		expect(text()).toContain('The server folder cannot be opened: E:\\ws\\WSSData.');
		expect(text()).toContain('its disk may not be connected');
		expect(text()).toContain('The last change or restart failed: the last one failed');
		expect(reload).not.toHaveBeenCalled();

		readStatus.mockResolvedValue({ ...status, dataDir: 'E:\\ws\\WSSData' });
		await vi.advanceTimersByTimeAsync(2500);
		expect(reload).toHaveBeenCalled();
	});

	it('stops the server after a question', async () => {
		const stop = vi.spyOn(serverApi, 'stop').mockResolvedValue(null);
		await open();
		await press('Stop the server');
		expect(dialog().textContent).toContain('Stop the server?');
		await press('Stop', dialog());
		expect(stop).toHaveBeenCalled();
		expect(stopped.value).toBe('stoppedText');
	});

	it('says that a stopped server that starts at login starts again', async () => {
		vi.spyOn(serverApi, 'stop').mockResolvedValue(null);
		await open({ autostart: { ...status.autostart, on: true } });
		await press('Stop the server');
		expect(dialog().textContent).toContain('It starts again by itself at the next login');
		await press('Stop', dialog());
		expect(stopped.value).toBe('stoppedTextAutostart');
	});
});
