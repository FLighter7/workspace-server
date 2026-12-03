import { mkdirSync, mkdtempSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test, type Page } from '@playwright/test';
import { expectNoCspViolations, openPage } from './harness';
import { buildDevice, buildServer, onLoopback, runDevice, SCRATCH, Server } from './servers';

/**
 * Deleting only on this server or everywhere, on two real servers on this
 * machine: a main ("Desk") and a server linked to it ("Laptop"). The laptop's
 * page offers both for an app and for a device; the main's offers everywhere
 * alone, since its subordinates sync through it. A device (`e2e/device`,
 * built with Go here) pairs with the main, which the laptop then admits too.
 */

/** Where the screenshots of the new questions go (gitignored). */
const SHOTS = join(SCRATCH, 'reports', 'delete-scope');

let main: Server | null = null;
let sub: Server | null = null;
let device = '';
let tmp = '';

test.describe.configure({ mode: 'serial' });

interface App {
	id: string;
}

interface Device {
	id: string;
	machine?: string;
}

interface Upstream {
	connected: boolean;
}

test.beforeAll(async () => {
	test.setTimeout(180_000);
	mkdirSync(SCRATCH, { recursive: true });
	mkdirSync(SHOTS, { recursive: true });
	tmp = mkdtempSync(join(SCRATCH, 'page-e2e-scope-'));
	const binary = buildServer(tmp);
	device = buildDevice(tmp);
	main = await Server.start(binary, join(tmp, 'main'));
	sub = await Server.start(binary, join(tmp, 'sub'));
	await main.api('PUT', '/api/config', { name: 'Desk' });
	await sub.api('PUT', '/api/config', { name: 'Laptop' });
	await sub.api('POST', '/api/upstream', { code: onLoopback((await main.pairing()).code) });
	await expect
		.poll(async () => (await sub?.api<Upstream>('GET', '/api/upstream'))?.connected, {
			timeout: 20_000,
		})
		.toBe(true);
});

test.afterAll(async () => {
	await sub?.stop();
	await main?.stop();
	rmSync(tmp, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
});

function servers(): { main: Server; sub: Server } {
	if (!main || !sub) throw new Error('the servers did not start');
	return { main, sub };
}

/** The ids of the apps a server serves. */
async function appIds(server: Server): Promise<string[]> {
	return (await server.api<App[]>('GET', '/api/apps')).map((app) => app.id);
}

/** The ids of the devices a server admits. */
async function deviceIds(server: Server): Promise<string[]> {
	return (await server.api<Device[]>('GET', '/api/devices')).map((d) => d.id);
}

/** Adds an app on the main and waits until the laptop serves it too. */
async function addOnMain(id: string, name: string): Promise<void> {
	const { main, sub } = servers();
	await main.api('POST', '/api/apps', { id, name });
	await expect.poll(() => appIds(sub), { timeout: 20_000 }).toContain(id);
}

/** Pairs a device of todo with the main and waits until the laptop admits it; its id. */
async function pairDevice(): Promise<string> {
	const { main, sub } = servers();
	const paired = await runDevice(device, onLoopback((await main.pairing()).code), {
		pushed: 0,
		extra: 0,
	});
	expect(await deviceIds(sub)).toContain(paired.device);
	return paired.device;
}

/** A while for the two to tell each other their lists, which must not undo a deletion. */
const aWhile = () => new Promise((done) => setTimeout(done, 3000));

/** The page's notification centre, a snackbar, for what an action came to. */
const notice = (page: Page) => page.locator('.v-snackbar').getByRole('status');

/** The card of an app on the Apps tab, by its name. */
const appCard = (page: Page, name: string) =>
	page.getByRole('listitem').filter({ has: page.getByRole('heading', { name, exact: true }) });

test('the laptop deletes an app only on itself, and the main keeps it; or everywhere', async ({
	browser,
}) => {
	const { main, sub } = servers();
	await addOnMain('notes', 'Notes');
	await addOnMain('photos', 'Photos');

	// The main offers everywhere alone: its subordinates sync through it.
	const desk = await openPage(browser, main.base, '#apps');
	await appCard(desk, 'Notes').getByRole('button', { name: 'Delete Notes', exact: true }).click();
	const deskDialog = desk.getByRole('dialog', { name: 'Delete Notes?' });
	await expect(deskDialog).toContainText(
		'The app and all its data will be deleted on every server of the family',
	);
	await expect(deskDialog.getByRole('button', { name: 'Only on this server' })).toHaveCount(0);
	await expect(deskDialog.getByRole('button', { name: 'Delete everywhere' })).toBeDisabled();
	await deskDialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(deskDialog).toBeHidden();
	await expectNoCspViolations(desk);
	await desk.context().close();

	// Only on this server: the laptop stops serving it, the main keeps it.
	const laptop = await openPage(browser, sub.base, '#apps');
	const notes = appCard(laptop, 'Notes');
	await notes.getByRole('button', { name: 'Delete Notes', exact: true }).click();
	const dialog = laptop.getByRole('dialog', { name: 'Delete Notes?' });
	const field = dialog.getByLabel('To confirm, type notes');
	await expect(field).toBeFocused();
	await expect(dialog).toContainText(
		"Only on this server: this server deletes its copy of the app's data and stops serving the app",
	);
	const onlyHere = dialog.getByRole('button', { name: 'Only on this server' });
	const everywhere = dialog.getByRole('button', { name: 'Delete everywhere' });
	await expect(onlyHere).toBeDisabled();
	await expect(everywhere).toBeDisabled();
	await field.fill('notes');
	await expect(onlyHere).toBeEnabled();
	await expect(everywhere).toBeEnabled();
	await laptop.screenshot({ path: join(SHOTS, 'delete-app-subordinate.png') });
	await onlyHere.click();
	await expect(dialog).toBeHidden();
	await expect(notice(laptop)).toHaveText('Deleted on this server');
	await expect(notes).toBeHidden();
	await expect(laptop.getByRole('heading', { level: 1, name: 'Apps' })).toBeFocused();

	await aWhile();
	expect(await appIds(sub)).not.toContain('notes');
	expect(await appIds(main)).toContain('notes');

	// Everywhere: the main loses it too.
	const photos = appCard(laptop, 'Photos');
	await photos.getByRole('button', { name: 'Delete Photos', exact: true }).click();
	const second = laptop.getByRole('dialog', { name: 'Delete Photos?' });
	await second.getByLabel('To confirm, type photos').fill('photos');
	await second.getByRole('button', { name: 'Delete everywhere' }).click();
	await expect(second).toBeHidden();
	await expect(notice(laptop)).toHaveText('Deleted everywhere');
	await expect(photos).toBeHidden();
	expect(await appIds(sub)).not.toContain('photos');
	await expect.poll(() => appIds(main), { timeout: 20_000 }).not.toContain('photos');
	expect(await appIds(main)).toContain('notes');

	await expectNoCspViolations(laptop);
	await laptop.context().close();
});

test('the laptop deletes a device only on itself, and the main keeps it; or everywhere', async ({
	browser,
}) => {
	test.setTimeout(120_000);
	const { main, sub } = servers();
	const first = await pairDevice();

	const page = await openPage(browser, sub.base, '#devices');
	const deleteButton = page.getByRole('button', { name: /^Delete .+ with all its apps$/ });
	await expect(deleteButton).toHaveCount(1);
	await deleteButton.click();
	const question = page.getByRole('dialog', { name: /^Delete .+\?$/ });
	await expect(question.getByRole('button', { name: 'Cancel' })).toBeFocused();
	await expect(question).toContainText(
		'Only on this server: this server stops admitting the device, and the other servers of the family keep it.',
	);
	await expect(question.getByRole('button')).toHaveText([
		'Cancel',
		'Only on this server',
		'Delete everywhere',
	]);
	await page.screenshot({ path: join(SHOTS, 'delete-device-subordinate.png') });

	// A phone's width: the three buttons fit, the last under the others, and
	// nothing scrolls sideways.
	await page.setViewportSize({ width: 360, height: 800 });
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(
		true,
	);
	const card = question.locator('.v-card');
	const box = await card.boundingBox();
	for (const button of await question.getByRole('button').all()) {
		const b = await button.boundingBox();
		expect(b && box && b.x >= box.x && b.x + b.width <= box.x + box.width).toBe(true);
	}
	await page.screenshot({ path: join(SHOTS, 'delete-device-subordinate-phone.png') });
	await page.setViewportSize({ width: 1280, height: 720 });

	await question.getByRole('button', { name: 'Only on this server' }).click();
	await expect(question).toBeHidden();
	await expect(
		page.getByRole('status').filter({ hasText: 'Deleted on this server' }),
	).toBeVisible();
	await expect(deleteButton).toHaveCount(0);
	await expect(page.getByRole('heading', { level: 1, name: 'Devices' })).toBeFocused();

	await aWhile();
	expect(await deviceIds(sub)).not.toContain(first);
	expect(await deviceIds(main)).toContain(first);

	// Everywhere: a second device goes from the main too.
	const second = await pairDevice();
	await expect(deleteButton).toHaveCount(1);
	await deleteButton.click();
	await question.getByRole('button', { name: 'Delete everywhere' }).click();
	await expect(question).toBeHidden();
	await expect(page.getByRole('status').filter({ hasText: 'Deleted everywhere' })).toBeVisible();
	await expect(deleteButton).toHaveCount(0);
	expect(await deviceIds(sub)).not.toContain(second);
	await expect.poll(() => deviceIds(main), { timeout: 20_000 }).not.toContain(second);
	expect(await deviceIds(main)).toContain(first);

	await expectNoCspViolations(page);
	await page.context().close();
});
