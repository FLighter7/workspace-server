import { serverApi } from '@/api/client';
import type { Status } from '@/api/types';
import type { MessageKey } from '@/i18n';
import type { Message } from './messages';

export const RESTART_POLL_MS = 500;
export const RESTART_WAIT_MS = 30_000;
/** A move copies every file of the apps first, perhaps to a slow disk. */
export const MOVE_WAIT_MS = 30 * 60_000;

/**
 * Polls the status until done accepts it, then reloads the page, saying
 * meanwhile that the server restarts; after waitMs it says the server did not
 * come back.
 */
export async function waitRestart(
	say: (message: Message) => void,
	done: (status: Status) => boolean,
	{ waitMs = RESTART_WAIT_MS, saying = 'restarting' as MessageKey } = {},
): Promise<void> {
	say({ key: saying });
	const until = Date.now() + waitMs;
	while (Date.now() < until) {
		await new Promise((resolve) => setTimeout(resolve, RESTART_POLL_MS));
		try {
			if (done(await serverApi.status())) {
				location.reload();
				return;
			}
		} catch {
			// Stopped for the restart; try again.
		}
	}

	say({ key: 'restartFailed', error: true });
}
