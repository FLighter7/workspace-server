import type { Scope, UpstreamStatus } from '@/api/types';
import type { MessageKey } from '@/i18n';
import { choose } from './useConfirm';

/**
 * Where this server stands in its family, which decides where a deletion of
 * an app or a device can reach: a main alone deletes on itself, which is the
 * whole family; a main with subordinates deletes everywhere only, since they
 * sync through it; a subordinate deletes everywhere, or only on itself.
 */
export type Standing = 'alone' | 'main' | 'subordinate';

/** The standing the link tells; a link not read yet is taken for a main alone. */
export function standingOf(upstream: UpstreamStatus | null | undefined): Standing {
	if (upstream?.linked) return 'subordinate';
	return (upstream?.subordinates ?? 0) > 0 ? 'main' : 'alone';
}

/** The words of a deletion's buttons and of what is said after it, by its verb. */
const WORDS = {
	delete: {
		ok: 'delete',
		everywhere: 'deleteEverywhere',
		done: 'deleted',
		doneHere: 'deletedHere',
		doneEverywhere: 'deletedEverywhere',
	},
	disconnect: {
		ok: 'disconnect',
		everywhere: 'disconnectEverywhere',
		done: 'disconnected',
		doneHere: 'disconnectedHere',
		doneEverywhere: 'disconnectedEverywhere',
	},
} as const satisfies Record<string, Record<string, MessageKey>>;

export type Verb = keyof typeof WORDS;

/** The button that deletes everywhere: "Delete", or "Delete everywhere" in a family. */
export function everywhereKey(verb: Verb, standing: Standing): MessageKey {
	return standing === 'alone' ? WORDS[verb].ok : WORDS[verb].everywhere;
}

/** What a deletion came to, to be said once it is done. */
export function doneKey(verb: Verb, standing: Standing, scope: Scope): MessageKey {
	if (standing === 'alone') return WORDS[verb].done;
	return scope === 'here' ? WORDS[verb].doneHere : WORDS[verb].doneEverywhere;
}

export interface DeletionQuestion {
	title: MessageKey;
	/** The {name} in the title. */
	name: string;
	verb: Verb;
	/** What the deletion does, for each standing. */
	text: Record<Standing, MessageKey>;
}

/**
 * Asks before deleting an app or a device, with the buttons the standing
 * offers: on a subordinate "Only on this server" before the one that deletes
 * everywhere. Resolves to the scope chosen, or null when the question was
 * cancelled.
 */
export async function askScope(
	standing: Standing,
	question: DeletionQuestion,
): Promise<Scope | null> {
	const answer = await choose({
		title: question.title,
		name: question.name,
		text: question.text[standing],
		ok: everywhereKey(question.verb, standing),
		other: standing === 'subordinate' ? 'onlyHere' : undefined,
	});
	if (answer === 'other') return 'here';
	return answer === 'ok' ? 'family' : null;
}
