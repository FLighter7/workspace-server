// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '@/api/client';
import { errorKey, errorMessage } from '../messages';
import { browserName, deviceLabel } from '../deviceKind';
import { byPresence, presenceOf } from '../presence';
import { haltedKey, upstreamError } from '../upstream';
import { formatLeft } from '../usePairingCode';
import { formatBytes, formatWhen } from '../useFormat';
import { startPolling } from '../usePolling';

describe('formatBytes', () => {
	it.each([
		[0, 'en', '0 bytes'],
		[1023, 'en', '1,023 bytes'],
		[1536, 'en', '1.5 kB'],
		[52_428_800, 'en', '50 MB'],
		[2_147_483_648, 'en', '2 GB'],
		[1_099_511_627_776, 'en', '1 TB'],
		[3 * 1_099_511_627_776, 'en', '3 TB'],
	])('%d in %s is %s', (bytes, lang, want) => {
		expect(formatBytes(bytes, lang)).toBe(want);
	});

	it('writes the unit in the language', () => {
		expect(formatBytes(1536, 'ru')).toMatch(/^1,5\sкБ$/);
	});
});

describe('formatLeft', () => {
	it.each([
		[600, '10:00'],
		[61, '1:01'],
		[9, '0:09'],
	])('%d seconds is %s', (seconds, want) => {
		expect(formatLeft(seconds)).toBe(want);
	});
});

describe('errorMessage', () => {
	it("maps the server's codes to the page's texts, and keeps its detail", () => {
		expect(errorMessage(new ApiError('exists', 'app "todo" exists'))).toEqual({
			key: 'errExists',
			detail: 'app "todo" exists',
			error: true,
		});
		expect(errorKey(new ApiError('changed', ''))).toBe('errDataChanged');
		expect(errorKey(new ApiError('network', ''))).toBe('errNetwork');
		expect(errorKey(new ApiError('followsMain', ''))).toBe('errFollowsMain');
	});

	it('reads an unknown code, or no ApiError at all, as internal', () => {
		expect(errorKey(new ApiError('teapot', ''))).toBe('errInternal');
		expect(errorKey(new TypeError('x'))).toBe('errInternal');
		expect(errorKey('boom')).toBe('errInternal');
	});
});

describe('startPolling', () => {
	afterEach(() => {
		vi.useRealTimers();
		vi.restoreAllMocks();
	});

	it('calls now, then each interval after the previous call, until stopped', async () => {
		vi.useFakeTimers();
		const fn = vi.fn(async () => {});
		const stop = startPolling(fn, 1000);
		await vi.advanceTimersByTimeAsync(0);
		expect(fn).toHaveBeenCalledTimes(1);

		await vi.advanceTimersByTimeAsync(2000);
		expect(fn).toHaveBeenCalledTimes(3);

		stop();
		await vi.advanceTimersByTimeAsync(5000);
		expect(fn).toHaveBeenCalledTimes(3);
	});

	it('skips the calls while the page is hidden', async () => {
		vi.useFakeTimers();
		const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
		const fn = vi.fn(async () => {});
		const stop = startPolling(fn, 1000);
		await vi.advanceTimersByTimeAsync(3000);
		expect(fn).not.toHaveBeenCalled();

		visibility.mockReturnValue('visible');
		await vi.advanceTimersByTimeAsync(1000);
		expect(fn).toHaveBeenCalledTimes(1);
		stop();
	});
});

describe('upstreamError', () => {
	it("maps the main's reasons and the API's codes, keeping the detail", () => {
		expect(upstreamError(new ApiError('upstream', 'gone', 'connectTimeout'))).toEqual({
			key: 'linkUnreachable',
			detail: 'gone',
			error: true,
		});
		expect(upstreamError(new ApiError('upstream', '', 'notMain')).key).toBe('linkNotMain');
		expect(upstreamError(new ApiError('hasSubordinates', '')).key).toBe('linkHasSubordinates');
		expect(upstreamError(new ApiError('invalid', '')).key).toBe('linkInvalidCode');
	});

	it("takes an action's own words for a reason, and falls back to the generic texts", () => {
		const unreachable = new ApiError('upstream', '', 'unreachable');
		expect(upstreamError(unreachable, { unreachable: 'inviteUnreachable' }).key).toBe(
			'inviteUnreachable',
		);
		expect(upstreamError(new ApiError('upstream', '', 'teapot')).key).toBe('errInternal');
		expect(upstreamError(new ApiError('network', '')).key).toBe('errNetwork');
	});

	it('says what a halted link means', () => {
		expect(haltedKey('badToken')).toBe('haltedRemoved');
		expect(haltedKey('protocol')).toBe('haltedTooOld');
		expect(haltedKey(undefined)).toBe('haltedOther');
	});
});

describe('formatWhen', () => {
	// Noon UTC: the same day in any zone a test runs in.
	const now = new Date('2026-11-22T12:00:00Z');

	it('leaves the year out while it is this one', () => {
		expect(formatWhen('2026-11-03T12:00:00Z', 'en', now)).toMatch(/^Nov 3, \d/);
		expect(formatWhen('2026-11-03T12:00:00Z', 'ru', now)).toMatch(/^3 нояб\., \d/);
	});

	it('names the year of another one', () => {
		expect(formatWhen('2025-11-03T12:00:00Z', 'en', now)).toMatch(/^Nov 3, 2025, \d/);
		expect(formatWhen('2025-11-03T12:00:00Z', 'ru', now)).toMatch(/^3 нояб\. 2025 г\., \d/);
	});
});

describe('byPresence', () => {
	it('puts the connected first, then the latest seen', () => {
		const list = [
			{ id: 'old', connected: false, lastSeen: '2026-11-01T10:00:00Z' },
			{ id: 'on-old', connected: true, lastSeen: '2026-11-02T10:00:00Z' },
			{ id: 'new', connected: false, lastSeen: '2026-11-20T10:00:00Z' },
			{ id: 'on-new', connected: true, lastSeen: '2026-11-21T10:00:00Z' },
		];
		expect(list.sort(byPresence).map((d) => d.id)).toEqual(['on-new', 'on-old', 'new', 'old']);
	});
});

describe('presenceOf', () => {
	it('is connected while any pairing is, and last seen when the latest was', () => {
		expect(
			presenceOf([
				{ connected: false, lastSeen: '2026-11-01T10:00:00Z' },
				{ connected: true, lastSeen: '2026-11-03T10:00:00Z' },
				{ connected: false, lastSeen: '2026-11-02T10:00:00Z' },
			]),
		).toEqual({ connected: true, lastSeen: '2026-11-03T10:00:00Z' });
		expect(presenceOf([{ connected: false, lastSeen: '2026-11-01T10:00:00Z' }])).toEqual({
			connected: false,
			lastSeen: '2026-11-01T10:00:00Z',
		});
	});
});

describe('browserName', () => {
	it.each([
		['Mac Chrome', 'Chrome'],
		['iPhone Safari (PWA)', 'Safari (PWA)'],
		['Windows Edge', 'Edge'],
		['Device Browser', 'Browser'],
		// A name an app gave otherwise is kept whole.
		["Alex's laptop", "Alex's laptop"],
		['iPhone', 'iPhone'],
		['MacBook Chrome', 'MacBook Chrome'],
	])('%s is %s', (name, want) => {
		expect(browserName(name)).toBe(want);
	});
});

describe('deviceLabel', () => {
	const machines = [
		{ id: 'M1', name: 'Виндовс' },
		{ id: 'M2', name: 'Windows' },
		{ id: 'M3', name: 'Device Browser' },
	];
	const pairing = (name: string, machine?: string) => ({
		id: 'P',
		app: 'todo',
		name,
		machine,
		pairedAt: '2026-11-01T10:00:00Z',
		lastSeen: '2026-11-01T10:00:00Z',
		connected: false,
	});

	it.each([
		// Renamed: the device's name, then the pairing's.
		['Windows Chrome', 'M1', 'Виндовс (Windows Chrome)'],
		// The server's name for a new device, of the start of its pairing's: nothing to add.
		['Windows Chrome', 'M2', 'Windows Chrome'],
		['Device Browser', 'M3', 'Device Browser'],
		// A device the server does not name.
		['Windows Chrome', 'M9', 'Windows Chrome'],
		['Windows Chrome', undefined, 'Windows Chrome'],
	])('%s on %s is %s', (name, machine, want) => {
		expect(deviceLabel(pairing(name, machine), machines)).toBe(want);
	});
});
