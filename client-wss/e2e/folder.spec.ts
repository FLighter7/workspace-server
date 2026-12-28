import { createSocket, type Socket } from 'node:dgram';
import { existsSync, mkdirSync, mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test, type Browser, type Page } from '@playwright/test';
import { expectNoCspViolations, nav, openPage } from './harness';
import { buildServer, freePorts, SCRATCH, Server } from './servers';

/**
 * The server's folder, chosen on the page: real servers in a real browser,
 * their folders under the repository's tmp/.
 */

const SHOTS = join(SCRATCH, 'reports', 'folder');
let binary = '';
let tmp = '';
let server: Server | null = null;

test.beforeAll(() => {
	// Building the server with Go takes a while on a cold cache.
	test.setTimeout(180_000);
	mkdirSync(SCRATCH, { recursive: true });
	mkdirSync(SHOTS, { recursive: true });
	tmp = mkdtempSync(join(SCRATCH, 'folder-e2e-'));
	binary = buildServer(tmp);
});

test.afterEach(async () => {
	await server?.stop();
	server = null;
});

test.afterAll(() => {
	rmSync(tmp, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
});

/** A stopped server in `dir`, with todo's document `body`; it runs on ports of its own. */
async function putServer(dir: string, name: string, body: string) {
	const { udpPort, httpPort } = await freePorts();
	mkdirSync(join(dir, 'WSSData', 'settings'), { recursive: true });
	// dev: the tests' server is a development build, which opens no other.
	const config = { name, udpPort, httpPort, dev: true };
	writeFileSync(join(dir, 'WSSData', 'settings', 'config.json'), JSON.stringify(config));
	mkdirSync(join(dir, 'WSSData', 'apps', 'todo'), { recursive: true });
	writeFileSync(join(dir, 'WSSData', 'apps', 'todo', 'data.json'), body);

	return { dir, name, udpPort, httpPort, base: `http://localhost:${httpPort}` };
}

/** Names `path` in the folder's dialog, which the button `open` opens, and goes on. */
async function enterFolder(page: Page, open: string, path: string): Promise<void> {
	await page.getByRole('button', { name: open }).click();
	const field = page.getByRole('dialog', { name: open }).getByRole('textbox', { name: 'Folder' });
	await expect(field).toBeFocused();
	await field.fill(path);
	await page.getByRole('dialog', { name: open }).getByRole('button', { name: 'Continue' }).click();
}

const heading = (page: Page, name: string) => page.getByRole('heading', { level: 1, name });
/** The ID of the server whose page is open. */
const serverId = async (page: Page): Promise<string> =>
	(
		(await (await page.request.get(new URL('/api/status', page.url()).href)).json()) as {
			serverId: string;
		}
	).serverId;

test('without a folder the page asks for one, makes a server, and asks again after a restart', async ({
	browser,
}) => {
	server = await Server.startWithoutFolder(binary);
	const page = await openPage(browser, server.base);
	await expect(heading(page, 'Choose the server folder')).toBeVisible();
	await expect(nav(page)).toBeHidden();
	await page.screenshot({ path: join(SHOTS, 'choose.png') });

	const dir = join(tmp, 'first');
	await enterFolder(page, 'Choose a folder', dir);
	const question = page.getByRole('dialog', { name: 'Start a new server here?' });
	await expect(question).toContainText(join(dir, 'WSSData'));
	await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused();
	await page.screenshot({ path: join(SHOTS, 'new.png') });
	expect(existsSync(dir)).toBe(false);
	await question.getByRole('button', { name: 'Start a new server' }).click();

	await expect(heading(page, 'Server')).toBeVisible();
	await expect(page.getByText('Devices can connect')).toBeVisible();
	await expect(page.getByText(join(dir, 'WSSData'), { exact: true })).toBeVisible();
	expect(readdirSync(dir)).toEqual(['WSSData']);
	const id = await serverId(page);

	// The page of a server that starts again without a folder finds out by itself.
	await server.restart();
	await expect(heading(page, 'Choose the server folder')).toBeVisible();
	await expect(page.getByRole('heading', { level: 2, name: 'Opened before' })).toBeVisible();
	await page.screenshot({ path: join(SHOTS, 'recent.png') });
	await page.getByRole('button', { name: `Open ${join(dir, 'WSSData')}` }).click();
	await expect(page.getByText('Devices can connect')).toBeVisible();
	expect(await serverId(page)).toBe(id);

	await expectNoCspViolations(page);
	await page.context().close();
});

test('another server opens on its own port, and the first is found as it was left', async ({
	browser,
}) => {
	const desk = await putServer(join(tmp, 'desk'), 'Desk', '{"of":"desk"}');
	const attic = await putServer(join(tmp, 'attic'), 'Attic', '{"of":"attic"}');
	server = await Server.startOnItsPorts(binary, desk);
	const page = await openPage(browser, desk.base);
	await expect(page.getByRole('heading', { level: 2, name: 'Desk' })).toBeVisible();
	const id = await serverId(page);

	await enterFolder(page, 'Change the server folder', attic.dir);
	const question = page.getByRole('dialog', { name: 'Open the server in this folder?' });
	await expect(question).toContainText('Attic');
	await expect(question).toContainText(`stays in ${join(desk.dir, 'WSSData')}`);
	await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused();
	await page.screenshot({ path: join(SHOTS, 'open.png') });
	await question.getByRole('button', { name: 'Open' }).click();
	await expect(page.getByRole('heading', { level: 2, name: 'Attic' })).toBeVisible();
	expect(new URL(page.url()).port).toBe(String(attic.httpPort));
	expect(await serverId(page)).not.toBe(id);

	await enterFolder(page, 'Change the server folder', join(desk.dir, 'WSSData'));
	await page
		.getByRole('dialog', { name: 'Open the server in this folder?' })
		.getByRole('button', { name: 'Open' })
		.click();
	await expect(page.getByRole('heading', { level: 2, name: 'Desk' })).toBeVisible();
	expect(new URL(page.url()).port).toBe(String(desk.httpPort));
	expect(await serverId(page)).toBe(id);
	expect(server.document('todo')).toEqual({ of: 'desk' });

	await expectNoCspViolations(page);
	await page.context().close();
});

test('the server moves to another folder with everything it has', async ({ browser }) => {
	const from = await putServer(join(tmp, 'from'), 'Mover', '{"of":"mover"}');
	server = await Server.startOnItsPorts(binary, from);
	const page = await openPage(browser, from.base);
	await expect(page.getByText('Devices can connect')).toBeVisible();
	const id = await serverId(page);

	const to = join(tmp, 'to');
	await enterFolder(page, 'Change the server folder', to);
	const question = page.getByRole('dialog', { name: 'Move the server here?' });
	await expect(question).toContainText('todo');
	await expect(question.getByRole('button', { name: 'Start a new server' })).toBeVisible();
	await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused();
	await page.screenshot({ path: join(SHOTS, 'move.png') });
	await question.getByRole('button', { name: 'Move' }).click();

	// The dialogs go with the page the server came back to.
	await expect(page.getByRole('dialog')).toHaveCount(0);
	await expect(page.getByText(join(to, 'WSSData'), { exact: true })).toBeVisible();
	await expect(page.getByRole('heading', { level: 2, name: 'Mover' })).toBeVisible();
	expect(await serverId(page)).toBe(id);
	expect(existsSync(join(to, 'WSSData', 'apps', 'todo', 'data.json'))).toBe(true);
	await expect.poll(() => readdirSync(from.dir)).toEqual([]);

	await expectNoCspViolations(page);
	await page.context().close();
});

/** Holds a UDP port on 127.0.0.1, so that a server of that port cannot start. */
function hold(port: number): Promise<Socket> {
	return new Promise((resolve, reject) => {
		const socket = createSocket('udp4');
		socket.once('error', reject);
		socket.bind({ port, address: '127.0.0.1', exclusive: true }, () => resolve(socket));
	});
}

async function changeName(page: Page): Promise<string> {
	return (await page.getByRole('heading', { level: 2 }).first().textContent())?.trim() ?? '';
}

test('when the other server cannot start, the page comes back and says why', async ({
	browser,
}: {
	browser: Browser;
}) => {
	const good = await putServer(join(tmp, 'good'), 'Good', '{"of":"good"}');
	const bad = await putServer(join(tmp, 'bad'), 'Bad', '{"of":"bad"}');
	server = await Server.startOnItsPorts(binary, good);
	const held = await hold(bad.udpPort);
	try {
		const page = await openPage(browser, good.base);
		await enterFolder(page, 'Change the server folder', bad.dir);
		await page
			.getByRole('dialog', { name: 'Open the server in this folder?' })
			.getByRole('button', { name: 'Open' })
			.click();
		await expect(page.getByText('The last change or restart failed:')).toBeVisible({
			timeout: 20_000,
		});
		expect(new URL(page.url()).port).toBe(String(good.httpPort));
		expect(await changeName(page)).toBe('Good');
		await page.screenshot({ path: join(SHOTS, 'failed.png') });
		await page.context().close();
	} finally {
		held.close();
	}
});
