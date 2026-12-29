import { mkdirSync, mkdtempSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test, type Browser, type BrowserContextOptions } from '@playwright/test';
import { expectNoCspViolations, nav, openPage as open } from './harness';
import { buildServer, SCRATCH, Server } from './servers';

/**
 * The built page in a real workspace-server, in a real browser. Its data
 * stays under the repository's tmp/.
 */

let server: Server | null = null;
let tmp = '';

test.describe.configure({ mode: 'serial' });

test.beforeAll(async () => {
	// Building the server with Go takes a while on a cold cache.
	test.setTimeout(180_000);
	mkdirSync(SCRATCH, { recursive: true });
	tmp = mkdtempSync(join(SCRATCH, 'page-e2e-'));
	server = await Server.start(buildServer(tmp), join(tmp, 'server'));
});

test.afterAll(async () => {
	await server?.stop();
	server = null;
	rmSync(tmp, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
});

/** A page of the server in a fresh context that records every CSP violation it meets. */
function openPage(browser: Browser, hash = '', options: BrowserContextOptions = {}) {
	return open(browser, server?.base ?? '', hash, options);
}

test('every section opens from the header, and the CSP blocks nothing', async ({ browser }) => {
	const page = await openPage(browser);

	await expect(page.getByRole('heading', { level: 1, name: 'Server' })).toBeVisible();
	await expect(page.getByText('Server ID')).toBeVisible();
	await expect(page.getByText('Devices can connect')).toBeVisible();
	await expect(page.getByText(/^\d+ · after a change, devices must pair again$/)).toBeVisible();

	await expect(nav(page).getByRole('link')).toHaveText(['Server', 'Devices', 'Apps']);
	for (const [link, heading] of [
		['Devices', 'Devices'],
		['Apps', 'Apps'],
		['Server', 'Server'],
	]) {
		await nav(page).getByRole('link', { name: link }).click();
		await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible();
		await expect(nav(page).getByRole('link', { name: link })).toHaveAttribute(
			'aria-current',
			'page',
		);
	}

	// A setting's dialog, opened and cancelled: the focus goes back to its button.
	const changeName = page.getByRole('button', { name: 'Change the server name' });
	await changeName.click();
	const setting = page.getByRole('dialog', { name: 'Change the server name' });
	await expect(setting.getByLabel('Server name')).toBeFocused();
	await expect(setting.getByLabel('Server name')).not.toHaveValue('');
	await setting.getByRole('button', { name: 'Cancel' }).click();
	await expect(setting).toBeHidden();
	await expect(changeName).toBeFocused();

	// The danger zone's question, opened and cancelled: the server keeps running.
	const danger = page.getByRole('region', { name: 'Stopping and deleting' });
	await expect(danger).toContainText('Each action asks for confirmation.');
	const stop = danger.getByRole('button', { name: 'Stop', exact: true });
	await stop.click();
	const dialog = page.getByRole('dialog', { name: 'Stop the server?' });
	await expect(dialog).toBeVisible();
	await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(dialog).toBeHidden();
	await expect(stop).toBeFocused();

	await expectNoCspViolations(page);
	await page.context().close();
});

test('the Server page: the card, the settings and the danger zone, light, dark and on a phone', async ({
	browser,
}) => {
	// Screenshots for a look at the page, gitignored.
	const shots = join(SCRATCH, 'reports', 'server-page');
	mkdirSync(shots, { recursive: true });
	const looks: [string, BrowserContextOptions][] = [
		['server-light', { colorScheme: 'light', viewport: { width: 1280, height: 1400 } }],
		['server-dark', { colorScheme: 'dark', viewport: { width: 1280, height: 1400 } }],
		['server-phone', { colorScheme: 'light', viewport: { width: 390, height: 2000 } }],
	];
	for (const [name, options] of looks) {
		const page = await openPage(browser, '#server', options);
		await expect(page.getByText('Devices can connect')).toBeVisible();
		await expect(page.getByRole('heading', { level: 2 })).toHaveText([
			/\S/,
			'Settings',
			'Stopping and deleting',
		]);
		await expect(page.getByRole('heading', { level: 3 })).toHaveText([
			'Stop the server',
			'Delete data',
			'Delete the server and all data',
		]);
		await page.screenshot({ path: join(shots, `${name}.png`) });
		await expectNoCspViolations(page);
		await page.context().close();
	}
});

test('the switch that starts the server at login', async ({ browser }) => {
	const page = await openPage(browser, '#server', { viewport: { width: 1280, height: 1400 } });
	const login = page.getByRole('switch', { name: 'Start at login' });
	// The tests' server is a development build, which never starts at login.
	await expect(login).toBeDisabled();
	await expect(login).toHaveAccessibleDescription('Not available in a development build.');

	// A stand-in answers for a server that can, so that no test touches the login items.
	let autostart = { unavailable: '', on: false, program: '', folder: '', other: false, error: '' };
	await page.route('**/api/status', async (route) => {
		const response = await route.fetch();
		await route.fulfill({ response, json: { ...(await response.json()), autostart } });
	});
	const asked: unknown[] = [];
	await page.route('**/api/autostart', async (route) => {
		const { on } = route.request().postDataJSON() as { on: boolean };
		asked.push([route.request().method(), on]);
		const program = on ? 'C:\\Programs\\workspace-server.exe' : '';
		autostart = { ...autostart, on, program, folder: on ? 'C:\\Data\\WSSData' : '' };
		await route.fulfill({ json: autostart });
	});
	await page.reload();

	await expect(login).not.toBeChecked();
	await login.focus();
	await page.keyboard.press('Space');
	await expect(login).toBeChecked();
	await expect(login).toBeFocused();
	await expect(login).toHaveAccessibleDescription(/every time you log in.*workspace-server\.exe/);
	const shots = join(SCRATCH, 'reports', 'server-page');
	mkdirSync(shots, { recursive: true });
	await page.screenshot({ path: join(shots, 'autostart-on.png'), animations: 'disabled' });

	await page
		.getByRole('region', { name: 'Stopping and deleting' })
		.getByRole('button', { name: 'Stop', exact: true })
		.click();
	const question = page.getByRole('dialog', { name: 'Stop the server?' });
	await expect(question).toContainText('It starts again by itself at the next login');
	await question.getByRole('button', { name: 'Cancel' }).click();

	await login.click();
	await expect(login).not.toBeChecked();
	expect(asked).toEqual([
		['PUT', true],
		['PUT', false],
	]);

	// After the program file was moved.
	autostart = {
		...autostart,
		on: true,
		other: true,
		program: 'C:\\Downloads\\workspace-server.exe',
		folder: 'C:\\Data\\WSSData',
	};
	await page.reload();
	await expect(login).toHaveAccessibleDescription(/Another program file.*Downloads/);
	await page.screenshot({ path: join(shots, 'autostart-other.png') });
	await page.setViewportSize({ width: 390, height: 2000 });
	await page.screenshot({ path: join(shots, 'autostart-other-phone.png') });

	await expectNoCspViolations(page);
	await page.context().close();
});

test('the server folder is chosen in the system window, which a stand-in answers', async ({
	browser,
}) => {
	const page = await openPage(browser, '#server');
	// Stand-ins answer in place of the server, which would open a window, and which
	// on a system without one would offer none.
	await page.route('**/api/status', async (route) => {
		const response = await route.fetch();
		await route.fulfill({ response, json: { ...(await response.json()), folderPicker: true } });
	});
	const chosen = join(SCRATCH, 'chosen');
	const asked: unknown[] = [];
	await page.route('**/api/data-dir/pick', async (route) => {
		const request = route.request();
		expect(request.method()).toBe('POST');
		expect(request.headers()['x-workspace-server']).toBe('1');
		asked.push(request.postDataJSON());
		await route.fulfill({ json: { path: chosen } });
	});
	await page.reload();

	await page.getByRole('button', { name: 'Change the server folder' }).click();
	const dialog = page.getByRole('dialog', { name: 'Change the server folder' });
	const field = dialog.getByRole('textbox', { name: 'Folder' });
	await expect(field).toBeFocused();
	const before = await field.inputValue();
	const shots = join(SCRATCH, 'reports', 'server-page');
	mkdirSync(shots, { recursive: true });
	await page.screenshot({ path: join(shots, 'folder-dialog.png') });

	await dialog.getByRole('button', { name: 'Browse…' }).click();
	await expect(field).toHaveValue(chosen);
	await expect(field).toBeFocused();
	expect(asked).toEqual([{ title: 'Choose the server folder', start: before }]);

	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(dialog).toBeHidden();
	await expectNoCspViolations(page);
});

test('an app is added and deleted', async ({ browser }) => {
	const page = await openPage(browser, '#apps');

	// A new server serves todo already.
	await expect(page.getByRole('heading', { level: 2, name: 'Todo', exact: true })).toBeVisible();
	const addButton = page.getByRole('button', { name: 'Add an app' });
	await addButton.click();
	const form = page.getByRole('dialog', { name: 'Add an app' });
	const idField = form.getByRole('textbox', { name: 'ID', exact: true });
	await expect(idField).toBeFocused();
	await expect(idField).toHaveAttribute('required', '');
	await idField.fill('todo');
	await expect(page.getByText('An app with this ID already exists.')).toBeVisible();
	// A capital letter lands as a small one; a character an ID cannot hold never lands.
	await idField.fill('');
	await idField.pressSequentially('Ab_c 1-d');
	await expect(idField).toHaveValue('abc1-d');
	await idField.fill('notes');
	await page.getByLabel('Name', { exact: true }).fill('My notes');
	// The quota in MB, 50 by default; nothing about versions any more.
	await expect(page.getByLabel('Maximum size', { exact: true })).toHaveValue('50');
	await page.getByLabel('Maximum size', { exact: true }).fill('20');
	await expect(page.getByText(/version/i)).toHaveCount(0);
	await form.getByRole('button', { name: 'Add', exact: true }).click();
	await expect(form).toBeHidden();
	await expect(page.getByRole('status').filter({ hasText: 'Added' })).toBeVisible();
	await expect(addButton).toBeFocused();
	const card = page.getByRole('listitem').filter({
		has: page.getByRole('heading', { name: 'My notes', exact: true }),
	});
	await expect(card).toBeVisible();
	await expect(card).toContainText('notes');
	await expect(card).toContainText('0 bytes of 20 MB');
	await expect(card.getByText('Not yet')).toBeVisible();
	// No devices: the Devices tile is plain, with nothing to open.
	await expect(card.getByRole('button', { name: /^Devices of/ })).toHaveCount(0);

	await card.getByRole('button', { name: 'Delete My notes', exact: true }).click();
	const dialog = page.getByRole('dialog', { name: 'Delete My notes?' });
	await expect(dialog).toBeVisible();
	const confirm = dialog.getByRole('button', { name: 'Delete', exact: true });
	await expect(confirm).toBeDisabled();
	await dialog.getByLabel('To confirm, type notes').fill('notes');
	await confirm.click();
	await expect(dialog).toBeHidden();
	await expect(page.getByRole('status').filter({ hasText: 'Deleted' })).toBeVisible();
	await expect(card).toBeHidden();
	// The focus does not fall to the page's body with the card's button gone.
	await expect(page.locator('body')).not.toBeFocused();

	await expectNoCspViolations(page);
	await page.context().close();
});

test('the pairing dialog on Devices shows a code with its QR and countdown', async ({
	browser,
}) => {
	const page = await openPage(browser, '#devices', {
		permissions: ['clipboard-read', 'clipboard-write'],
	});

	const open = page.getByRole('button', { name: 'Pair a device' });
	await open.click();
	const dialog = page.getByRole('dialog', { name: 'Pair a device' });
	await expect(dialog.getByRole('heading', { level: 2, name: 'Pair a device' })).toBeFocused();

	const qr = dialog.getByRole('img', { name: 'The pairing code as a QR code' });
	await expect(qr).toBeVisible();
	expect(await qr.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
	await expect(dialog.getByText(/Valid for \d+:\d\d/)).toBeVisible();
	// A dialog, not the whole window: the code in its middle, the buttons under it.
	const box = await dialog.locator('.v-card').boundingBox();
	expect(box?.width).toBeLessThanOrEqual(560);
	await dialog.getByRole('button', { name: 'Copy the code' }).click();
	// The button says so for a while, then offers to copy again.
	await expect(dialog.getByRole('button', { name: 'Copied', exact: true })).toBeVisible();
	await expect(dialog.getByRole('button', { name: 'Copy the code' })).toBeVisible({
		timeout: 5000,
	});
	expect(await page.evaluate(() => navigator.clipboard.readText())).toMatch(/^wsrv1\./);

	await dialog.getByRole('button', { name: 'Close' }).click();
	await expect(dialog).toBeHidden();
	await expect(open).toBeFocused();

	await expectNoCspViolations(page);
	await page.context().close();
});

test('Devices shows each device once, with its apps, and pairs another app on one', async ({
	browser,
}) => {
	const page = await openPage(browser, '#devices');
	// Stand-ins for the server's devices and machines: pairing real ones is the
	// server's own e2e. The pairing code itself is the real server's.
	let devices = [
		{
			id: 'PhoneTodo000001',
			app: 'todo',
			name: 'iPhone Safari (PWA)',
			machine: 'Machine00000001',
			pairedAt: '2026-11-03T09:00:00Z',
			lastSeen: '2026-11-22T10:00:00Z',
			connected: true,
		},
		{
			id: 'PhoneNotes00001',
			app: 'notes',
			name: 'iPhone Safari',
			machine: 'Machine00000001',
			pairedAt: '2026-11-05T09:00:00Z',
			lastSeen: '2026-11-21T18:00:00Z',
			connected: false,
		},
		{
			id: 'DeskTodo0000001',
			app: 'todo',
			name: 'Windows Edge',
			machine: 'Machine00000002',
			pairedAt: '2026-11-04T09:00:00Z',
			lastSeen: '2026-11-22T08:00:00Z',
			connected: false,
		},
	];
	let machines = [
		{ id: 'Machine00000001', name: "Alex's phone" },
		{ id: 'Machine00000002', name: 'Windows' },
	];
	await page.route('**/api/devices', (route) => route.fulfill({ json: devices }));
	await page.route('**/api/machines', (route) => route.fulfill({ json: machines }));
	await page.route('**/api/devices/*/move', async (route) => {
		const id = new URL(route.request().url()).pathname.split('/').at(-2);
		const { machine } = route.request().postDataJSON() as { machine: string };
		devices = devices.map((d) => (d.id === id ? { ...d, machine } : d));
		await route.fulfill({ json: { machine } });
	});
	await page.route('**/api/machines/*', async (route) => {
		const id = new URL(route.request().url()).pathname.split('/').pop();
		const { name } = route.request().postDataJSON() as { name: string };
		machines = machines.map((m) => (m.id === id ? { ...m, name } : m));
		await route.fulfill({ status: 204 });
	});
	await page.reload();
	const shots = join(SCRATCH, 'reports', 'devices-machines');
	mkdirSync(shots, { recursive: true });

	// One card for each device, whatever its apps.
	// No linked servers: no Devices heading over the cards.
	await expect(page.getByRole('heading', { level: 2 })).toHaveText(["Alex's phone", 'Windows']);
	const tile = page.getByRole('button', { name: "Apps on Alex's phone: 2, connected now: 1" });
	await expect(tile).toContainText('1 connected');
	await page.screenshot({ path: join(shots, 'devices.png'), fullPage: true });

	// The tile lists the device's apps; one moves to the other device.
	await tile.click();
	const dialog = page.getByRole('dialog', { name: "Apps on Alex's phone" });
	await expect(dialog.getByRole('heading', { name: "Apps on Alex's phone" })).toBeFocused();
	await expect(dialog.getByRole('listitem')).toHaveCount(2);
	await expect(dialog.getByRole('listitem').first()).toContainText('Todo');
	await page.screenshot({ path: join(shots, 'apps-dialog.png') });
	await dialog.getByRole('button', { name: 'Group notes with another device' }).click();
	await page.locator('.v-overlay--active .v-list-item', { hasText: 'Windows' }).click();
	await expect(page.locator('.v-snackbar').getByRole('status')).toHaveText('Moved.');
	await expect(dialog.getByRole('listitem')).toHaveCount(1);
	await dialog.getByRole('button', { name: 'Close' }).click();
	await expect(page.getByRole('button', { name: 'Apps on Windows: 2' })).toBeVisible();

	// Renamed, the card takes the new name.
	await page.getByRole('button', { name: 'Rename Windows' }).click();
	const rename = page.getByRole('dialog', { name: 'Rename Windows' });
	await rename.getByLabel('Name').fill('Desk');
	await rename.getByRole('button', { name: 'Save' }).click();
	await expect(page.getByRole('heading', { level: 2 })).toHaveText(["Alex's phone", 'Desk']);

	// Pair a device asks which device the code is for, and asks the server for
	// a code for it.
	await page.getByRole('button', { name: 'Pair a device' }).click();
	const pair = page.getByRole('dialog', { name: 'Pair a device' });
	const qr = pair.getByRole('img', { name: 'The pairing code as a QR code' });
	await expect(qr).toBeVisible();
	const first = await qr.getAttribute('src');
	const issued = page.waitForRequest(
		(r) => r.url().endsWith('/api/pairing') && r.method() === 'POST',
	);
	await pair.locator('.v-select .v-field').click();
	await page.getByRole('option', { name: "Alex's phone" }).click();
	expect((await issued).postDataJSON()).toEqual({ machine: 'Machine00000001' });
	await expect(qr).not.toHaveAttribute('src', first ?? '');
	await page.screenshot({ path: join(shots, 'pair-dialog.png') });
	await pair.getByRole('button', { name: 'Close' }).click();
	await expect(pair).toBeHidden();

	// A phone's width: the cards fit, and nothing scrolls sideways.
	await page.setViewportSize({ width: 360, height: 800 });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(
		true,
	);
	await page.screenshot({ path: join(shots, 'devices-phone.png'), fullPage: true });

	await expectNoCspViolations(page);
	await page.context().close();
});

test('the language follows the browser and then the choice, which a reload keeps', async ({
	browser,
}) => {
	for (const [locale, text, lang] of [
		['ru-RU', 'Устройства', 'ru'],
		['pl-PL', 'Urządzenia', 'pl'],
		['de-DE', 'Devices', 'en'],
	]) {
		const page = await openPage(browser, '', { locale });
		await expect(nav(page).getByText(text)).toBeVisible();
		await expect(page.locator('html')).toHaveAttribute('lang', lang);
		await page.context().close();
	}

	const page = await openPage(browser);
	await page.getByRole('button', { name: 'Choose language' }).click();
	await page.getByRole('menu', { name: 'Language' }).getByText('Polski').click();
	await expect(nav(page).getByText('Urządzenia')).toBeVisible();
	await expect(page.locator('html')).toHaveAttribute('lang', 'pl');

	await page.reload();
	await expect(nav(page).getByText('Urządzenia')).toBeVisible();
	await expectNoCspViolations(page);
	await page.context().close();
});

test('the theme follows the system and then the choice, which a reload keeps', async ({
	browser,
}) => {
	const page = await openPage(browser, '', { colorScheme: 'dark' });
	const app = page.locator('.v-application');
	await expect(app).toHaveClass(/v-theme--dark/);

	await page.getByRole('button', { name: 'Choose theme' }).click();
	await page.getByRole('menu', { name: 'Theme' }).getByText('Light').click();
	await expect(app).toHaveClass(/v-theme--light/);

	await page.reload();
	await expect(app).toHaveClass(/v-theme--light/);
	await expectNoCspViolations(page);
	await page.context().close();
});

// Last: it stops the server the other tests use.
test('stopping the server replaces the page with the stopped panel', async ({ browser }) => {
	const page = await openPage(browser);

	await page
		.getByRole('region', { name: 'Stopping and deleting' })
		.getByRole('button', { name: 'Stop', exact: true })
		.click();
	await page
		.getByRole('dialog', { name: 'Stop the server?' })
		.getByRole('button', { name: 'Stop', exact: true })
		.click();

	const heading = page.getByRole('heading', { level: 1, name: 'The server has stopped' });
	await expect(heading).toBeVisible();
	await expect(heading).toBeFocused();
	await expect(nav(page)).toBeHidden();
	await page.context().close();
});
