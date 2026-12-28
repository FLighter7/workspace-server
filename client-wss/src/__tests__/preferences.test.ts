// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
	FOLDERS_KEY,
	forgetFolder,
	loadPreferences,
	preferences,
	PREFERENCES_KEY,
	recentFolders,
	rememberFolder,
	setLocale,
	setTheme,
} from '@/preferences';

beforeEach(() => {
	localStorage.clear();
	preferences.theme = 'system';
	preferences.locale = null;
});

afterEach(() => {
	vi.restoreAllMocks();
});

describe('preferences', () => {
	it('start from the system theme and the browser language', () => {
		expect(loadPreferences()).toEqual({ theme: 'system', locale: null });
	});

	it('keep a choice across a reload', () => {
		setTheme('dark');
		setLocale('pl');
		expect(JSON.parse(localStorage.getItem(PREFERENCES_KEY) ?? '')).toEqual({
			theme: 'dark',
			locale: 'pl',
		});
		expect(loadPreferences()).toEqual({ theme: 'dark', locale: 'pl' });
	});

	it('fall back to the defaults on corrupt or unknown values', () => {
		localStorage.setItem(PREFERENCES_KEY, '{not json');
		expect(loadPreferences()).toEqual({ theme: 'system', locale: null });

		localStorage.setItem(PREFERENCES_KEY, JSON.stringify({ theme: 'sepia', locale: 7 }));
		expect(loadPreferences()).toEqual({ theme: 'system', locale: null });
	});

	it('still hold a choice when storage refuses it', () => {
		vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
			throw new DOMException('full', 'QuotaExceededError');
		});
		setTheme('light');
		expect(preferences.theme).toBe('light');
	});
});

describe('the recent folders', () => {
	it('are the last five, each once, the latest first', () => {
		expect(recentFolders()).toEqual([]);
		for (const path of ['a', 'b', 'c', 'd', 'e', 'f', 'c']) rememberFolder(path);
		expect(recentFolders()).toEqual(['c', 'f', 'e', 'd', 'b']);
		forgetFolder('e');
		expect(recentFolders()).toEqual(['c', 'f', 'd', 'b']);
	});

	it('are none on corrupt or unknown values, and survive a storage that refuses', () => {
		localStorage.setItem(FOLDERS_KEY, '{not json');
		expect(recentFolders()).toEqual([]);
		localStorage.setItem(FOLDERS_KEY, JSON.stringify(['a', 7, null]));
		expect(recentFolders()).toEqual(['a']);
		vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
			throw new DOMException('full', 'QuotaExceededError');
		});
		expect(() => rememberFolder('b')).not.toThrow();
	});
});
