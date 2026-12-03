// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';
import { defineComponent, h } from 'vue';
import { ApiError, serverApi } from '@/api/client';
import type { DeviceInfo, UpstreamStatus } from '@/api/types';
import ConfirmDialog from '@/components/ConfirmDialog.vue';
import { resetNotices, noticeState } from '@/composables/useNotify';
import { formatWhen } from '@/composables/useFormat';
import { ownCode } from '@/composables/usePairingCode';
import { mountPage, settle } from '@/testing/mountPage';
import DevicesSection from '../DevicesSection.vue';

/** The section with the page's one confirmation dialog, as App.vue holds it. */
const Page = defineComponent({ render: () => h('div', [h(DevicesSection), h(ConfirmDialog)]) });

const phone: DeviceInfo = {
	id: 'Phone00000000001',
	app: 'todo',
	name: 'iPhone Safari (PWA)',
	machine: 'Machine000000001',
	pairedAt: '2026-11-10T10:00:00Z',
	lastSeen: '2026-11-12T10:00:00Z',
	connected: true,
};

/** Another app on the same phone. */
const phoneNotes: DeviceInfo = {
	id: 'Phone00000000002',
	app: 'notes',
	name: 'iPhone Safari',
	machine: 'Machine000000001',
	pairedAt: '2026-11-11T10:00:00Z',
	lastSeen: '2026-11-11T12:00:00Z',
	connected: false,
};

const desk: DeviceInfo = {
	id: 'Desk000000000001',
	app: 'todo',
	name: 'Windows Edge',
	machine: 'Machine000000002',
	pairedAt: '2026-11-10T10:00:00Z',
	lastSeen: '2026-11-12T09:00:00Z',
	connected: false,
};

const laptop: DeviceInfo = {
	id: 'Server0000000001',
	app: '',
	kind: 'server',
	name: 'Laptop',
	pairedAt: '2026-11-11T10:00:00Z',
	lastSeen: '2026-11-12T10:00:00Z',
	connected: true,
	server: {
		serverId: 'Lp7tOp0123ab',
		name: 'Laptop',
		port: 47801,
		hosts: ['5c1d2e3f-4a5b-4c6d-8e7f-9a0b1c2d3e4f.local', '192.168.1.30'],
	},
};

const asMain: UpstreamStatus = {
	linked: false,
	connected: false,
	halted: false,
	apps: [],
	subordinates: 1,
	term: 0,
};

const text = (): string => document.body.textContent ?? '';

const button = (label: string, within: ParentNode = document): HTMLButtonElement =>
	[...within.querySelectorAll('button')].find(
		(b) => b.textContent?.trim() === label,
	) as HTMLButtonElement;

const headings = (level: string): string[] =>
	[...document.querySelectorAll(level)].map(
		(e) => e.textContent?.replace(/\s+/g, ' ').trim() ?? '',
	);

beforeEach(() => {
	vi.spyOn(serverApi, 'apps').mockResolvedValue([
		{
			id: 'todo',
			name: 'Todo',
			quota: 52_428_800,
			files: 0,
			size: 0,
			modified: null,
			devices: 1,
			folder: 'C:\\ws\\WSS-Data\\apps\\todo',
			diverged: [],
		},
	]);
	vi.spyOn(serverApi, 'devices').mockResolvedValue([laptop, phone]);
	vi.spyOn(serverApi, 'machines').mockResolvedValue([
		{ id: 'Machine000000001', name: "Alex's phone" },
		{ id: 'Machine000000002', name: 'Desk' },
	]);
});

const labelled = (label: string, within: ParentNode = document): HTMLButtonElement =>
	within.querySelector(`button[aria-label="${label}"]`) as HTMLButtonElement;

/** The open dialog whose title reads title. */
const titled = (title: string): HTMLElement =>
	[...document.querySelectorAll<HTMLElement>('[role="dialog"]')].find(
		(d) => d.querySelector('h2')?.textContent?.trim() === title,
	) as HTMLElement;

/** The words of a dialog's buttons at the bottom, in order. */
const actions = (within: HTMLElement): string[] =>
	[...within.querySelectorAll('.v-card-actions button')].map((b) => b.textContent?.trim() ?? '');

afterEach(() => {
	vi.useRealTimers();
	vi.restoreAllMocks();
	ownCode.drop();
	resetNotices();
	document.body.innerHTML = '';
});

describe('DevicesSection on a main', () => {
	beforeEach(() => {
		vi.spyOn(serverApi, 'upstream').mockResolvedValue(asMain);
	});

	it('marks a linked server as one, with when it was paired', async () => {
		mountPage(Page);
		await settle();
		expect(headings('h2')).toEqual(['Linked servers', 'Devices']);
		expect(headings('h3')).toEqual(['Laptop', "Alex's phone"]);
		const paired = new Intl.DateTimeFormat('en', { dateStyle: 'medium', timeStyle: 'short' });
		expect(text()).toContain(`Paired ${paired.format(new Date(laptop.pairedAt))}`);
		expect(text()).toContain('Connected now');
		expect(button('Pair')).toBeDefined();
	});

	it('says what linked servers are in a dialog', async () => {
		mountPage(Page);
		await settle();
		expect(text()).not.toContain("Each keeps a copy of this server's apps");
		labelled('About linked servers').click();
		await settle();
		const dialog = document.querySelector('[role="dialog"]') as HTMLElement;
		expect(dialog.textContent).toContain('Linked servers');
		expect(dialog.textContent).toContain("Each keeps a copy of this server's apps");
		button('Close', dialog).click();
		await settle();
	});

	it("unfolds a server's ID and how it is reached", async () => {
		mountPage(Page);
		await settle();
		const details = labelled('Details of Laptop');
		const facts = document.getElementById(
			details.getAttribute('aria-controls') ?? '',
		) as HTMLElement;
		expect(details.getAttribute('aria-expanded')).toBe('false');
		expect(facts.style.display).toBe('none');
		details.click();
		await settle();
		expect(details.getAttribute('aria-expanded')).toBe('true');
		expect(facts.style.display).not.toBe('none');
		for (const value of ['Lp7tOp0123ab', '192.168.1.30', '47801']) {
			expect(facts.textContent).toContain(value);
		}
	});

	it('says when a server away was last seen, and offers no hand-over to it', async () => {
		vi.spyOn(serverApi, 'devices').mockResolvedValue([{ ...laptop, connected: false }]);
		mountPage(Page);
		await settle();
		// In short, as in a device's Apps dialog.
		expect(text()).toContain(`Last seen: ${formatWhen(laptop.lastSeen, 'en')}`);
		expect(button('Make it the main').disabled).toBe(true);
	});

	it('renames a linked server', async () => {
		vi.spyOn(serverApi, 'devices').mockResolvedValue([{ ...laptop, name: 'Work laptop' }]);
		const rename = vi.spyOn(serverApi, 'renameServer').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		expect(headings('h3')).toEqual(['Work laptop']);
		labelled('Rename Work laptop').click();
		await settle();
		const dialog = document.querySelector('[role="dialog"]') as HTMLElement;
		const input = dialog.querySelector('input') as HTMLInputElement;
		expect(input.value).toBe('Work laptop');
		input.value = 'Travel laptop';
		input.dispatchEvent(new Event('input'));
		await settle();
		button('Save', dialog).click();
		await settle();
		expect(rename).toHaveBeenCalledWith('Server0000000001', 'Travel laptop');
		expect(text()).toContain('Renamed.');
	});

	it('says what deleting a server does', async () => {
		const remove = vi.spyOn(serverApi, 'removeDevice').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		labelled('Delete Laptop').click();
		await settle();
		const dialog = document.querySelector('[role="dialog"]') as HTMLElement;
		expect(dialog.textContent).toContain('Delete Laptop?');
		expect(dialog.textContent).toContain('The server on that computer stops syncing with this one');
		button('Delete', dialog).click();
		await settle();
		expect(remove).toHaveBeenCalledWith('Server0000000001');
		expect(text()).toContain('Deleted');
	});

	it('shows each device once, with its apps', async () => {
		vi.spyOn(serverApi, 'devices').mockResolvedValue([laptop, phone, phoneNotes, desk]);
		mountPage(Page);
		await settle();
		expect(headings('h2')).toEqual(['Linked servers', 'Devices']);
		expect(headings('h3')).toEqual(['Laptop', "Alex's phone", 'Desk']);
		expect(labelled("Apps on Alex's phone: 2, connected now: 1")).not.toBeNull();
		expect(labelled('Apps on Desk: 1')).not.toBeNull();
		expect(text()).toContain('Connected now');
	});

	it('says which server a device is connected through when it is not this one', async () => {
		const away = { ...desk, connected: true, via: ['Laptop'] };
		vi.spyOn(serverApi, 'devices').mockResolvedValue([laptop, away]);
		mountPage(Page);
		await settle();
		const card = [...document.querySelectorAll('h3')]
			.find((h) => h.textContent?.includes('Desk'))
			?.closest('li') as HTMLElement;
		expect(card.textContent).toContain('Connected through Laptop');
		expect(labelled('Apps on Desk: 1, connected now: 1')).not.toBeNull();
		labelled('Apps on Desk: 1, connected now: 1').click();
		await settle();
		expect(document.querySelector('[role="dialog"]')?.textContent).toContain(
			'Connected through Laptop',
		);
	});

	it('lists a device with an app connected first, then the latest seen, not by name', async () => {
		const zeta = { ...desk, id: 'Zeta000000000001', machine: 'Machine000000003' };
		vi.spyOn(serverApi, 'machines').mockResolvedValue([
			{ id: 'Machine000000001', name: "Alex's phone" },
			{ id: 'Machine000000002', name: 'Desk' },
			{ id: 'Machine000000003', name: 'Zeta' },
		]);
		const away = { ...laptop, id: 'Server0000000002', name: 'Annex', connected: false };
		vi.spyOn(serverApi, 'devices').mockResolvedValue([
			away,
			laptop,
			// The phone's app seen last is not connected now; its other app, seen earlier, is.
			{ ...phone, connected: false, lastSeen: '2026-11-12T11:00:00Z' },
			{ ...phoneNotes, connected: false },
			{ ...desk, lastSeen: '2026-11-12T08:00:00Z' },
			{ ...zeta, connected: true, lastSeen: '2026-11-01T10:00:00Z' },
		]);
		mountPage(Page);
		await settle();
		expect(headings('h3')).toEqual(['Laptop', 'Annex', 'Zeta', "Alex's phone", 'Desk']);
	});

	it('says when the first app of a device was paired', async () => {
		vi.spyOn(serverApi, 'devices').mockResolvedValue([phoneNotes, phone]);
		mountPage(Page);
		await settle();
		const tiles = [...document.querySelectorAll('dl > div')].map((e) => e.textContent?.trim());
		expect(tiles).toEqual([
			`Paired${new Intl.DateTimeFormat('en', { dateStyle: 'medium', timeStyle: 'short' }).format(
				new Date(phone.pairedAt),
			)}`,
			expect.stringContaining('Apps'),
		]);
	});

	it("lists a device's apps, and moves one to a device of its own", async () => {
		vi.spyOn(serverApi, 'devices').mockResolvedValue([phone, phoneNotes]);
		const move = vi
			.spyOn(serverApi, 'moveDevice')
			.mockResolvedValue({ machine: 'Machine000000003' });
		mountPage(Page);
		await settle();
		labelled("Apps on Alex's phone: 2, connected now: 1").click();
		await settle();
		const dialog = document.querySelector('[role="dialog"]') as HTMLElement;
		expect(dialog.textContent).toContain("Apps on Alex's phone");
		// No linked servers: no Devices heading; the card's name is an h2, as the dialog's title.
		expect(headings('h2')).toEqual(["Alex's phone", "Apps on Alex's phone"]);
		expect(headings('h3')).toEqual(['Todo', 'notes']);
		// The browser alone: the dialog names the device already.
		expect(dialog.textContent).toContain('Safari (PWA) · Paired');
		expect(dialog.textContent).not.toContain('iPhone Safari');
		// The tooltip without the app, which its tile names; the name for a screen reader with it.
		const group = labelled('Group notes with another device', dialog);
		expect(group.title).toBe('Group with another device');
		group.click();
		await settle();
		const item = [...document.querySelectorAll('.v-list-item')].find(
			(e) => e.textContent?.trim() === 'A device of its own',
		) as HTMLElement;
		item.click();
		await settle();
		expect(move).toHaveBeenCalledWith('Phone00000000002', '');
		expect(noticeState.current?.key).toBe('moved');
	});

	it('disconnects an app of a device everywhere, after a question that names the app', async () => {
		vi.spyOn(serverApi, 'devices').mockResolvedValue([phone, phoneNotes]);
		const remove = vi.spyOn(serverApi, 'removeDevice').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		labelled("Apps on Alex's phone: 2, connected now: 1").click();
		await settle();
		labelled('Disconnect notes').click();
		await settle();
		const question = titled('Disconnect notes?');
		// A main with a subordinate: everywhere only.
		expect(question.textContent).toContain(
			'The app loses access on every server of the family. To sync again, it must pair again.',
		);
		expect(actions(question)).toEqual(['Cancel', 'Disconnect everywhere']);
		button('Disconnect everywhere', question).click();
		await settle();
		expect(remove).toHaveBeenCalledWith('Phone00000000002', 'family');
		expect(noticeState.current?.key).toBe('disconnectedEverywhere');
	});

	it('deletes a device with all its apps everywhere, after a question, and says so', async () => {
		const remove = vi.spyOn(serverApi, 'removeMachine').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		labelled("Delete Alex's phone with all its apps").click();
		await settle();
		const dialog = titled("Delete Alex's phone?");
		expect(dialog.textContent).toContain(
			'Every app on this device loses access on every server of the family.',
		);
		expect(actions(dialog)).toEqual(['Cancel', 'Delete everywhere']);
		button('Delete everywhere', dialog).click();
		await settle();
		expect(remove).toHaveBeenCalledWith('Machine000000001', 'family');
		expect(text()).toContain('Deleted everywhere');
	});

	it('on a main alone, deletes a device and disconnects an app as ever', async () => {
		vi.mocked(serverApi.upstream).mockResolvedValue({ ...asMain, subordinates: 0 });
		vi.spyOn(serverApi, 'devices').mockResolvedValue([phone, phoneNotes]);
		const removeMachine = vi.spyOn(serverApi, 'removeMachine').mockResolvedValue(null);
		const removeDevice = vi.spyOn(serverApi, 'removeDevice').mockResolvedValue(null);
		mountPage(Page);
		await settle();

		labelled("Apps on Alex's phone: 2, connected now: 1").click();
		await settle();
		labelled('Disconnect notes').click();
		await settle();
		const question = titled('Disconnect notes?');
		expect(question.textContent).toContain(
			'The app loses access. To sync again, it must pair again.',
		);
		expect(actions(question)).toEqual(['Cancel', 'Disconnect']);
		button('Disconnect', question).click();
		await settle();
		expect(removeDevice).toHaveBeenCalledWith('Phone00000000002', 'family');
		expect(noticeState.current?.key).toBe('disconnected');
		button('Close', titled("Apps on Alex's phone")).click();
		await settle();

		labelled("Delete Alex's phone with all its apps").click();
		await settle();
		const dialog = titled("Delete Alex's phone?");
		expect(dialog.textContent).toContain(
			'Every app on this device loses access. To sync again, each must pair again.',
		);
		expect(actions(dialog)).toEqual(['Cancel', 'Delete']);
		button('Delete', dialog).click();
		await settle();
		expect(removeMachine).toHaveBeenCalledWith('Machine000000001', 'family');
		expect(document.querySelector('section [role="status"]')?.textContent?.trim()).toBe('Deleted');
	});

	it('renames a device', async () => {
		const rename = vi.spyOn(serverApi, 'renameMachine').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		labelled("Rename Alex's phone").click();
		await settle();
		const dialog = document.querySelector('[role="dialog"]') as HTMLElement;
		const input = dialog.querySelector('input') as HTMLInputElement;
		expect(input.value).toBe("Alex's phone");
		input.value = 'Work phone';
		input.dispatchEvent(new Event('input'));
		await settle();
		button('Save', dialog).click();
		await settle();
		expect(rename).toHaveBeenCalledWith('Machine000000001', 'Work phone');
		expect(text()).toContain('Renamed.');
	});

	it('hands the role of main to a linked server, after a question', async () => {
		const handOver = vi.spyOn(serverApi, 'handOver').mockResolvedValue({ done: true });
		mountPage(Page);
		await settle();
		button('Make it the main').click();
		await settle();
		const dialog = document.querySelector('[role="dialog"]') as HTMLElement;
		expect(dialog.textContent).toContain('Make Laptop the main?');
		expect(dialog.textContent).toContain('Devices follow by themselves, without pairing again.');
		button('Make it the main', dialog).click();
		await settle();
		expect(handOver).toHaveBeenCalledWith('Lp7tOp0123ab');
		expect(text()).toContain('Laptop is the main now; this server syncs through it.');
	});

	it('says when the server to hand the role to is not connected', async () => {
		vi.spyOn(serverApi, 'handOver').mockRejectedValue(new ApiError('notConnected', 'away'));
		mountPage(Page);
		await settle();
		button('Make it the main').click();
		await settle();
		button('Make it the main', document.querySelector('[role="dialog"]') as HTMLElement).click();
		await settle();
		expect(text()).toContain('That server is not connected now.');
	});

	it('shows a server that has not announced itself by its name alone', async () => {
		vi.spyOn(serverApi, 'devices').mockResolvedValue([
			{ ...laptop, connected: false, server: undefined },
		]);
		mountPage(Page);
		await settle();
		expect(headings('h3')).toEqual(['Laptop']);
		expect(text()).toContain('Not connected yet');
		expect(button('Make it the main')).toBeUndefined();
		expect(labelled('Details of Laptop')).toBeNull();
		expect(labelled('Rename Laptop')).toBeNull();
		expect(labelled('Delete Laptop')).not.toBeNull();
	});

	/** Opens Pair a device, whose codes each last 10 minutes from when they are issued. */
	async function openPair() {
		const spy = vi.spyOn(serverApi, 'issuePairing').mockImplementation(async () => ({
			code: `wsrv1.own-code-${spy.mock.calls.length}`,
			expiresAt: new Date(Date.now() + 600_000).toISOString(),
			qr: `data:image/png;base64,${spy.mock.calls.length}`,
		}));
		vi.spyOn(serverApi, 'refusals').mockResolvedValue([]);
		mountPage(Page);
		await settle();
		button('Pair').click();
		await settle();
		const dialog = document.querySelector('[role="dialog"]') as HTMLElement;
		return { dialog, spy, issue: () => spy.mock.calls.length };
	}

	it('pairs a device in a dialog: the time left over the QR code, the buttons under it', async () => {
		const writeText = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue();
		const { dialog, issue } = await openPair();
		expect(dialog.querySelector('h2')?.textContent?.trim()).toBe('Pair a device');
		expect(issue()).toBe(1);
		// No text of the code: Copy the code puts it on the clipboard.
		expect(dialog.querySelector('textarea')).toBeNull();
		// The device's field, comfortable and outlined, with no hint under it.
		const field = dialog.querySelector(
			'.v-select.v-input--density-comfortable .v-field--variant-outlined',
		) as HTMLElement;
		expect(field.querySelector('label')?.textContent?.trim()).toBe('Device group');
		const qr = dialog.querySelector('img') as HTMLImageElement;
		expect(qr.alt).toBe('The pairing code as a QR code');
		expect(
			[...(qr.parentElement as HTMLElement).children].map((e) =>
				e === qr ? 'QR' : e.textContent?.trim(),
			),
		).toEqual([
			expect.stringMatching(/^Valid for \d+:\d\d$/),
			'QR',
			'Copy the code',
			'Get a new code',
		]);

		// Copied: the button says so with a check mark for 3 seconds, and a
		// screen reader hears it; no line under the buttons.
		vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
		button('Copy the code', dialog).click();
		await flushPromises();
		expect(writeText).toHaveBeenCalledWith('wsrv1.own-code-1');
		expect(button('Copy the code', dialog)).toBeUndefined();
		expect(button('Copied', dialog)).toBeDefined();
		const said = (): string[] =>
			[...dialog.querySelectorAll('[role="status"]')].map((e) => e.textContent?.trim() ?? '');
		expect(said()).toEqual(['Copied.', '']);
		vi.advanceTimersByTime(2999);
		await flushPromises();
		expect(button('Copied', dialog)).toBeDefined();
		vi.advanceTimersByTime(1);
		await flushPromises();
		expect(button('Copy the code', dialog)).toBeDefined();
		expect(said()).toEqual(['', '']);

		// A new code is not the one copied.
		button('Copy the code', dialog).click();
		await flushPromises();
		button('Get a new code', dialog).click();
		await flushPromises();
		expect(issue()).toBe(2);
		expect(button('Copy the code', dialog)).toBeDefined();
		vi.useRealTimers();

		writeText.mockRejectedValueOnce(new DOMException('denied', 'NotAllowedError'));
		button('Copy the code', dialog).click();
		await settle();
		expect(dialog.textContent).toContain(
			'Could not copy the code. Try again, or scan the QR code.',
		);

		button('Get a new code', dialog).click();
		await settle();
		expect(issue()).toBe(3);
	});

	it('renews the code by itself as it runs out, and says so when it cannot', async () => {
		vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
		const { dialog, spy, issue } = await openPair();
		const qr = (): string | undefined =>
			dialog.querySelector('img')?.getAttribute('src') ?? undefined;
		expect(qr()).toBe('data:image/png;base64,1');

		vi.advanceTimersByTime(600_000);
		await settle();
		expect(issue()).toBe(2);
		expect(qr()).toBe('data:image/png;base64,2');
		expect(dialog.textContent).toContain('Valid for 10:00');
		expect(dialog.textContent).not.toContain('The code has expired.');

		// Renewing failed: the code that ran out leaves, and the error is said.
		spy.mockRejectedValueOnce(new ApiError('network', ''));
		vi.advanceTimersByTime(600_000);
		await settle();
		expect(qr()).toBeUndefined();
		expect(button('Copy the code', dialog)).toBeUndefined();
		expect(dialog.textContent).toContain('The code has expired. Press “Get a new code”.');
		expect(dialog.textContent).toContain('Connection to the server failed.');
		button('Get a new code', dialog).click();
		await settle();
		expect(qr()).toBe('data:image/png;base64,4');
	});
});

describe('DevicesSection on a subordinate', () => {
	beforeEach(() => {
		vi.spyOn(serverApi, 'upstream').mockResolvedValue({
			linked: true,
			name: 'Desk',
			serverId: 'MainServer01',
			connected: true,
			halted: false,
			apps: ['todo'],
			subordinates: 0,
			term: 0,
		});
		vi.spyOn(serverApi, 'devices').mockResolvedValue([]);
	});

	it("pairs a device itself, as a main does, for one of the family's devices", async () => {
		const issue = vi.spyOn(serverApi, 'issuePairing').mockImplementation(async (machine = '') => ({
			code: `wsrv1.laptop-code-${machine}`,
			expiresAt: new Date(Date.now() + 600_000).toISOString(),
			qr: `data:image/png;base64,${issue.mock.calls.length}`,
		}));
		vi.spyOn(serverApi, 'refusals').mockResolvedValue([]);
		mountPage(Page);
		await settle();
		expect(labelled('Pair a device')).toBe(button('Pair'));
		expect(issue).not.toHaveBeenCalled();

		button('Pair').click();
		await settle();
		const dialog = document.querySelector('[role="dialog"]') as HTMLElement;
		expect(dialog.querySelector('h2')?.textContent?.trim()).toBe('Pair a device');
		expect(issue.mock.calls).toEqual([['']]);
		expect(dialog.querySelector('img')?.getAttribute('src')).toBe('data:image/png;base64,1');

		// The family's devices, which this server holds as the main does.
		const field = dialog.querySelector('.v-select .v-field') as HTMLElement;
		expect(field.querySelector('label')?.textContent?.trim()).toBe('Device group');
		field.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
		await settle();
		const items = [...document.querySelectorAll<HTMLElement>('.v-list-item')];
		expect(items.map((item) => item.textContent?.trim())).toEqual([
			'A new device',
			"Alex's phone",
			'Desk',
		]);
		items.find((item) => item.textContent?.trim() === 'Desk')?.click();
		await settle();
		expect(issue.mock.calls).toEqual([[''], ['Machine000000002']]);
		expect(dialog.querySelector('img')?.getAttribute('src')).toBe('data:image/png;base64,2');
	});

	it("shows the family's devices, and its servers, the main first, with no way to change them", async () => {
		vi.spyOn(serverApi, 'upstream').mockResolvedValue({
			linked: true,
			name: 'Desk',
			serverId: 'MainServer01',
			hosts: ['main.local', '192.168.1.10'],
			port: 47801,
			linkedAt: '2026-11-11T09:00:00Z',
			connected: true,
			halted: false,
			apps: ['todo'],
			subordinates: 0,
			term: 0,
		});
		vi.spyOn(serverApi, 'devices').mockResolvedValue([laptop, phone]);
		mountPage(Page);
		await settle();
		expect(headings('h2')).toContain('Servers of the family');
		expect(labelled('About the servers of the family')).not.toBeNull();
		expect(headings('h3')).toEqual(['Desk', 'Laptop', "Alex's phone"]);

		const [main, other] = [...document.querySelectorAll('h3')].map(
			(heading) => heading.closest('li') as HTMLElement,
		);
		expect(main.textContent).toContain('Main server · linked');
		expect(main.textContent).toContain('Connected now');
		button('Details', main).click();
		await settle();
		expect(main.textContent).toContain('MainServer01');
		expect(main.textContent).toContain('main.local');
		expect(main.textContent).toContain('47801');

		for (const [card, name] of [
			[main, 'Desk'],
			[other, 'Laptop'],
		] as const) {
			expect(labelled(`Rename ${name}`, card)).toBeNull();
			expect(labelled(`Delete ${name}`, card)).toBeNull();
			expect(button('Make it the main', card)).toBeUndefined();
			expect(button('Details', card)).toBeDefined();
		}
	});

	it('says the main is not connected while the link is down', async () => {
		vi.spyOn(serverApi, 'upstream').mockResolvedValue({
			linked: true,
			name: 'Desk',
			serverId: 'MainServer01',
			connected: false,
			halted: false,
			apps: [],
			subordinates: 0,
			term: 0,
		});
		mountPage(Page);
		await settle();
		expect(headings('h3')).toEqual(['Desk']);
		const main = document.querySelector('h3')?.closest('li') as HTMLElement;
		expect(main.textContent).toContain('Main server');
		expect(main.textContent).toContain('Not connected');
	});

	it("says that the family's servers are changed on the main's page when it refuses", async () => {
		// The link not read: shown as a main, with Delete on the servers.
		vi.spyOn(serverApi, 'upstream').mockRejectedValue(new ApiError('network', ''));
		vi.spyOn(serverApi, 'devices').mockResolvedValue([laptop]);
		vi.spyOn(serverApi, 'removeDevice').mockRejectedValue(
			new ApiError('notMain', 'a server of the family is removed on the main'),
		);
		mountPage(Page);
		await settle();
		labelled('Delete Laptop').click();
		await settle();
		button('Delete', document.querySelector('[role="dialog"]') as HTMLElement).click();
		await settle();
		expect(text()).toContain(
			"The servers of the family are renamed and deleted on the main server's page.",
		);
		expect(headings('h3')).toEqual(['Laptop']);
	});

	it('deletes a device only on this server, which stops admitting it, or everywhere', async () => {
		vi.spyOn(serverApi, 'devices').mockResolvedValue([phone, desk]);
		const remove = vi.spyOn(serverApi, 'removeMachine').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		labelled("Delete Alex's phone with all its apps").click();
		await settle();
		const dialog = titled("Delete Alex's phone?");
		expect(dialog.textContent).toContain(
			'Only on this server: this server stops admitting the device, and the other servers of the family keep it.',
		);
		expect(dialog.textContent).toContain(
			'Delete everywhere: every app on it loses access on every server of the family',
		);
		expect(actions(dialog)).toEqual(['Cancel', 'Only on this server', 'Delete everywhere']);
		button('Only on this server', dialog).click();
		await settle();
		expect(remove).toHaveBeenCalledWith('Machine000000001', 'here');
		expect(text()).toContain('Deleted on this server');

		labelled('Delete Desk with all its apps').click();
		await settle();
		button('Delete everywhere', titled('Delete Desk?')).click();
		await settle();
		expect(remove).toHaveBeenLastCalledWith('Machine000000002', 'family');
		expect(text()).toContain('Deleted everywhere');
	});

	it('disconnects an app of a device only on this server, or everywhere', async () => {
		vi.spyOn(serverApi, 'devices').mockResolvedValue([phone, phoneNotes]);
		const remove = vi.spyOn(serverApi, 'removeDevice').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		labelled("Apps on Alex's phone: 2, connected now: 1").click();
		await settle();
		labelled('Disconnect notes').click();
		await settle();
		const question = titled('Disconnect notes?');
		expect(question.textContent).toContain(
			'Only on this server: this server stops admitting the app on this device',
		);
		expect(actions(question)).toEqual(['Cancel', 'Only on this server', 'Disconnect everywhere']);
		button('Only on this server', question).click();
		await settle();
		expect(remove).toHaveBeenCalledWith('Phone00000000002', 'here');
		expect(noticeState.current?.key).toBe('disconnectedHere');
		resetNotices();

		labelled('Disconnect Todo').click();
		await settle();
		button('Disconnect everywhere', titled('Disconnect Todo?')).click();
		await settle();
		expect(remove).toHaveBeenLastCalledWith('Phone00000000001', 'family');
		expect(noticeState.current?.key).toBe('disconnectedEverywhere');
	});

	it('cancels a deletion with Cancel, the first button', async () => {
		vi.spyOn(serverApi, 'devices').mockResolvedValue([phone]);
		const remove = vi.spyOn(serverApi, 'removeMachine').mockResolvedValue(null);
		mountPage(Page);
		await settle();
		labelled("Delete Alex's phone with all its apps").click();
		await settle();
		button('Cancel', titled("Delete Alex's phone?")).click();
		await settle();
		expect(remove).not.toHaveBeenCalled();
	});
});
