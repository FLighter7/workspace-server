// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h } from 'vue';
import { ApiError, serverApi } from '@/api/client';
import type { DataDirCheck, DataDirVerdict, Status } from '@/api/types';
import ConfirmDialog from '@/components/ConfirmDialog.vue';
import NotificationCenter from '@/components/NotificationCenter.vue';
import { resetNotices } from '@/composables/useNotify';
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
	serverDir: 'C:\\ws',
	dataDir: 'C:\\ws\\WSS-Data',
	dataFree: 10 * 1024 ** 3,
	mainServer: true,
	lastError: '',
	role: 'main',
	term: 0,
	folderPicker: true,
};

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
	return { path: 'D:\\data', verdict, message: '', current: [], target: [], ...extra };
}

/** Types the folder in the data folder's dialog and saves. */
async function changeTo(result: DataDirCheck): Promise<void> {
	vi.spyOn(serverApi, 'checkDataDir').mockResolvedValue(result);
	await change('Change the data folder', 'D:\\data');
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
		expect(lines).toContain('C:\\ws\\WSS-Data');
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

describe('ServerSection: changing the data folder', () => {
	it('refuses a folder that already holds data, without a question', async () => {
		const setDataDir = vi.spyOn(serverApi, 'setDataDir');
		mountPage(Page);
		await settle();
		await changeTo(check('conflict'));

		expect(dialog().textContent).toContain('This folder already holds data of a workspace-server.');
		expect(setDataDir).not.toHaveBeenCalled();
		expect(dialogCount()).toBe(1);
	});

	it("says why a folder cannot be used, with the server's detail", async () => {
		mountPage(Page);
		await settle();
		await changeTo(check('unavailable', { message: 'access denied' }));
		expect(dialog().textContent).toContain('This folder cannot be used. (access denied)');
	});

	it('asks before it adopts the data in the folder, listing it, over the folder', async () => {
		const setDataDir = vi.spyOn(serverApi, 'setDataDir');
		mountPage(Page);
		await settle();
		await changeTo(check('adopt', { target: [{ id: 'todo', size: 1500 }] }));

		expect(dialogCount()).toBe(2);
		expect(dialog().textContent).toContain('Use the data in this folder?');
		expect(dialog().textContent).toContain('todo');
		expect(dialog().textContent).toContain('1.5 kB');
		expect(setDataDir).not.toHaveBeenCalled();

		// No: the folder's dialog is still there, to choose another.
		await press('Cancel', dialog());
		expect(dialogCount()).toBe(1);
		expect(dialog().textContent).toContain('Change the data folder');
	});

	it('changes without a question when there is nothing to move', async () => {
		const setDataDir = vi.spyOn(serverApi, 'setDataDir').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		await changeTo(check('create'));

		expect(setDataDir).toHaveBeenCalledWith('D:\\data', 'create');
		expect(dialogCount()).toBe(0);
		expect(text()).toContain('Saved.');
	});

	it('asks before it moves the current data', async () => {
		const setDataDir = vi.spyOn(serverApi, 'setDataDir');
		mountPage(Page);
		await settle();
		await changeTo(check('move', { current: [{ id: 'todo', size: 10 }] }));

		expect(dialog().textContent).toContain('Move the data?');
		expect(setDataDir).not.toHaveBeenCalled();
	});
});

describe('ServerSection: choosing the data folder in the system window', () => {
	const field = (): HTMLInputElement => dialog().querySelector('input') as HTMLInputElement;

	it('puts the folder chosen in the field, opening the window at what the field holds', async () => {
		const pickFolder = vi.spyOn(serverApi, 'pickFolder').mockResolvedValue({ path: 'D:\\data' });
		const checkDataDir = vi.spyOn(serverApi, 'checkDataDir').mockResolvedValue(check('create'));
		vi.spyOn(serverApi, 'setDataDir').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		await press('Change the data folder');
		await press('Browse…', dialog());

		expect(pickFolder).toHaveBeenCalledWith(
			'Choose the data folder',
			'C:\\ws\\WSS-Data',
			expect.any(AbortSignal),
		);
		expect(field().value).toBe('D:\\data');
		expect(document.activeElement).toBe(field());
		// Chosen is not saved: Save goes the usual way, through the check.
		expect(checkDataDir).not.toHaveBeenCalled();
		dialog().querySelector('form')?.dispatchEvent(new Event('submit'));
		await settle();
		expect(checkDataDir).toHaveBeenCalledWith('D:\\data');
	});

	it('keeps the field when the window closes without a choice', async () => {
		vi.spyOn(serverApi, 'pickFolder').mockResolvedValue({ path: null });
		mountPage(Page);
		await settle();
		await press('Change the data folder');
		await press('Browse…', dialog());
		expect(field().value).toBe('C:\\ws\\WSS-Data');
	});

	it('closes the window with the dialog', async () => {
		let signal: AbortSignal | undefined;
		vi.spyOn(serverApi, 'pickFolder').mockImplementation((_title, _start, given) => {
			signal = given;
			return new Promise(() => {});
		});
		mountPage(Page);
		await settle();
		await press('Change the data folder');
		await press('Browse…', dialog());
		expect(button('Save', dialog()).disabled).toBe(true);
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
		await press('Change the data folder');
		await press('Browse…', dialog());
		expect(dialog().textContent).toContain('The window to choose a folder in is open already');
	});

	it('offers no window where the server cannot show one', async () => {
		readStatus.mockResolvedValue({ ...status, folderPicker: false });
		mountPage(Page);
		await settle();
		await press('Change the data folder');
		expect(button('Browse…', dialog())).toBeUndefined();
	});

	it('offers it beside the data folder alone', async () => {
		mountPage(Page);
		await settle();
		await press('Change the server name');
		expect(button('Browse…', dialog())).toBeUndefined();
	});
});

describe('ServerSection: stopping and deleting', () => {
	it('says what each action does, and asks before it stops the server', async () => {
		const stop = vi.spyOn(serverApi, 'stop');
		mountPage(Page);
		await settle();
		expect(text()).toContain('Stopping and deleting');
		expect(text()).toContain('Each action asks for confirmation.');
		expect(text()).toContain('It stops working and starting at login. The data stays.');

		await press('Stop');
		expect(dialog().textContent).toContain('Stop the server?');
		await press('Cancel', dialog());
		expect(stop).not.toHaveBeenCalled();
	});

	it('names the WSS-Data folder with the data, even inside the server folder', async () => {
		vi.spyOn(serverApi, 'apps').mockResolvedValue([]);
		vi.spyOn(serverApi, 'devices').mockResolvedValue([]);
		mountPage(Page);
		await settle();
		await press('Delete everything');

		expect(dialog().textContent).toContain('Delete the server and all data?');
		expect(dialog().textContent).toContain('Server folder');
		expect(dialog().textContent).toContain('Data folder');
		expect(dialog().textContent).toContain('C:\\ws\\WSS-Data');
	});
});
