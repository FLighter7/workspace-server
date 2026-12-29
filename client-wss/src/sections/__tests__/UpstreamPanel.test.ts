// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h } from 'vue';
import { ApiError, serverApi } from '@/api/client';
import type { Status, UpstreamStatus } from '@/api/types';
import ConfirmDialog from '@/components/ConfirmDialog.vue';
import NotificationCenter from '@/components/NotificationCenter.vue';
import { resetNotices } from '@/composables/useNotify';
import { mountPage, settle } from '@/testing/mountPage';
import ServerSection from '../ServerSection.vue';

// The camera: a stand-in that hands the test the function it calls with
// every code it reads.
const camera = vi.hoisted(() => ({
	decode: null as ((result: { data: string }) => void) | null,
	destroyed: 0,
}));
vi.mock('qr-scanner', () => ({
	default: class {
		constructor(_video: HTMLVideoElement, decode: (result: { data: string }) => void) {
			camera.decode = decode;
		}
		start(): Promise<void> {
			return Promise.resolve();
		}
		destroy(): void {
			camera.destroyed++;
		}
	},
}));

/**
 * The Server section, which polls the link and shows it (a row on a main, the
 * panel on a subordinate), with the page's one question and notification
 * centre, as App.vue holds them.
 */
const Page = defineComponent({
	render: () => h('main', [h(ServerSection), h(ConfirmDialog), h(NotificationCenter)]),
});

const status: Status = {
	name: 'Laptop',
	serverId: 'LaptopServer',
	mdnsName: 'abc.local',
	mdnsRunning: true,
	listening: true,
	addresses: ['192.168.1.3'],
	udpPort: 47800,
	httpPort: 47801,
	program: '',
	dataDir: 'C:\\ws\\WSSData',
	suggested: '',
	dataFree: null,
	mainServer: true,
	autostart: { unavailable: '', on: false, program: '', folder: '', other: false, error: '' },
	lastError: '',
	role: 'main',
	term: 0,
	folderPicker: false,
};

const asMain: UpstreamStatus = {
	linked: false,
	connected: false,
	halted: false,
	apps: [],
	subordinates: 0,
	term: 0,
};

const linked: UpstreamStatus = {
	linked: true,
	serverId: 'MainServer01',
	name: 'Desk',
	hosts: ['192.168.1.10'],
	linkedAt: '2026-11-12T09:00:00Z',
	connected: true,
	halted: false,
	lastSync: '2026-11-12T09:05:00Z',
	apps: ['notes', 'todo'],
	devices: 2,
	subordinates: 0,
	term: 0,
};

const text = (): string => document.body.textContent ?? '';

/** The link's section, on a subordinate. */
const panel = (): HTMLElement | null =>
	document.getElementById('upstream-h')?.closest('section') ?? null;

/** The Resume button of a stopped app, found by its accessible name. */
const resumeButton = (app: string): HTMLButtonElement | null =>
	document.querySelector(`button[aria-label="Resume ${app}"]`);

const button = (label: string, within: ParentNode = document): HTMLButtonElement =>
	[...within.querySelectorAll('button')].find(
		(b) => b.textContent?.trim() === label,
	) as HTMLButtonElement;

/** The dialog on top: the last one open. */
const dialog = (): HTMLElement =>
	[...document.querySelectorAll<HTMLElement>('[role="dialog"].v-overlay--active')].at(
		-1,
	) as HTMLElement;

/** Opens the link's dialog from its row, as a keyboard user would, the button focused. */
async function openLink(): Promise<void> {
	button('Link…').focus();
	button('Link…').click();
	await settle();
}

async function paste(code: string): Promise<void> {
	const field = document.querySelector('textarea') as HTMLTextAreaElement;
	field.value = code;
	field.dispatchEvent(new Event('input'));
	await settle();
	field.closest('form')?.dispatchEvent(new Event('submit'));
	await settle();
	await settle();
}

let upstream: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
	camera.decode = null;
	camera.destroyed = 0;
	vi.spyOn(serverApi, 'status').mockResolvedValue(status);
	upstream = vi.spyOn(serverApi, 'upstream').mockResolvedValue(asMain);
});

afterEach(() => {
	vi.restoreAllMocks();
	resetNotices();
	document.body.innerHTML = '';
});

describe('The link on a main', () => {
	it('links by a pasted code in a dialog, then shows the link in its section', async () => {
		const link = vi.spyOn(serverApi, 'link').mockResolvedValue(linked);
		mountPage(Page);
		await settle();
		expect(text()).toContain('None: this server is a main, and devices pair with it.');
		expect(panel()).toBeNull();

		await openLink();
		expect(dialog().textContent).toContain('Link to a main server');
		expect(dialog().textContent).toContain('Nothing is deleted.');

		upstream.mockResolvedValue(linked);
		await paste('  wsrv1.code  ');
		expect(link).toHaveBeenCalledWith('wsrv1.code');
		expect(text()).toContain('Linked to Desk.');
		expect(document.querySelector('.v-overlay--active textarea')).toBeNull();
		expect(panel()?.textContent).toContain('MainServer01');
		expect(panel()?.textContent).toContain('Connected');
		expect([...(panel()?.querySelectorAll('code') ?? [])].map((c) => c.textContent)).toContain(
			'todo',
		);
		expect(text()).toContain('Subordinate server');
		expect(button('Link…')).toBeUndefined();
		// The row that opened the dialog went with the link: its section has the focus.
		expect(document.activeElement?.id).toBe('upstream-h');
	});

	it("says why the main refused, with the server's detail", async () => {
		vi.spyOn(serverApi, 'link').mockRejectedValue(
			new ApiError('upstream', 'used (badSecret)', 'badSecret'),
		);
		mountPage(Page);
		await settle();
		await openLink();
		await paste('wsrv1.code');
		expect(dialog().textContent).toContain(
			'The code is used or has expired. Get a new code from the main. (used (badSecret))',
		);
		expect(document.querySelector('textarea')).not.toBeNull();
	});

	it('links by a code the camera reads, and stops the camera', async () => {
		const link = vi.spyOn(serverApi, 'link').mockResolvedValue(linked);
		mountPage(Page);
		await settle();
		await openLink();
		button('Scan with the camera', dialog()).click();
		await settle();
		expect(button('Stop the camera', dialog()).getAttribute('aria-pressed')).toBe('true');
		expect(dialog().textContent).toContain("Hold the main's QR code in front of the camera.");

		upstream.mockResolvedValue(linked);
		camera.decode?.({ data: 'wsrv1.scanned' });
		camera.decode?.({ data: 'wsrv1.scanned' }); // the next frame, while linking
		await settle();
		await settle();
		expect(link).toHaveBeenCalledTimes(1);
		expect(link).toHaveBeenCalledWith('wsrv1.scanned');
		expect(camera.destroyed).toBe(1);
		expect(text()).toContain('Linked to Desk.');
	});

	it('stops the camera when the dialog closes', async () => {
		mountPage(Page);
		await settle();
		await openLink();
		button('Scan with the camera', dialog()).click();
		await settle();
		button('Cancel', dialog()).click();
		await settle();
		expect(camera.destroyed).toBe(1);
	});

	it('offers no link while other servers are linked to this one', async () => {
		upstream.mockResolvedValue({ ...asMain, subordinates: 1 });
		mountPage(Page);
		await settle();
		expect(text()).toContain('Other servers are linked to this one');
		expect(button('Link…')).toBeUndefined();
	});

	it('names the servers it waits for after it took the role of main over', async () => {
		upstream.mockResolvedValue({
			...asMain,
			subordinates: 2,
			term: 1,
			waiting: [{ serverId: 'MainServer01', name: 'Desk' }],
		});
		mountPage(Page);
		await settle();
		expect(text()).toContain('This server took over as the main.');
		expect(text()).toContain('Desk');
		expect(text()).toContain('A server that is gone for good can be removed under Devices.');
	});
});

describe('Making this server the main', () => {
	it('asks, then switches while the main is reachable', async () => {
		upstream.mockResolvedValue(linked);
		const promote = vi.spyOn(serverApi, 'promote').mockResolvedValue({ followed: true });
		mountPage(Page);
		await settle();

		button('Make this server the main').click();
		await settle();
		expect(dialog().textContent).toContain('Make this server the main?');
		expect(dialog().textContent).toContain('Devices follow by themselves, without pairing again.');
		// A main serves the whole family: what was deleted only here comes back.
		expect(dialog().textContent).toContain(
			'what was deleted only on this server comes back, since a main serves the whole family.',
		);
		button('Cancel', dialog()).click();
		await settle();
		expect(promote).not.toHaveBeenCalled();

		button('Make this server the main').click();
		await settle();
		upstream.mockResolvedValue({ ...asMain, subordinates: 1, term: 1 });
		button('Make it the main', dialog()).click();
		await settle();
		expect(promote).toHaveBeenCalledWith(false);
		expect(text()).toContain('This server is the main now, and Desk syncs through it.');
		// The link ended with it, and its section: the section's heading has the focus.
		expect(panel()).toBeNull();
		expect(text()).toContain('Main server');
		expect(document.activeElement?.id).toBe('server-h');
	});

	it('asks again, saying what happens next, when the main turns out to be away', async () => {
		upstream.mockResolvedValue(linked);
		const promote = vi
			.spyOn(serverApi, 'promote')
			.mockRejectedValueOnce(new ApiError('upstream', 'away', 'unreachable'))
			.mockResolvedValueOnce({ followed: false });
		mountPage(Page);
		await settle();

		button('Make this server the main').click();
		await settle();
		button('Make it the main', dialog()).click();
		await settle();
		expect(dialog().textContent).toContain(
			'Desk is out of reach. Make this server the main anyway?',
		);
		expect(dialog().textContent).toContain('both act as main until they meet');
		expect(dialog().textContent).toContain('a device chooses which copy to keep');
		expect(dialog().textContent).not.toContain('nothing is lost');
		expect(dialog().textContent).toContain('the old main steps down by itself');
		expect(dialog().textContent).toContain(
			'What was deleted only on this server comes back, since a main serves the whole family.',
		);
		button('Make it the main anyway', dialog()).click();
		await settle();
		expect(promote.mock.calls).toEqual([[false], [true]]);
		expect(text()).toContain('The old main steps down when the two meet');
	});

	it('goes straight to the forced question while the main is out of reach', async () => {
		upstream.mockResolvedValue({ ...linked, connected: false });
		const promote = vi.spyOn(serverApi, 'promote').mockResolvedValue({ followed: false });
		mountPage(Page);
		await settle();

		button('Make this server the main').click();
		await settle();
		expect(dialog().textContent).toContain('Desk is out of reach.');
		button('Cancel', dialog()).click();
		await settle();
		expect(promote).not.toHaveBeenCalled();
	});

	it('says when the documents are not the same yet', async () => {
		upstream.mockResolvedValue(linked);
		vi.spyOn(serverApi, 'promote').mockRejectedValue(new ApiError('notInStep', 'not yet'));
		mountPage(Page);
		await settle();
		button('Make this server the main').click();
		await settle();
		button('Make it the main', dialog()).click();
		await settle();
		expect(panel()?.textContent).toContain(
			'The files are not yet the same on this server and the main.',
		);
	});

	it('says when an app diverged from the main', async () => {
		upstream.mockResolvedValue(linked);
		vi.spyOn(serverApi, 'promote').mockRejectedValue(new ApiError('diverged', 'diverged'));
		mountPage(Page);
		await settle();
		button('Make this server the main').click();
		await settle();
		button('Make it the main', dialog()).click();
		await settle();
		expect(panel()?.textContent).toContain(
			'Choose on a device which copy to keep, then try again.',
		);
	});

	it('says that it looks for the new main when its main stepped down', async () => {
		upstream.mockResolvedValue({ ...linked, connected: false, reason: 'mainSteppedDown' });
		mountPage(Page);
		await settle();
		expect(text()).toContain('Looking for the new main');
		expect(text()).toContain('The main handed its role to another server.');
	});
});

describe('The link on a subordinate', () => {
	it('shows a halted link, the stopped apps and that a restart resumes them', async () => {
		upstream.mockResolvedValue({
			...linked,
			connected: false,
			halted: true,
			reason: 'badToken',
			apps: ['notes'],
			stopped: ['todo'],
		});
		mountPage(Page);
		await settle();
		expect(text()).toContain('Stopped');
		expect(text()).toContain('The main removed this server.');
		expect(text()).toContain('Stopped apps');
		expect(text()).toContain('A restart of this server resumes them.');
		// A halted link syncs nothing, so it resumes nothing either.
		expect(resumeButton('todo')).toBeNull();
		expect(text()).not.toContain('“Resume”');
		expect(button('Unlink')).toBeDefined();
	});

	it('resumes an app the write guard stopped, at once and without a question', async () => {
		upstream.mockResolvedValue({ ...linked, apps: ['notes'], stopped: ['todo', 'work'] });
		const resume = vi
			.spyOn(serverApi, 'resume')
			.mockResolvedValue({ ...linked, apps: ['notes', 'todo'], stopped: ['work'] });
		mountPage(Page);
		await settle();
		expect(text()).toContain('Stopped apps');
		expect(text()).toContain(
			'“Resume” syncs an app with the main again at once; a restart of this server resumes them all.',
		);
		expect(resumeButton('todo')?.textContent?.trim()).toBe('Resume');
		expect(resumeButton('work')).not.toBeNull();

		resumeButton('todo')?.focus();
		resumeButton('todo')?.click();
		await settle();
		expect(resume).toHaveBeenCalledWith('todo');
		expect(document.querySelector('[role="dialog"].v-overlay--active')).toBeNull();
		expect(text()).toContain('todo syncs with the main again.');
		expect(resumeButton('todo')).toBeNull();
		expect(resumeButton('work')).not.toBeNull();
		// The button went with its row.
		expect(document.activeElement?.id).toBe('upstream-h');
	});

	it('says that a resumed app syncs once the main is in reach', async () => {
		upstream.mockResolvedValue({ ...linked, connected: false, stopped: ['todo'] });
		vi.spyOn(serverApi, 'resume').mockResolvedValue({ ...linked, connected: false });
		mountPage(Page);
		await settle();
		resumeButton('todo')?.click();
		await settle();
		expect(text()).toContain('todo syncs with the main again as soon as the main is in reach.');
		expect(text()).not.toContain('Stopped apps');
	});

	it('says why a resume failed, and shows the list as it is now', async () => {
		upstream.mockResolvedValue({ ...linked, stopped: ['todo'] });
		vi.spyOn(serverApi, 'resume').mockRejectedValue(
			new ApiError('notStopped', 'the write guard has not stopped this app'),
		);
		mountPage(Page);
		await settle();
		upstream.mockResolvedValue(linked); // resumed meanwhile, by a restart
		resumeButton('todo')?.focus();
		resumeButton('todo')?.click();
		await settle();
		expect(text()).toContain(
			'That app is not stopped any more. (the write guard has not stopped this app)',
		);
		expect(text()).not.toContain('Stopped apps');
		expect(document.activeElement?.id).toBe('upstream-h');
	});

	it('names the halt when the link halted before the press', async () => {
		upstream.mockResolvedValue({ ...linked, stopped: ['todo'] });
		vi.spyOn(serverApi, 'resume').mockRejectedValue(
			new ApiError('upstream', 'removed (badToken)', 'badToken'),
		);
		mountPage(Page);
		await settle();
		resumeButton('todo')?.click();
		await settle();
		expect(text()).toContain('The main removed this server. Unlink it;');
	});

	it('lists the apps waiting for a choice and those the quota holds, saying what to do', async () => {
		upstream.mockResolvedValue({
			...linked,
			apps: ['notes'],
			diverged: ['todo'],
			failing: { photos: 'quota', other: 'something' },
		});
		mountPage(Page);
		await settle();
		expect(text()).toContain('Waiting for a choice');
		expect(text()).toContain('until you choose on a device which copy to keep');
		expect(text()).toContain('Held by the quota');
		expect(text()).toContain('Raise their quota under Apps');
		const listed = [...(panel()?.querySelectorAll('dd code') ?? [])].map((c) => c.textContent);
		// The main's id, then the apps synced, waiting and held.
		expect(listed).toEqual(['MainServer01', 'notes', 'todo', 'photos']);
	});

	it('says that a main out of reach is retried', async () => {
		upstream.mockResolvedValue({ ...linked, connected: false, lastSync: undefined });
		mountPage(Page);
		await settle();
		expect(text()).toContain('Not connected');
		expect(text()).toContain('The main is out of reach now.');
		expect(text()).toContain('Not yet');
	});

	it('unlinks after a question that says the data stays', async () => {
		upstream.mockResolvedValue(linked);
		const unlink = vi.spyOn(serverApi, 'unlink').mockResolvedValue({ forgotten: true });
		mountPage(Page);
		await settle();

		button('Unlink').click();
		await settle();
		expect(dialog().textContent).toContain('Unlink from Desk?');
		expect(dialog().textContent).toContain('No data is deleted');
		button('Cancel', dialog()).click();
		await settle();
		expect(unlink).not.toHaveBeenCalled();

		button('Unlink').click();
		await settle();
		upstream.mockResolvedValue(asMain);
		button('Unlink', dialog()).click();
		await settle();
		expect(unlink).toHaveBeenCalledTimes(1);
		expect(text()).toContain('Unlinked. This server is a main again.');
		expect(panel()).toBeNull();
		expect(button('Link…')).toBeDefined();
		expect(document.activeElement?.id).toBe('server-h');
	});

	it('says when the main could not be told', async () => {
		upstream.mockResolvedValue(linked);
		vi.spyOn(serverApi, 'unlink').mockResolvedValue({ forgotten: false });
		mountPage(Page);
		await settle();
		button('Unlink').click();
		await settle();
		upstream.mockResolvedValue(asMain);
		button('Unlink', dialog()).click();
		await settle();
		expect(text()).toContain("remove it on the main's page, under Devices.");
	});
});
