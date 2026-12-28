import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test, type Browser, type Page } from '@playwright/test';
import './harness.js';
import { SCRATCH, Server, buildServer } from './servers.js';

/**
 * Devices and the server's folder: one program, on the same ports, opens one
 * server's folder and then another's. A device syncs with the server it is
 * paired with, wherever that one's folder is, and with no other.
 */

let server: Server;
let tmp = '';

test.beforeAll(async () => {
	// Building the server with Go takes a while on a cold cache.
	test.setTimeout(180_000);
	mkdirSync(SCRATCH, { recursive: true });
	tmp = mkdtempSync(join(SCRATCH, 'client-e2e-folder-'));
	server = await Server.start(buildServer(tmp), join(tmp, 'desk'));
});

test.afterAll(async () => {
	await server?.stop();
	rmSync(tmp, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
});

/** The notes in the document of the server in the folder `name`. */
function notesIn(name: string): string[] {
	const path = join(tmp, name, 'WSSData', 'apps', 'todo', 'data.json');

	return existsSync(path)
		? (JSON.parse(readFileSync(path, 'utf8')) as { notes: string[] }).notes
		: [];
}

/** Does `action` with the folder `name`, as the page would, and waits until its server is back. */
async function changeFolder(name: string, action: 'open' | 'new' | 'move'): Promise<void> {
	const path = join(tmp, name);
	const { folder, verdict } = (await server.api(
		'GET',
		`/api/data-dir?path=${encodeURIComponent(path)}`,
	)) as { folder: string; verdict: string };
	await server.api('PUT', '/api/data-dir', { path, verdict, action });
	const opened = async (): Promise<string> => {
		try {
			return ((await server.api('GET', '/api/status')) as { dataDir: string }).dataDir;
		} catch {
			return ''; // restarting
		}
	};
	await expect.poll(opened, { timeout: 20_000 }).toBe(folder);
}

async function openDevice(browser: Browser, notes: string[]): Promise<Page> {
	const context = await browser.newContext();
	const page = await context.newPage();
	await page.goto('/e2e/page/index.html');
	await page.waitForSelector('body[data-ready="true"]', { state: 'attached' });
	await page.evaluate((initial) => {
		window.device = window.harness.createDevice(initial);
	}, notes);

	return page;
}

const pair = (page: Page, code: string): Promise<string> =>
	page.evaluate((c) => window.device.pair(c), code);
const add = (page: Page, note: string): Promise<void> =>
	page.evaluate((n) => window.device.add(n), note);
const reconnect = (page: Page): Promise<void> => page.evaluate(() => window.device.reconnect());
const stateOf = (page: Page) =>
	page.evaluate(() => ({
		status: window.device.state.status,
		error: window.device.state.error,
		notes: window.device.state.notes,
		paired: localStorage.getItem('e2e.server') !== null,
	}));
const connected = async (page: Page): Promise<boolean> =>
	(await stateOf(page)).status === 'connected';

test("a device stays with its own server while another's folder is open, and after a move", async ({
	browser,
}) => {
	test.setTimeout(180_000);
	const mine = await openDevice(browser, ['mine']);
	expect(await pair(mine, await server.pairingCode())).toBe('paired');
	await expect.poll(() => notesIn('desk'), { timeout: 15_000 }).toEqual(['mine']);

	// Another server on the same ports, with a device of its own.
	await changeFolder('attic', 'new');
	const other = await openDevice(browser, ['other']);
	expect(await pair(other, await server.pairingCode())).toBe('paired');
	await expect.poll(() => notesIn('attic'), { timeout: 15_000 }).toEqual(['other']);

	// The first device finds nobody there: it keeps its pairing and its edits.
	await add(mine, 'written while away');
	await reconnect(mine);
	await expect.poll(() => connected(mine)).toBe(false);
	// Past its first tries to connect.
	await mine.waitForTimeout(8_000);
	expect(await stateOf(mine)).toMatchObject({
		notes: ['mine', 'written while away'],
		paired: true,
	});
	expect(await connected(mine)).toBe(false);
	expect(notesIn('attic')).toEqual(['other']);
	expect(await server.api('GET', '/api/devices')).toHaveLength(1);
	expect(await connected(other)).toBe(true);

	// Its server is back: it comes back too, by itself, and brings the edit.
	await changeFolder('desk', 'open');
	await expect
		.poll(() => notesIn('desk'), { timeout: 60_000 })
		.toEqual(['mine', 'written while away']);
	expect(await connected(mine)).toBe(true);
	expect((await stateOf(mine)).notes).not.toContain('other');
	expect(notesIn('attic')).toEqual(['other']);

	// The server moves: the device goes on without a new code.
	await changeFolder('moved', 'move');
	await add(mine, 'after the move');
	await expect
		.poll(() => notesIn('moved'), { timeout: 60_000 })
		.toEqual(['after the move', 'mine', 'written while away']);
	expect(await connected(mine)).toBe(true);
	expect(existsSync(join(tmp, 'desk', 'WSSData'))).toBe(false);
});
