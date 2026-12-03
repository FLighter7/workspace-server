import { describe, expect, it } from 'vitest';
import { byPresence, presenceOf, viaOf } from '../presence';

const at = (day: number): string => `2026-12-0${day}T10:00:00Z`;

describe('presence', () => {
	it('names the other servers only while no pairing is connected to this one', () => {
		expect(viaOf([])).toEqual([]);
		expect(viaOf([{ connected: false, lastSeen: at(1), via: ['Laptop'] }])).toEqual([]);
		expect(
			viaOf([
				{ connected: true, lastSeen: at(1), via: ['Laptop'] },
				{ connected: true, lastSeen: at(1), via: ['Tablet', 'Laptop'] },
			]),
		).toEqual(['Laptop', 'Tablet']);
		expect(
			viaOf([
				{ connected: true, lastSeen: at(1), via: ['Laptop'] },
				{ connected: true, lastSeen: at(1) },
			]),
		).toEqual([]);
	});

	it('orders the connected first, then the latest seen', () => {
		const list = [
			{ connected: false, lastSeen: at(2) },
			{ connected: true, lastSeen: at(1), via: ['Laptop'] },
			{ connected: false, lastSeen: at(3) },
		];
		expect([...list].sort(byPresence).map((p) => p.lastSeen)).toEqual([at(1), at(3), at(2)]);
		expect(presenceOf(list)).toEqual({ connected: true, lastSeen: at(3) });
	});
});
