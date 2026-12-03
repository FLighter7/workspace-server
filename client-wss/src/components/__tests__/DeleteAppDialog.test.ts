// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { serverApi } from '@/api/client';
import type { AppInfo } from '@/api/types';
import type { Standing } from '@/composables/family';
import { mountPage, settle } from '@/testing/mountPage';
import DeleteAppDialog from '../DeleteAppDialog.vue';

const app: AppInfo = {
	id: 'notes',
	name: 'Notes',
	quota: 52_428_800,
	files: 3,
	size: 2048,
	modified: '2026-11-10T12:00:00Z',
	devices: 1,
	folder: '/data/WSS-Data/apps/notes',
	diverged: [],
};

afterEach(() => {
	vi.restoreAllMocks();
	document.body.innerHTML = '';
});

function open(standing: Standing = 'alone') {
	return mountPage(DeleteAppDialog, {
		modelValue: true,
		app,
		standing,
		machines: [],
		devices: [
			{
				id: 'd1',
				app: 'notes',
				name: 'Phone',
				pairedAt: '2026-11-01T00:00:00Z',
				lastSeen: '2026-11-10T00:00:00Z',
				connected: false,
			},
			{
				id: 'd2',
				app: 'notes',
				name: 'Laptop',
				pairedAt: '2026-11-02T00:00:00Z',
				lastSeen: '2026-11-10T00:00:00Z',
				connected: false,
			},
		],
	});
}

/** The dialog's button that reads label. */
const button = (label: string): HTMLButtonElement =>
	[...document.querySelectorAll('button')].find(
		(b) => b.textContent?.trim() === label,
	) as HTMLButtonElement;

const confirmButton = (): HTMLButtonElement => button('Delete');

/** The words of the buttons at the bottom, in order. */
const actions = (): string[] =>
	[...document.querySelectorAll('.v-card-actions button')].map((b) => b.textContent?.trim() ?? '');

const input = (): HTMLInputElement => document.querySelector('input') as HTMLInputElement;

async function type(id: string): Promise<void> {
	input().value = id;
	input().dispatchEvent(new Event('input'));
	await settle();
}

describe('DeleteAppDialog', () => {
	it('shows what goes, offers to open the folder first, and asks for the id', async () => {
		const openFolder = vi.spyOn(serverApi, 'openFolder').mockResolvedValue(null);
		open();
		await settle();
		const text = document.body.textContent ?? '';
		expect(text).toContain('Delete Notes?');
		expect(text).toContain(
			'The app and all its data will be deleted, and its devices disconnected.',
		);
		expect(text).toContain('To be deleted2 kB');
		expect(text).toContain('To be disconnectedPhone, Laptop');
		expect(text).not.toContain('Files');
		expect(text).toContain("To keep it, open the app's folder first");
		expect(text).toContain('To confirm, type notes');
		expect(document.querySelector('a[download]')).toBeNull();

		(document.querySelector('button[aria-label="Open folder of Notes"]') as HTMLElement).click();
		await settle();
		expect(openFolder).toHaveBeenCalledWith('notes');
		// The window is the answer: nothing is said.
		expect(document.body.textContent).not.toContain('opens in the file manager');
	});

	it('deletes only once the typed id matches', async () => {
		const deleteApp = vi.spyOn(serverApi, 'deleteApp').mockResolvedValue(null);
		const wrapper = open();
		await settle();
		expect(confirmButton().disabled).toBe(true);

		input().value = 'note';
		input().dispatchEvent(new Event('input'));
		await settle();
		expect(confirmButton().disabled).toBe(true);

		input().value = 'notes';
		input().dispatchEvent(new Event('input'));
		await settle();
		expect(confirmButton().disabled).toBe(false);

		expect(confirmButton().type).toBe('submit');
		confirmButton().click();
		await settle();
		expect(deleteApp).toHaveBeenCalledWith('notes', 'notes', 'family');
		expect(wrapper.emitted('deleted')).toEqual([['deleted']]);
		expect(wrapper.emitted('update:modelValue')).toEqual([[false]]);
	});

	it('stays open with the error when the server refuses', async () => {
		const { ApiError } = await import('@/api/client');
		vi.spyOn(serverApi, 'deleteApp').mockRejectedValue(new ApiError('notFound', 'app not found'));
		const wrapper = open();
		await settle();
		input().value = 'notes';
		input().dispatchEvent(new Event('input'));
		await settle();
		confirmButton().click();
		await settle();

		expect(document.body.textContent).toContain(
			'Not found: it may have been removed already. (app not found)',
		);
		expect(wrapper.emitted('deleted')).toBeUndefined();
		expect(confirmButton().disabled).toBe(false);
	});

	it('on a main with subordinates, deletes everywhere only, and says so', async () => {
		const deleteApp = vi.spyOn(serverApi, 'deleteApp').mockResolvedValue(null);
		const wrapper = open('main');
		await settle();
		expect(document.body.textContent).toContain(
			'The app and all its data will be deleted on every server of the family, and its devices disconnected.',
		);
		expect(actions()).toEqual(['Cancel', 'Delete everywhere']);
		expect(button('Delete everywhere').disabled).toBe(true);

		await type('notes');
		button('Delete everywhere').click();
		await settle();
		expect(deleteApp).toHaveBeenCalledWith('notes', 'notes', 'family');
		expect(wrapper.emitted('deleted')).toEqual([['deletedEverywhere']]);
	});

	it('on a subordinate, deletes only on this server or everywhere, as chosen', async () => {
		const deleteApp = vi.spyOn(serverApi, 'deleteApp').mockResolvedValue(null);
		const wrapper = open('subordinate');
		await settle();
		const text = document.body.textContent ?? '';
		expect(text).toContain(
			"Only on this server: this server deletes its copy of the app's data and stops serving the app; the other servers of the family keep it",
		);
		expect(text).toContain(
			'Delete everywhere: the app and all its data are deleted on every server of the family',
		);
		// The milder first, after Cancel; neither before the id is typed.
		expect(actions()).toEqual(['Cancel', 'Only on this server', 'Delete everywhere']);
		expect(button('Only on this server').disabled).toBe(true);
		expect(button('Delete everywhere').disabled).toBe(true);

		await type('notes');
		button('Only on this server').click();
		await settle();
		expect(deleteApp).toHaveBeenCalledWith('notes', 'notes', 'here');
		expect(wrapper.emitted('deleted')).toEqual([['deletedHere']]);
		wrapper.unmount();
		document.body.innerHTML = '';

		const again = open('subordinate');
		await settle();
		await type('notes');
		button('Delete everywhere').click();
		await settle();
		expect(deleteApp).toHaveBeenLastCalledWith('notes', 'notes', 'family');
		expect(again.emitted('deleted')).toEqual([['deletedEverywhere']]);
	});

	it('on a subordinate, takes the milder action for Enter in the field', async () => {
		const deleteApp = vi.spyOn(serverApi, 'deleteApp').mockResolvedValue(null);
		open('subordinate');
		await settle();
		// The form's one submit button is Only on this server: Enter submits through it.
		const submits = [...document.querySelectorAll('button[type="submit"]')];
		expect(submits.map((b) => b.textContent?.trim())).toEqual(['Only on this server']);
		await type('notes');
		document.querySelector('form')?.dispatchEvent(new Event('submit'));
		await settle();
		expect(deleteApp).toHaveBeenCalledWith('notes', 'notes', 'here');
	});

	it('keeps the buttons it opened with while a poll changes where the server stands', async () => {
		vi.spyOn(serverApi, 'deleteApp').mockResolvedValue(null);
		const wrapper = open('subordinate');
		await settle();
		await wrapper.setProps({ standing: 'main' });
		await settle();
		expect(actions()).toEqual(['Cancel', 'Only on this server', 'Delete everywhere']);
	});
});
