import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { chromium, expect, test, type Browser, type Page } from '@playwright/test';
import { expectNoCspViolations, nav, openPage, recordCspViolations } from './harness';
import { buildServer, decodeCode, onLoopback, SCRATCH, Server } from './servers';

/**
 * Two real servers on this machine: a main ("Desk") and a server linked to it
 * from its page ("Laptop"), as a laptop's server is linked to the PC's. The
 * main holds a document of todo before the link.
 */

let main: Server | null = null;
let sub: Server | null = null;
let tmp = '';

test.describe.configure({ mode: 'serial' });

interface Status {
	serverId: string;
	name: string;
	mdnsName: string;
}

test.beforeAll(async () => {
	// Building the server with Go takes a while on a cold cache.
	test.setTimeout(180_000);
	mkdirSync(SCRATCH, { recursive: true });
	tmp = mkdtempSync(join(SCRATCH, 'page-e2e-'));
	const binary = buildServer(tmp);
	mkdirSync(join(tmp, 'main', 'WSS-Data', 'apps', 'todo'), { recursive: true });
	writeFileSync(join(tmp, 'main', 'WSS-Data', 'apps', 'todo', 'data.json'), '{"v":1}');
	main = await Server.start(binary, join(tmp, 'main'));
	sub = await Server.start(binary, join(tmp, 'sub'));
	await main.api('PUT', '/api/config', { name: 'Desk' });
	await sub.api('PUT', '/api/config', { name: 'Laptop' });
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

/** The link's section, on a subordinate. */
const upstream = (page: Page) => page.getByRole('region', { name: 'Upstream server' });

/** The link's row in a main's settings, with Link… to make one. */
const linkRow = (page: Page) => page.getByRole('listitem').filter({ hasText: 'Upstream server' });

/** The page's notification centre, a snackbar, for what an action came to. */
const notice = (page: Page) => page.locator('.v-snackbar').getByRole('status');

/** The value of the fact labelled `label` in the Upstream server section. */
const fact = (page: Page, label: string) =>
	upstream(page).locator(`div:has(> dt:text-is("${label}")) > dd`);

test('a server links to its main by a pasted code, and shows the link', async ({ browser }) => {
	const { main, sub } = servers();
	const mainStatus = await main.api<Status>('GET', '/api/status');
	const page = await openPage(browser, sub.base, '#server');
	const section = upstream(page);
	await expect(linkRow(page)).toContainText(
		'None: this server is a main, and devices pair with it.',
	);
	await expect(section).toHaveCount(0);

	await linkRow(page).getByRole('button', { name: 'Link…' }).click();
	const dialog = page.getByRole('dialog', { name: 'Link to a main server' });
	const field = dialog.getByLabel("The main server's pairing code");
	await expect(field).toBeFocused();
	// The main's code with 127.0.0.1 as its host, so that the first link
	// does not depend on the LAN; the main's welcome brings its own hosts.
	const code = onLoopback((await main.pairing()).code);
	await field.fill(code);
	await dialog.getByRole('button', { name: 'Link', exact: true }).click();
	await expect(notice(page)).toHaveText('Linked to Desk.', { timeout: 30_000 });
	await expect(dialog).toBeHidden();
	await expect(section.getByRole('heading', { level: 2, name: 'Upstream server' })).toBeFocused();
	await expect(linkRow(page)).toHaveCount(0);
	await expect(page.getByText('Subordinate server', { exact: true })).toBeVisible();

	await expect(fact(page, 'Main server')).toHaveText(`Desk ${mainStatus.serverId}`);
	await expect(fact(page, 'State')).toHaveText('Connected');
	await expect(fact(page, 'Apps synced')).toHaveText('todo');
	await expect(fact(page, 'Last sync')).not.toHaveText('Not yet');
	expect(sub.document('todo')).toEqual({ v: 1 });

	await expectNoCspViolations(page);
	await page.context().close();
});

test("the main's Devices shows the linked server as a server, and the main offers no link", async ({
	browser,
}) => {
	const { main, sub } = servers();
	const subStatus = await sub.api<Status>('GET', '/api/status');
	const page = await openPage(browser, main.base, '#devices');

	await expect(page.getByRole('heading', { level: 2, name: 'Linked servers' })).toBeVisible();
	const card = page.getByRole('listitem').filter({
		has: page.getByRole('heading', { level: 3, name: 'Laptop' }),
	});
	await expect(card).toContainText('Connected now');
	await expect(card.getByText(subStatus.serverId)).toBeHidden();
	const details = card.getByRole('button', { name: 'Details of Laptop' });
	await details.click();
	await expect(details).toHaveAttribute('aria-expanded', 'true');
	await expect(card.getByText(subStatus.serverId)).toBeVisible();
	await expect(card.getByText(subStatus.mdnsName)).toBeVisible();

	// A name of the user's, on the main alone; its own name brings that back.
	await card.getByRole('button', { name: 'Rename Laptop' }).click();
	const rename = page.getByRole('dialog', { name: 'Rename Laptop' });
	await rename.getByLabel('Name').fill('Work computer');
	await rename.getByRole('button', { name: 'Save' }).click();
	await expect(page.getByRole('heading', { level: 3, name: 'Work computer' })).toBeVisible();
	expect((await sub.api<Status>('GET', '/api/status')).name).toBe('Laptop');
	await page.getByRole('button', { name: 'Rename Work computer' }).click();
	await page.getByRole('dialog').getByLabel('Name').fill('Laptop');
	await page.getByRole('dialog').getByRole('button', { name: 'Save' }).click();
	await expect(page.getByRole('heading', { level: 3, name: 'Laptop' })).toBeVisible();

	await card.getByRole('button', { name: 'Delete Laptop' }).click();
	const dialog = page.getByRole('dialog', { name: 'Delete Laptop?' });
	await expect(dialog).toContainText('The server on that computer stops syncing with this one.');
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(dialog).toBeHidden();

	await nav(page).getByRole('link', { name: 'Server' }).click();
	await expect(linkRow(page)).toContainText('Other servers are linked to this one');
	await expect(linkRow(page).getByRole('button', { name: 'Link…' })).toHaveCount(0);

	await expectNoCspViolations(page);
	await page.context().close();
});

test('the linked server pairs a device itself, with a code of its own', async ({ browser }) => {
	const { sub } = servers();
	const subStatus = await sub.api<Status>('GET', '/api/status');
	const page = await openPage(browser, sub.base, '#devices', {
		permissions: ['clipboard-read', 'clipboard-write'],
	});

	// The family's servers, its main first, built from the link: shown only.
	await expect(
		page.getByRole('heading', { level: 2, name: 'Servers of the family' }),
	).toBeVisible();
	const mainCard = page.getByRole('listitem').filter({
		has: page.getByRole('heading', { level: 3, name: 'Desk' }),
	});
	await expect(mainCard).toContainText('Main server · linked');
	await expect(mainCard).toContainText('Connected now');
	await expect(mainCard.getByRole('button', { name: 'Delete Desk' })).toHaveCount(0);

	const open = page.getByRole('button', { name: 'Pair a device' });
	await open.click();
	const dialog = page.getByRole('dialog', { name: 'Pair a device' });
	await expect(dialog.getByRole('heading', { level: 2, name: 'Pair a device' })).toBeFocused();

	const qr = dialog.getByRole('img', { name: 'The pairing code as a QR code' });
	await expect(qr).toBeVisible();
	expect(await qr.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
	await expect(dialog.getByText(/Valid for \d+:\d\d/)).toBeVisible();
	// The code's text is not shown: Copy the code puts it on the clipboard.
	await dialog.getByRole('button', { name: 'Copy the code' }).click();
	await expect(dialog.getByRole('button', { name: 'Copied', exact: true })).toBeVisible();
	const code = await page.evaluate(() => navigator.clipboard.readText());
	// This server's own code, not the main's: a device pairs with any server of the family.
	expect(decodeCode(code).id).toBe(subStatus.serverId);

	await dialog.getByRole('button', { name: 'Close' }).click();
	await expect(dialog).toBeHidden();
	await expect(open).toBeFocused();
	await expectNoCspViolations(page);
	await page.context().close();
});

test('unlinking asks first, says the data stays, and makes the server a main again', async ({
	browser,
}) => {
	const { main, sub } = servers();
	const page = await openPage(browser, sub.base, '#server');
	const section = upstream(page);

	await section.getByRole('button', { name: 'Unlink' }).click();
	const dialog = page.getByRole('dialog', { name: 'Unlink from Desk?' });
	await expect(dialog).toContainText('No data is deleted');
	await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
	await dialog.getByRole('button', { name: 'Unlink' }).click();

	await expect(notice(page)).toHaveText('Unlinked. This server is a main again.');
	await expect(section).toHaveCount(0);
	await expect(page.getByRole('heading', { level: 1, name: 'Server' })).toBeFocused();
	await expect(linkRow(page).getByRole('button', { name: 'Link…' })).toBeVisible();
	expect(sub.document('todo')).toEqual({ v: 1 });
	const devices = await main.api<{ kind?: string }[]>('GET', '/api/devices');
	expect(devices.filter((device) => device.kind === 'server')).toEqual([]);

	await expectNoCspViolations(page);
	await page.context().close();
});

/**
 * A video of the QR code qr (a data: URL) for Chromium's fake camera: Y4M,
 * grey, the code in the middle of a white frame.
 */
async function qrVideo(browser: Browser, qr: string, file: string): Promise<void> {
	const [width, height, side] = [640, 480, 300];
	const page = await browser.newPage();
	const luma = await page.evaluate(
		async ({ qr, width, height, side }) => {
			const image = new Image();
			image.src = qr;
			await image.decode();
			const canvas = document.createElement('canvas');
			canvas.width = width;
			canvas.height = height;
			const context = canvas.getContext('2d') as CanvasRenderingContext2D;
			context.fillStyle = '#ffffff';
			context.fillRect(0, 0, width, height);
			context.imageSmoothingEnabled = false;
			context.drawImage(image, (width - side) / 2, (height - side) / 2, side, side);
			const { data } = context.getImageData(0, 0, width, height);
			const out: number[] = [];
			for (let i = 0; i < data.length; i += 4) out.push(data[i]);
			return out;
		},
		{ qr, width, height, side },
	);
	await page.close();

	const frame = Buffer.concat([
		Buffer.from('FRAME\n'),
		Buffer.from(luma),
		Buffer.alloc((width / 2) * (height / 2) * 2, 128),
	]);
	writeFileSync(
		file,
		Buffer.concat([Buffer.from(`YUV4MPEG2 W${width} H${height} F10:1 Ip A1:1\n`), frame, frame]),
	);
}

test("a server links by the main's QR code, read by the camera; the main's removal stops the link", async ({
	browser,
}) => {
	test.setTimeout(90_000);
	const { main, sub } = servers();
	const video = join(tmp, 'qr.y4m');
	await qrVideo(browser, (await main.pairing()).qr, video);

	const camera = await chromium.launch({
		args: [
			'--use-fake-ui-for-media-stream',
			'--use-fake-device-for-media-stream',
			`--use-file-for-fake-video-capture=${video}`,
		],
	});
	try {
		const context = await camera.newContext({ locale: 'en-US', permissions: ['camera'] });
		const page = await context.newPage();
		await recordCspViolations(page);
		const requests: string[] = [];
		page.on('request', (request) => requests.push(new URL(request.url()).pathname));
		await page.goto(`${sub.base}/#server`);
		const section = upstream(page);

		await linkRow(page).getByRole('button', { name: 'Link…' }).click();
		await page
			.getByRole('dialog', { name: 'Link to a main server' })
			.getByRole('button', { name: 'Scan with the camera' })
			.click();
		await expect(notice(page)).toHaveText('Linked to Desk.', { timeout: 45_000 });
		await expect(fact(page, 'State')).toHaveText('Connected');
		await expectNoCspViolations(page);
		// Without a native detector, qr-scanner decodes in its worker: a file
		// of the page's own, which the CSP lets in, never a blob.
		if (!(await page.evaluate(() => 'BarcodeDetector' in window))) {
			expect(
				requests.filter((path) => /^\/assets\/qr-scanner-worker-\w+\.js$/.test(path)),
			).toHaveLength(1);
		}

		// The main removes it on its own page.
		const mainPage = await openPage(browser, main.base, '#devices');
		const card = mainPage.getByRole('listitem').filter({
			has: mainPage.getByRole('heading', { level: 3, name: 'Laptop' }),
		});
		await card.getByRole('button', { name: 'Delete Laptop' }).click();
		await mainPage
			.getByRole('dialog', { name: 'Delete Laptop?' })
			.getByRole('button', { name: 'Delete' })
			.click();
		await expect(mainPage.getByRole('heading', { level: 2, name: 'Linked servers' })).toHaveCount(
			0,
		);
		await mainPage.context().close();

		await expect(fact(page, 'State')).toHaveText('Stopped', { timeout: 20_000 });
		await expect(section).toContainText('The main removed this server.');
		await expectNoCspViolations(page);
	} finally {
		await camera.close();
	}
});
