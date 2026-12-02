/** What the page's lists order by: connected now, and when last seen. */
export interface Presence {
	connected: boolean;
	lastSeen: string;
}

/** The connected ones first, then by when they were last seen, the latest first. */
export function byPresence(a: Presence, b: Presence): number {
	if (a.connected !== b.connected) return a.connected ? -1 : 1;
	return Date.parse(b.lastSeen) - Date.parse(a.lastSeen);
}

/**
 * The presence of a device by its apps' pairings: connected while any of them
 * is, and last seen when the latest of them was.
 */
export function presenceOf(pairings: Presence[]): Presence {
	return {
		connected: pairings.some((p) => p.connected),
		lastSeen: pairings.reduce(
			(latest, p) => (Date.parse(p.lastSeen) > Date.parse(latest) ? p.lastSeen : latest),
			pairings[0]?.lastSeen ?? '',
		),
	};
}
