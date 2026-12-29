// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h } from 'vue';
import { ApiError, serverApi } from '@/api/client';
import type { Autostart, DataDirChange, DataDirCheck, DataDirVerdict, Status } from '@/api/types';
import ConfirmDialog from '@/components/ConfirmDialog.vue';
import NotificationCenter from '@/components/NotificationCenter.vue';
import { resetNotices } from '@/composables/useNotify';
import { stopped } from '@/composables/useSection';
import { recentFolders, rememberFolder } from '@/preferences';
import { mountPage, settle } from '@/testing/mountPage';
import ServerSection from '../ServerSection.vue';

/** The section with the page's one question and notification centre, as App.vue holds them. */
const Page = defineComponent({
	render: () => h('main', [h(ServerSection), h(ConfirmDialog), h(NotificationCenter)]),
});

const status: Status = {
	name: 'Home',
	serverId: 'srv1',
	mdnsName: 'abc.local',
	mdnsRunning: true,
	listening: true,
	addresses: ['192.168.1.2'],
	udpPort: 47800,
	httpPort: 47801,
	program: 'C:\\ws\\workspace-server.exe',
	dataDir: 'C:\\ws\\WSSData',
	suggested: '',
	dataFree: 10 * 1024 ** 3,
	mainServer: true,
	autostart: { unavailable: '', on: false, program: '', folder: '', other: false, error: '' },
	lastError: '',
	role: 'main',
	term: 0,
	folderPicker: true,
};

/** The port of the page under test: a server that stays on it needs no navigation. */
const pagePort = Number(location.port || 80);

let readStatus: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
	readStatus = vi.spyOn(serverApi, 'status').mockResolvedValue(status);
	vi.spyOn(serverApi, 'upstream').mockResolvedValue({
		linked: false,
		connected: false,
		halted: false,
		apps: [],
		subordinates: 0,
		term: 0,
	});
});

afterEach(() => {
	vi.restoreAllMocks();
	resetNotices();
	localStorage.clear();
	document.body.innerHTML = '';
});

const text = (): string => document.body.textContent ?? '';

const button = (label: string, within: ParentNode = document): HTMLButtonElement =>
	[...within.querySelectorAll('button')].find(
		(b) => b.textContent?.trim() === label || b.getAttribute('aria-label') === label,
	) as HTMLButtonElement;

/** The dialog on top: the last one open. */
const dialog = (): HTMLElement =>
	[...document.querySelectorAll<HTMLElement>('[role="dialog"].v-overlay--active')].at(
		-1,
	) as HTMLElement;
const dialogCount = (): number =>
	document.querySelectorAll('[role="dialog"].v-overlay--active').length;

async function press(label: string, within: ParentNode = document): Promise<void> {
	button(label, within).click();
	await settle();
}

/** Opens a setting's dialog by its Change button, types the value and saves. */
async function change(label: string, value: string): Promise<void> {
	await press(label);
	const input = dialog().querySelector('input') as HTMLInputElement;
	input.value = value;
	input.dispatchEvent(new Event('input'));
	await settle();
	dialog().querySelector('form')?.dispatchEvent(new Event('submit'));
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

/** Types the folder in the server folder's dialog and goes on. */
async function changeTo(result: DataDirCheck): Promise<void> {
	vi.spyOn(serverApi, 'checkDataDir').mockResolvedValue(result);
	await change('Change the server folder', 'D:\\data');
}

describe('ServerSection: the card', () => {
	it('names the server and its role, says that devices can connect, and lists its facts', async () => {
		mountPage(Page);
		await settle();
		expect(document.querySelector('h2')?.textContent?.trim()).toBe('Home');
		expect(text()).toContain('Main server');
		expect(text()).toContain('Devices can connect');
		expect(text()).toContain('srv1');
		expect(text()).toContain('abc.local');
		expect(text()).toContain('192.168.1.2');
		// What is fine is not said.
		expect(text()).not.toContain('is not published');
		expect(text()).not.toContain('cannot open its UDP port');
	});

	it('says what is wrong only when something is', async () => {
		readStatus.mockResolvedValue({ ...status, listening: false, mdnsRunning: false });
		mountPage(Page);
		await settle();
		expect(text()).toContain('Devices cannot connect');
		expect(text()).toContain('The server cannot open its UDP port.');
		expect(text()).toContain('The .local name is not published');
	});

	it('copies the server ID and shows that it did', async () => {
		const writeText = vi.fn().mockResolvedValue(undefined);
		vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
		mountPage(Page);
		await settle();
		await press('Copy the server ID');
		expect(writeText).toHaveBeenCalledWith('srv1');
		expect(document.querySelector('[role="status"].d-sr-only')?.textContent).toBe('Copied.');
		vi.unstubAllGlobals();
	});
});

describe('ServerSection: the settings', () => {
	it('lists each setting with its value', async () => {
		mountPage(Page);
		await settle();
		expect(text()).toContain('Home — shown on devices');
		expect(text()).toContain('Device sync port');
		expect(text()).toContain('47800 · after a change, devices must pair again');
		expect(text()).toContain('Port of this page');
		expect(text()).toContain('47801');
		// The free space on a line of its own, under the path.
		const lines = [...document.querySelectorAll('p')].map((p) => p.textContent?.trim());
		expect(lines).toContain('C:\\ws\\WSSData');
		expect(lines).toContain('10 GB free');
		expect(text()).toContain('None: this server is a main, and devices pair with it.');
	});

	it('renames the server in a dialog, and says so', async () => {
		const setConfig = vi.spyOn(serverApi, 'setConfig').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		await press('Change the server name');
		expect(dialog().textContent).toContain('Change the server name');
		expect((dialog().querySelector('input') as HTMLInputElement).value).toBe('Home');
		await press('Cancel', dialog());

		await change('Change the server name', 'Desk');
		expect(setConfig).toHaveBeenCalledWith({ name: 'Desk' });
		expect(dialogCount()).toBe(0);
		expect(text()).toContain('Saved.');
	});

	it('changes nothing when the value is saved as it was', async () => {
		const setConfig = vi.spyOn(serverApi, 'setConfig');
		mountPage(Page);
		await settle();
		await change('Change the port of this page', '47801');
		expect(setConfig).not.toHaveBeenCalled();
		expect(dialogCount()).toBe(0);
	});

	it('asks before a new UDP port, which every device pays for', async () => {
		const setConfig = vi.spyOn(serverApi, 'setConfig').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		await change('Change the sync port', '47900');
		expect(dialog().textContent).toContain('Change the UDP port?');
		await press('Cancel', dialog());
		expect(setConfig).not.toHaveBeenCalled();
		// The setting's dialog stays, to try again: titled by the setting's plain name, its field
		// by the technical one, and its hint says what the port is for.
		expect(dialog().textContent).toContain('Change the sync port');
		expect(dialog().querySelector('label')?.textContent).toContain('UDP port');
		expect(dialog().textContent).toContain('Devices connect to the server through this port');

		dialog().querySelector('form')?.dispatchEvent(new Event('submit'));
		await settle();
		await press('Change the port', dialog());
		expect(setConfig).toHaveBeenCalledWith({ udpPort: 47900 });
		expect(dialogCount()).toBe(0);
	});

	it('refuses a port out of range, under the field', async () => {
		const setConfig = vi.spyOn(serverApi, 'setConfig');
		mountPage(Page);
		await settle();
		await change('Change the port of this page', '70000');
		expect(dialog().textContent).toContain('Enter a whole number from 1 to 65,535.');
		expect(setConfig).not.toHaveBeenCalled();
	});
});

describe('ServerSection: changing the server folder', () => {
	const restarting = (httpPort: number): DataDirChange => ({ restarting: true, httpPort });

	it("says why a folder cannot be used, with the server's detail", async () => {
		const setDataDir = vi.spyOn(serverApi, 'setDataDir');
		mountPage(Page);
		await settle();
		await changeTo(check('unavailable', { message: 'access denied' }));
		expect(dialog().textContent).toContain('This folder cannot be used. (access denied)');
		expect(setDataDir).not.toHaveBeenCalled();
	});

	it('changes nothing for the folder that is open', async () => {
		const setDataDir = vi.spyOn(serverApi, 'setDataDir');
		mountPage(Page);
		await settle();
		await changeTo(check('same'));
		expect(setDataDir).not.toHaveBeenCalled();
		expect(dialogCount()).toBe(0);
		expect(text()).toContain('This folder is open already.');
	});

	it('offers a move or a new server in a folder without one', async () => {
		const setDataDir = vi.spyOn(serverApi, 'setDataDir').mockResolvedValue(restarting(47801));
		mountPage(Page);
		await settle();
		const empty = check('empty', { current: [{ id: 'todo', size: 1500 }] });
		await changeTo(empty);

		expect(dialogCount()).toBe(2);
		expect(dialog().textContent).toContain('Move the server here?');
		expect(dialog().textContent).toContain('D:\\data\\WSSData');
		expect(dialog().textContent).toContain('C:\\ws\\WSSData');
		expect(dialog().textContent).toContain('1.5 kB');
		expect(setDataDir).not.toHaveBeenCalled();

		// No: the folder's dialog is still there, to choose another.
		await press('Cancel', dialog());
		expect(dialogCount()).toBe(1);
		expect(dialog().textContent).toContain('Change the server folder');

		dialog().querySelector('form')?.dispatchEvent(new Event('submit'));
		await settle();
		await press('Start a new server', dialog());
		expect(setDataDir).toHaveBeenCalledWith('D:\\data', 'empty', 'new');
	});

	it('moves the server, and says that it can take a while', async () => {
		const setDataDir = vi.spyOn(serverApi, 'setDataDir').mockResolvedValue(restarting(pagePort));
		mountPage(Page);
		await settle();
		await changeTo(check('empty'));
		await press('Move', dialog());
		expect(setDataDir).toHaveBeenCalledWith('D:\\data', 'empty', 'move');
		expect(dialogCount()).toBe(1);
		expect(dialog().textContent).toContain('The server is moving.');
		expect(recentFolders()[0]).toBe('D:\\data\\WSSData');
	});

	it('names the server in the folder, and what opening it brings', async () => {
		const setDataDir = vi.spyOn(serverApi, 'setDataDir').mockResolvedValue(restarting(47801));
		mountPage(Page);
		await settle();
		await changeTo(
			check('server', {
				target: [{ id: 'todo', size: 1500 }],
				server: { name: 'Attic', devices: 3, copy: false },
			}),
		);
		expect(dialog().textContent).toContain('Open the server in this folder?');
		expect(dialog().textContent).toContain('Attic');
		expect(dialog().textContent).toContain('Paired devices3');
		expect(dialog().textContent).toContain('The current server stays in C:\\ws\\WSSData.');
		expect(dialog().textContent).not.toContain('copy of the current server');
		await press('Open', dialog());
		expect(setDataDir).toHaveBeenCalledWith('D:\\data', 'server', 'open');
	});

	it('warns that the folder holds a copy of this server', async () => {
		mountPage(Page);
		await settle();
		await changeTo(check('server', { server: { name: 'Home', devices: 3, copy: true } }));
		expect(dialog().textContent).toContain('This is a copy of the current server');
	});

	it('starts a new server with the data it finds', async () => {
		const setDataDir = vi.spyOn(serverApi, 'setDataDir').mockResolvedValue(restarting(47801));
		mountPage(Page);
		await settle();
		await changeTo(check('data', { target: [{ id: 'notes', size: 10 }] }));
		expect(dialog().textContent).toContain('Start a new server with this data?');
		expect(dialog().textContent).toContain('notes');
		await press('Start a new server', dialog());
		expect(setDataDir).toHaveBeenCalledWith('D:\\data', 'data', 'new');
	});

	it('goes to the port of the server it opens', async () => {
		const assign = vi.spyOn(location, 'assign').mockImplementation(() => {});
		vi.spyOn(serverApi, 'setDataDir').mockResolvedValue(restarting(48000));
		mountPage(Page);
		await settle();
		await changeTo(check('server', { server: { name: 'Attic', devices: 0, copy: false } }));
		await press('Open', dialog());
		expect(assign).toHaveBeenCalledWith(`http://${location.hostname}:48000/#server`);
		expect(dialog().textContent).toContain('The server is restarting…');
	});

	it('shows in the question why the server refused', async () => {
		vi.spyOn(serverApi, 'setDataDir').mockRejectedValue(
			new ApiError('changed', 'it is "data" now'),
		);
		mountPage(Page);
		await settle();
		await changeTo(check('empty'));
		await press('Move', dialog());
		expect(dialogCount()).toBe(2);
		expect(dialog().textContent).toContain('The folder changed meanwhile. Try again.');
	});
});

describe('ServerSection: choosing the server folder in the system window', () => {
	const field = (): HTMLInputElement => dialog().querySelector('input') as HTMLInputElement;

	it('puts the folder chosen in the field, opening the window at what the field holds', async () => {
		const pickFolder = vi.spyOn(serverApi, 'pickFolder').mockResolvedValue({ path: 'D:\\data' });
		const checkDataDir = vi.spyOn(serverApi, 'checkDataDir').mockResolvedValue(check('empty'));
		mountPage(Page);
		await settle();
		await press('Change the server folder');
		await press('Browse…', dialog());

		expect(pickFolder).toHaveBeenCalledWith(
			'Choose the server folder',
			'C:\\ws\\WSSData',
			expect.any(AbortSignal),
		);
		expect(field().value).toBe('D:\\data');
		expect(document.activeElement).toBe(field());
		// Chosen is not opened: Continue goes the usual way, through the check.
		expect(checkDataDir).not.toHaveBeenCalled();
		dialog().querySelector('form')?.dispatchEvent(new Event('submit'));
		await settle();
		expect(checkDataDir).toHaveBeenCalledWith('D:\\data');
	});

	it('keeps the field when the window closes without a choice', async () => {
		vi.spyOn(serverApi, 'pickFolder').mockResolvedValue({ path: null });
		mountPage(Page);
		await settle();
		await press('Change the server folder');
		await press('Browse…', dialog());
		expect(field().value).toBe('C:\\ws\\WSSData');
	});

	it('closes the window with the dialog', async () => {
		let signal: AbortSignal | undefined;
		vi.spyOn(serverApi, 'pickFolder').mockImplementation((_title, _start, given) => {
			signal = given;
			return new Promise(() => {});
		});
		mountPage(Page);
		await settle();
		await press('Change the server folder');
		await press('Browse…', dialog());
		expect(button('Continue', dialog()).disabled).toBe(true);
		expect(signal?.aborted).toBe(false);

		await press('Cancel', dialog());
		expect(signal?.aborted).toBe(true);
	});

	it('says that the window is open already', async () => {
		vi.spyOn(serverApi, 'pickFolder').mockRejectedValue(
			new ApiError('pickerOpen', 'the window to choose a folder in is open already'),
		);
		mountPage(Page);
		await settle();
		await press('Change the server folder');
		await press('Browse…', dialog());
		expect(dialog().textContent).toContain('The window to choose a folder in is open already');
	});

	it('offers no window where the server cannot show one', async () => {
		readStatus.mockResolvedValue({ ...status, folderPicker: false });
		mountPage(Page);
		await settle();
		await press('Change the server folder');
		expect(button('Browse…', dialog())).toBeUndefined();
	});

	it('offers it beside the server folder alone', async () => {
		mountPage(Page);
		await settle();
		await press('Change the server name');
		expect(button('Browse…', dialog())).toBeUndefined();
	});
});

describe('ServerSection: starting at login', () => {
	const off: Autostart = status.autostart;
	const on: Autostart = {
		...off,
		on: true,
		program: 'C:\\ws\\workspace-server.exe',
		folder: 'C:\\ws\\WSSData',
	};
	const theSwitch = (): HTMLInputElement =>
		document.querySelector('input[role="switch"]') as HTMLInputElement;
	const labelled = (attribute: string): string =>
		document.getElementById(theSwitch().getAttribute(attribute) ?? '')?.textContent?.trim() ?? '';

	async function toggle(): Promise<void> {
		theSwitch().click();
		await settle();
	}

	it('turns it on and off, and says what starts', async () => {
		const set = vi
			.spyOn(serverApi, 'setAutostart')
			.mockImplementation((wanted) => Promise.resolve(wanted ? on : off));
		mountPage(Page);
		await settle();
		expect(labelled('aria-labelledby')).toBe('Start at login');
		expect(labelled('aria-describedby')).toContain('You start the server yourself');
		expect(theSwitch().checked).toBe(false);

		await toggle();
		expect(set).toHaveBeenLastCalledWith(true);
		expect(theSwitch().checked).toBe(true);
		expect(labelled('aria-describedby')).toContain('Program file: C:\\ws\\workspace-server.exe');
		expect(text()).toContain('Saved.');

		await toggle();
		expect(set).toHaveBeenLastCalledWith(false);
		expect(theSwitch().checked).toBe(false);
	});

	it('goes back when the server refuses, and says why', async () => {
		vi.spyOn(serverApi, 'setAutostart').mockRejectedValue(
			new ApiError('internal', 'schtasks: access denied'),
		);
		mountPage(Page);
		await settle();
		await toggle();
		expect(theSwitch().checked).toBe(false);
		expect(text()).toContain('schtasks: access denied');
		expect(text()).not.toContain('Saved.');
	});

	it('asks once while the server has not answered', async () => {
		let answer: (value: Autostart) => void = () => {};
		const set = vi
			.spyOn(serverApi, 'setAutostart')
			.mockReturnValue(new Promise((resolve) => (answer = resolve)));
		mountPage(Page);
		await settle();
		await toggle();
		expect(theSwitch().checked).toBe(true);
		await toggle();
		expect(set).toHaveBeenCalledTimes(1);
		answer(on);
		await settle();
		expect(theSwitch().checked).toBe(true);
	});

	it.each([
		['development', 'Not available in a development build.'],
		['named', 'this server was started with its folder in the command'],
		['system', 'Not available on this operating system.'],
	] as const)('is switched off for good where it cannot be: %s', async (unavailable, why) => {
		readStatus.mockResolvedValue({ ...status, autostart: { ...off, unavailable } });
		mountPage(Page);
		await settle();
		expect(theSwitch().disabled).toBe(true);
		expect(labelled('aria-describedby')).toContain(why);
	});

	it('says when another program file or folder starts', async () => {
		readStatus.mockResolvedValue({
			...status,
			autostart: {
				...on,
				other: true,
				program: 'C:\\Downloads\\ws.exe',
				folder: 'D:\\old\\WSSData',
			},
		});
		mountPage(Page);
		await settle();
		expect(theSwitch().checked).toBe(true);
		const said = labelled('aria-describedby');
		expect(said).toContain('turn this off and on again');
		expect(said).toContain('C:\\Downloads\\ws.exe');
		expect(said).toContain('D:\\old\\WSSData');
	});

	it('says when the system does not tell', async () => {
		readStatus.mockResolvedValue({ ...status, autostart: { ...off, error: 'access denied' } });
		mountPage(Page);
		await settle();
		expect(text()).toContain('Cannot tell whether the server starts at login. (access denied)');
	});

	it.each([
		[off, 'open the program file and choose the server folder', 'stoppedText'],
		[on, 'It starts again by itself at the next login', 'stoppedTextAutostart'],
	] as const)('tells before a stop how the server starts again', async (autostart, says, after) => {
		readStatus.mockResolvedValue({ ...status, autostart });
		vi.spyOn(serverApi, 'stop').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		await press('Stop');
		expect(dialog().textContent).toContain(says);
		await press('Stop', dialog());
		expect(stopped.value).toBe(after);
	});
});

describe('ServerSection: stopping and deleting', () => {
	it('says what each action does, and asks before it stops the server', async () => {
		const stop = vi.spyOn(serverApi, 'stop');
		mountPage(Page);
		await settle();
		expect(text()).toContain('Stopping and deleting');
		expect(text()).toContain('Each action asks for confirmation.');
		expect(text()).toContain('It stops working until it is started again. The data stays.');

		await press('Stop');
		expect(dialog().textContent).toContain('Stop the server?');
		await press('Cancel', dialog());
		expect(stop).not.toHaveBeenCalled();
	});

	it('names the folder that goes, and forgets it once the server is deleted', async () => {
		vi.spyOn(serverApi, 'apps').mockResolvedValue([]);
		vi.spyOn(serverApi, 'devices').mockResolvedValue([]);
		vi.spyOn(serverApi, 'deleteServer').mockResolvedValue(null);
		rememberFolder('C:\\ws\\WSSData');
		rememberFolder('D:\\other\\WSSData');
		mountPage(Page);
		await settle();
		await press('Delete everything');

		expect(dialog().textContent).toContain('Delete the server and all data?');
		expect(dialog().textContent).toContain('Server folderC:\\ws\\WSSData');
		await press('Delete the server', dialog());
		expect(recentFolders()).toEqual(['D:\\other\\WSSData']);
	});
});
