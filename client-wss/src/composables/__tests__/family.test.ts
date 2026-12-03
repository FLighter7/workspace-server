import { afterEach, describe, expect, it } from 'vitest';
import type { UpstreamStatus } from '@/api/types';
import { askScope, doneKey, everywhereKey, standingOf } from '../family';
import { ask, choose, confirmState, settle } from '../useConfirm';

const link = (change: Partial<UpstreamStatus>): UpstreamStatus => ({
	linked: false,
	connected: false,
	halted: false,
	apps: [],
	subordinates: 0,
	term: 0,
	...change,
});

afterEach(() => {
	settle(null);
	confirmState.question = null;
});

describe('standingOf', () => {
	it('tells a main alone, a main with subordinates and a subordinate apart', () => {
		expect(standingOf(link({}))).toBe('alone');
		expect(standingOf(link({ subordinates: 2 }))).toBe('main');
		expect(standingOf(link({ linked: true }))).toBe('subordinate');
	});

	it('takes a link not read yet for a main alone, which deletes everywhere', () => {
		expect(standingOf(null)).toBe('alone');
		expect(standingOf(undefined)).toBe('alone');
	});
});

describe('the words of a deletion', () => {
	it('name the button that deletes everywhere by where the server stands', () => {
		expect(everywhereKey('delete', 'alone')).toBe('delete');
		expect(everywhereKey('delete', 'main')).toBe('deleteEverywhere');
		expect(everywhereKey('disconnect', 'subordinate')).toBe('disconnectEverywhere');
	});

	it('say what a deletion came to', () => {
		expect(doneKey('delete', 'alone', 'family')).toBe('deleted');
		expect(doneKey('delete', 'main', 'family')).toBe('deletedEverywhere');
		expect(doneKey('delete', 'subordinate', 'here')).toBe('deletedHere');
		expect(doneKey('disconnect', 'alone', 'family')).toBe('disconnected');
		expect(doneKey('disconnect', 'subordinate', 'family')).toBe('disconnectedEverywhere');
		expect(doneKey('disconnect', 'subordinate', 'here')).toBe('disconnectedHere');
	});
});

describe('askScope', () => {
	const question = {
		title: 'disconnectTitle',
		name: 'Phone',
		verb: 'disconnect',
		text: { alone: 'removeText', main: 'removeFamilyText', subordinate: 'removeChoiceText' },
	} as const;

	it('offers only on this server on a subordinate, before everywhere', async () => {
		const scope = askScope('subordinate', question);
		expect(confirmState.question).toEqual({
			title: 'disconnectTitle',
			name: 'Phone',
			text: 'removeChoiceText',
			ok: 'disconnectEverywhere',
			other: 'onlyHere',
		});
		settle('other');
		expect(await scope).toBe('here');
	});

	it('offers everywhere alone on a main', async () => {
		const scope = askScope('main', question);
		expect(confirmState.question?.other).toBeUndefined();
		expect(confirmState.question?.ok).toBe('disconnectEverywhere');
		expect(confirmState.question?.text).toBe('removeFamilyText');
		settle('ok');
		expect(await scope).toBe('family');

		const alone = askScope('alone', question);
		expect(confirmState.question?.ok).toBe('disconnect');
		expect(confirmState.question?.text).toBe('removeText');
		settle('ok');
		expect(await alone).toBe('family');
	});

	it('resolves to null when the question is cancelled', async () => {
		const scope = askScope('subordinate', question);
		settle(null);
		expect(await scope).toBeNull();
	});
});

describe('choose and ask', () => {
	const question = { title: 'stopTitle', text: 'stopText', ok: 'stopOk' } as const;

	it('ask takes only ok for a yes', async () => {
		const yes = ask(question);
		settle('ok');
		expect(await yes).toBe(true);

		const other = ask({ ...question, other: 'onlyHere' });
		settle('other');
		expect(await other).toBe(false);
	});

	it('cancels a question still open when another is asked', async () => {
		const first = choose(question);
		const second = choose(question);
		expect(await first).toBeNull();
		settle('ok');
		expect(await second).toBe('ok');
		expect(confirmState.open).toBe(false);
	});
});
