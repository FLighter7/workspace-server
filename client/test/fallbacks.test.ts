import { describe, expect, it } from 'vitest';
import type { Pairing, PairingStore } from '../src/PairingStore.js';
import {
	CHANGE_DEBOUNCE_MS,
	MAIN_GRACE_MS,
	SyncEngine,
	type SyncAdapter,
	type SyncState,
} from '../src/SyncEngine.js';
import { FakeServer } from '../src/testing/FakeServer.js';
import { DATA } from './engineHarness.js';
import { CODE, makePairing, settle } from './fixtures.js';

/*
 * A main and its subordinate, as two fake servers, each listing the other
 * in its welcome: the device pairs with one of them, learns the other from
 * its welcome, and syncs with it when the paired server is out of reach.
 * Every server of the family admits the same devices, so they share their
 * device registry; a test that pairs on the subordinate gives the main its
 * own, which has not heard of the device yet. A tablet, a second
 * subordinate, can be reached too, but no server lists it unless a test
 * says so.
 */

interface Timer {
	callback: () => void;
	ms: number;
	cleared: boolean;
}

/** One deferred promise, for a server that answers only when the test says. */
function gate(): { promise: Promise<void>; open: () => void } {
	let open = (): void => undefined;
	const promise = new Promise<void>((resolve) => {
		open = resolve;
	});

	return { promise, open };
}

function setup(options: { fallbacks?: boolean } = {}) {
	const main = new FakeServer();
	main.role = 'main';
	main.port = 47801;
	const sub = new FakeServer();
	sub.serverId = 'S2';
	sub.name = 'Laptop';
	sub.hosts = ['b.local', '192.168.1.6'];
	sub.port = 47802;
	sub.fingerprint = Array.from({ length: 32 }, () => 'CD').join(':');
	sub.role = 'subordinate';
	sub.devices = main.devices;
	const tablet = new FakeServer();
	Object.assign(tablet, { serverId: 'S3', name: 'Tablet', port: 47803, role: 'subordinate' });
	tablet.hosts = ['c.local', '192.168.1.7'];
	tablet.fingerprint = Array.from({ length: 32 }, () => 'EF').join(':');
	tablet.devices = main.devices;
	main.servers = [sub.entry()];
	sub.servers = [main.entry()];

	const state = {
		pairing: makePairing({
			...main.entry(),
			fallbacks: options.fallbacks === false ? undefined : [sub.entry()],
		}) as Pairing | null,
		changeCount: 0,
	};
	if (state.pairing && !state.pairing.fallbacks) delete state.pairing.fallbacks;
	const timers: Timer[] = [];
	const states: SyncState[] = [];
	// A document that is never merged: an empty server gets one write.
	const adapter: SyncAdapter = {
		changeCount: () => state.changeCount,
		select: () => [DATA],
		plan: (_listing, read) => ({
			put: read.length === 0 ? [{ doc: DATA, body: new TextEncoder().encode('{"notes":[]}') }] : [],
		}),
	};
	const pairingStore: PairingStore = {
		load: () => (state.pairing ? structuredClone(state.pairing) : null),
		save: (pairing) => {
			state.pairing = structuredClone(pairing);
		},
		clear: () => {
			state.pairing = null;
		},
	};
	const engine = new SyncEngine({
		app: 'notes',
		pairingStore,
		adapter,
		onState: (next) => states.push(next),
		deviceName: () => 'iPhone Safari',
		connect: FakeServer.route(main, sub, tablet),
		now: () => new Date('2026-11-12T12:00:00.000Z'),
		timers: {
			set: (callback, ms) => {
				timers.push({ callback, ms, cleared: false });
				return timers.length - 1;
			},
			clear: (handle) => {
				timers[handle as number].cleared = true;
			},
		},
	});
	const pending = (): Timer[] => timers.filter((timer) => !timer.cleared);
	const last = (): SyncState => states[states.length - 1];

	/** Fires the pending timer of `ms`, and lets what it starts run. */
	async function fire(ms: number): Promise<void> {
		const timer = pending().find((t) => t.ms === ms);
		expect(timer).toBeDefined();
		if (!timer) return;
		timer.cleared = true;
		timer.callback();
		await settle();
	}

	return { main, sub, tablet, state, states, engine, pending, last, fire };
}

describe('SyncEngine with fallback servers', () => {
	it('learns the family’s other servers from the main’s welcome', async () => {
		const { engine, state, last, main, sub } = setup({ fallbacks: false });

		engine.start(true);
		await settle();

		expect(state.pairing?.fallbacks).toEqual([sub.entry()]);
		expect(last()).toMatchObject({ status: 'connected', serverName: 'Desk', via: null });
		expect(main.log.filter((entry) => entry === 'connect')).toHaveLength(1);
	});

	it('pairing keeps the servers the welcome lists', async () => {
		const { engine, state, main, sub } = setup({ fallbacks: false });
		state.pairing = null;
		engine.start(true);

		await engine.pair({ ...CODE, ...main.entry() });

		const saved = state.pairing as Pairing | null;
		expect(saved?.serverId).toBe(main.serverId);
		expect(saved?.fallbacks).toEqual([sub.entry()]);
	});

	it('takes the main at once when it answers as one, and closes the rest', async () => {
		const { engine, last, main, sub, pending } = setup();

		engine.start(true);
		await settle();

		expect(last()).toMatchObject({ status: 'connected', via: null });
		expect(main.log).toContain('head#1');
		expect(sub.log).toEqual(['connect', 'hello#1', 'close#1']);
		expect(pending()).toEqual([]);
	});

	it('prefers the main when it answers within the grace period', async () => {
		const { engine, last, main, sub, pending } = setup();
		const slow = gate();
		main.connectGate = slow.promise;

		engine.start(true);
		await settle();
		expect(sub.log).toEqual(['connect', 'hello#1']);
		expect(last().status).toBe('connecting');
		expect(pending().map((timer) => timer.ms)).toEqual([MAIN_GRACE_MS]);

		slow.open();
		await settle();

		expect(last()).toMatchObject({ status: 'connected', via: null });
		expect(main.log).toContain('head#1');
		expect(sub.log).toEqual(['connect', 'hello#1', 'close#1']);
		expect(pending()).toEqual([]);
	});

	it('falls back to a subordinate after the grace period while the main does not answer', async () => {
		const { engine, last, main, sub, state, fire } = setup();
		main.connectGate = new Promise(() => undefined); // away: the attempt hangs

		engine.start(true);
		await settle();
		await fire(MAIN_GRACE_MS);

		expect(last()).toMatchObject({ status: 'connected', serverName: 'Desk', via: 'Laptop' });
		expect(sub.log).toEqual([
			'connect',
			'hello#1',
			'head#1',
			'list#1',
			'begin#1',
			'put#1',
			'commit#1',
		]);
		expect(state.pairing?.lastRevision).toBe(sub.revision);
	});

	it('falls back at once when the main has failed', async () => {
		const { engine, last, main, sub, pending } = setup();
		main.connectError = 'connectTimeout';

		engine.start(true);
		await settle();

		expect(last()).toMatchObject({ status: 'connected', via: 'Laptop' });
		expect(sub.log).toContain('head#1');
		expect(pending()).toEqual([]);
	});

	it('keeps what the subordinate’s welcome says about it', async () => {
		const { engine, main, sub, state } = setup();
		main.connectError = 'connectTimeout';
		sub.hosts = ['b.local', '10.0.0.9'];

		engine.start(true);
		await settle();

		expect(state.pairing?.hosts).toEqual(main.hosts);
		expect(state.pairing?.fallbacks).toEqual([{ ...sub.entry(), hosts: ['b.local', '10.0.0.9'] }]);
	});

	it('takes the list a subordinate’s welcome names too: it replaces the one the main named', async () => {
		const { engine, main, sub, tablet, state } = setup();
		main.connectError = 'connectTimeout';
		sub.servers = [main.entry(), tablet.entry()];

		engine.start(true);
		await settle();

		expect(state.pairing?.serverId).toBe(main.serverId);
		expect(state.pairing?.fallbacks).toEqual([sub.entry(), tablet.entry()]);
	});

	it('leaves the list as it is when a welcome names none, as an older server’s does', async () => {
		const { engine, main, sub, tablet, state } = setup();
		main.connectError = 'connectTimeout';
		if (state.pairing) state.pairing.fallbacks = [sub.entry(), tablet.entry()];
		sub.servers = undefined;

		engine.start(true);
		await settle();

		expect(state.pairing?.fallbacks).toEqual([sub.entry(), tablet.entry()]);
	});

	it('shares lastRevision: a subordinate holding the same documents is not read again', async () => {
		const { engine, main, sub, state } = setup();
		engine.start(true);
		await settle();
		expect(state.pairing?.lastRevision).toBe(main.revision);
		expect(state.pairing?.lastRevision).toBe(main.revision);

		// The subordinate pulled the main's documents: same bytes, same etags, same revision.
		sub.storeDocument(DATA, main.document(DATA) ?? '');
		expect(sub.revision).toBe(main.revision);
		main.connectError = 'connectTimeout';
		engine.setVisible(false);
		engine.setVisible(true);
		await settle();

		expect(sub.log).toEqual(['connect', 'hello#1', 'close#1', 'connect', 'hello#2', 'head#2']);
	});

	it('drops the servers the main no longer lists', async () => {
		const { engine, main, state } = setup();
		main.servers = [];

		engine.start(true);
		await settle();

		expect(state.pairing).not.toHaveProperty('fallbacks');
	});

	it('does not take a welcome from a server outside the set', async () => {
		const { engine, last, main, sub, state } = setup();
		main.connectError = 'connectTimeout';
		sub.serverId = 'OTHER';

		engine.start(true);
		await settle();

		expect(last()).toMatchObject({ status: 'unreachable', via: null });
		expect(sub.log).toEqual(['connect', 'hello#1', 'close#1']);
		expect(state.pairing?.fallbacks).toHaveLength(1);
	});

	it('stops with serverChanged when the paired server’s address answers as another', async () => {
		const { engine, last, main, pending } = setup();
		main.serverId = 'OTHER';

		engine.start(true);
		await settle();

		expect(last()).toMatchObject({ status: 'error', error: { code: 'serverChanged' } });
		expect(pending()).toEqual([]);
	});

	it('a subordinate refusing the device does not stop sync: it may not know it yet', async () => {
		const { engine, last, main, sub, pending } = setup();
		main.connectError = 'connectTimeout';
		sub.helloError = 'badToken';

		engine.start(true);
		await settle();

		expect(last()).toMatchObject({ status: 'unreachable', error: { code: 'connectTimeout' } });
		expect(pending().map((timer) => timer.ms)).toEqual([2000]);
	});

	it('the main refusing the device stops sync, whatever a subordinate answers', async () => {
		const { engine, last, main, pending } = setup();
		main.helloError = 'badToken';

		engine.start(true);
		await settle();

		expect(last()).toMatchObject({ status: 'error', error: { code: 'badToken' } });
		expect(pending()).toEqual([]);
	});

	it('hiding while it waits for the main closes every attempt and its timer', async () => {
		const { engine, main, sub, pending } = setup();
		const slow = gate();
		main.connectGate = slow.promise;
		engine.start(true);
		await settle();

		engine.setVisible(false);
		await settle();
		expect(sub.log).toEqual(['connect', 'hello#1', 'close#1']);
		expect(pending()).toEqual([]);

		slow.open();
		await settle();
		expect(main.log).toEqual(['connect', 'close#1']);
	});

	it('a subordinate that answers and then goes away is not taken', async () => {
		const { engine, last, main, sub } = setup();
		main.connectError = 'connectTimeout';
		const slow = gate();
		sub.connectGate = slow.promise;
		engine.start(true);
		await settle();
		slow.open();
		await settle();
		expect(last().via).toBe('Laptop');

		sub.clients[0].drop();
		await settle();

		expect(last()).toMatchObject({ status: 'unreachable', via: null });
	});

	describe('a family that switched its main', () => {
		/** The laptop took the main's role over at term 1; the desk follows it. */
		function switched(options: { deskAway?: boolean } = {}) {
			const s = setup();
			s.sub.role = 'main';
			s.sub.term = 1;
			s.main.role = 'subordinate';
			if (options.deskAway) s.main.connectError = 'connectTimeout';
			return s;
		}

		it('follows the new main after a planned switch: it becomes the paired server', async () => {
			const { engine, last, main, sub, state } = switched();

			engine.start(true);
			await settle();

			expect(last()).toMatchObject({ status: 'connected', serverName: 'Laptop', via: null });
			expect(state.pairing).toMatchObject({ serverId: sub.serverId, port: sub.port, term: 1 });
			expect(state.pairing?.fallbacks).toEqual([main.entry()]);
			expect(state.pairing?.device).toBe('dev1');

			// The next connection takes the new main at once.
			engine.setVisible(false);
			engine.setVisible(true);
			await settle();
			expect(last()).toMatchObject({ status: 'connected', via: null });
			expect(sub.log.filter((entry) => entry === 'connect')).toHaveLength(2);
		});

		it('follows the new main after a forced switch, the old main gone for good', async () => {
			const { engine, last, sub, state } = switched({ deskAway: true });

			engine.start(true);
			await settle();

			expect(last()).toMatchObject({ status: 'connected', serverName: 'Laptop', via: null });
			expect(state.pairing?.serverId).toBe(sub.serverId);
			expect(state.pairing?.lastRevision).toBe(sub.revision);
		});

		it('only the new main’s refusals stop sync once it is the paired server', async () => {
			const { engine, last, main } = switched();
			engine.start(true);
			await settle();

			main.helloError = 'badToken';
			engine.setVisible(false);
			engine.setVisible(true);
			await settle();

			expect(last()).toMatchObject({ status: 'connected', via: null });
		});

		it('does not follow a main of a lower term than the one it knows', async () => {
			const { engine, last, main, sub, state } = setup();
			if (state.pairing) state.pairing.term = 2;
			main.connectError = 'connectTimeout';
			sub.role = 'main'; // an old main, say, unlinked from the family
			sub.term = 1;

			engine.start(true);
			await settle();

			expect(last()).toMatchObject({ status: 'connected', via: 'Laptop' });
			expect(state.pairing).toMatchObject({ serverId: main.serverId, term: 2 });
		});

		it('takes the main of the higher term while the family is split', async () => {
			const { engine, last, main, sub, tablet, state } = setup();
			Object.assign(tablet, { role: 'main', term: 2 });
			sub.role = 'main';
			sub.term = 1;
			main.role = 'subordinate';
			if (state.pairing) state.pairing.fallbacks = [sub.entry(), tablet.entry()];

			engine.start(true);
			await settle();

			expect(last()).toMatchObject({ status: 'connected', serverName: 'Tablet', via: null });
			expect(state.pairing).toMatchObject({ serverId: 'S3', term: 2 });
		});

		it('remembers the term its paired main names', async () => {
			const { engine, main, state } = setup();
			main.term = 3;

			engine.start(true);
			await settle();

			expect(state.pairing?.term).toBe(3);
		});
	});

	describe('a device paired with a subordinate', () => {
		/**
		 * A family of the desk (the main), the laptop and the tablet, each
		 * listing the other two. The device pairs on the laptop: the laptop's
		 * registry has it at once, the desk's and the tablet's only once the
		 * laptop's next link has carried it there.
		 */
		async function pairedWithLaptop() {
			const s = setup({ fallbacks: false });
			s.state.pairing = null;
			s.main.devices = new Map(s.main.devices);
			s.tablet.devices = new Map(s.main.devices);
			s.main.servers = [s.sub.entry(), s.tablet.entry()];
			s.sub.servers = [s.main.entry(), s.tablet.entry()];
			s.tablet.servers = [s.main.entry(), s.sub.entry()];
			s.engine.start(true);

			await s.engine.pair({ ...CODE, ...s.sub.entry() });

			/** The laptop's next link carries the device to the desk, and the device's write. */
			const admitOnMain = (): void => {
				const pairing = s.state.pairing as Pairing;
				s.main.devices.set(pairing.device, pairing.token);
				s.main.storeDocument(DATA, s.sub.document(DATA) ?? '');
			};

			return { ...s, admitOnMain };
		}

		it('learns the main and the other subordinates from the subordinate’s welcome', async () => {
			const { state, last, main, sub, tablet } = await pairedWithLaptop();

			expect(state.pairing).toMatchObject({
				serverId: sub.serverId,
				name: 'Laptop',
				port: sub.port,
				fingerprint: sub.fingerprint,
			});
			expect(state.pairing?.fallbacks).toEqual([main.entry(), tablet.entry()]);
			expect(state.pairing).not.toHaveProperty('term');
			expect(last()).toMatchObject({ status: 'connected', serverName: 'Laptop', via: null });
			expect(sub.text(DATA)).not.toBeNull();
		});

		it('syncs with the subordinate while the main refuses the device, and does not stop', async () => {
			const { engine, state, last, main, sub, tablet, pending } = await pairedWithLaptop();
			const paired = state.pairing;

			engine.setVisible(false);
			engine.setVisible(true);
			await settle();

			expect(main.log).toEqual(['connect', 'hello#1', 'close#1']);
			expect(tablet.log).toEqual(['connect', 'hello#1', 'close#1']);
			expect(sub.log.slice(-3)).toEqual(['connect', 'hello#2', 'head#2']);
			expect(last()).toMatchObject({
				status: 'connected',
				serverName: 'Laptop',
				via: null,
				error: null,
			});
			expect(state.pairing).toEqual(paired);
			expect(pending()).toEqual([]);

			// Sync goes on: another device's write on the laptop is read.
			sub.storeDocument(DATA, '{"notes":["other"]}');
			await engine.syncNow();
			expect(sub.log.slice(-3)).toEqual(['head#2', 'list#2', 'get#2']);
			expect(last()).toMatchObject({ status: 'connected', error: null });
		});

		it('moves its pairing to the main once the main knows it, and keeps syncing', async () => {
			const { engine, state, last, main, sub, tablet, admitOnMain, fire } =
				await pairedWithLaptop();
			const { device, token, lastRevision } = state.pairing as Pairing;
			admitOnMain();

			engine.setVisible(false);
			engine.setVisible(true);
			await settle();

			expect(state.pairing).toMatchObject({
				serverId: main.serverId,
				name: 'Desk',
				port: main.port,
				fingerprint: main.fingerprint,
				hosts: main.hosts,
				device,
				token,
				lastRevision,
			});
			expect(state.pairing?.fallbacks).toEqual([sub.entry(), tablet.entry()]);
			expect(last()).toMatchObject({ status: 'connected', serverName: 'Desk', via: null });
			// The desk holds the set the device last synced: nothing to read.
			expect(main.log).toEqual(['connect', 'hello#1', 'head#1']);

			// A local edit goes to the desk now.
			state.changeCount++;
			engine.localChanged();
			await fire(CHANGE_DEBOUNCE_MS);
			expect(main.log.slice(-3)).toEqual(['head#1', 'list#1', 'get#1']);

			// The next connection takes the desk at once; the laptop's refusals stop nothing now.
			sub.helloError = 'badToken';
			engine.setVisible(false);
			engine.setVisible(true);
			await settle();
			expect(main.log.slice(-2)).toEqual(['hello#2', 'head#2']);
			expect(last()).toMatchObject({ status: 'connected', serverName: 'Desk', via: null });
		});
	});
});
