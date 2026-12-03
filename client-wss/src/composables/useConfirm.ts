import { reactive } from 'vue';
import type { MessageKey } from '@/i18n';

export interface Question {
	title: MessageKey;
	/** The {name} in the title, shown isolated. */
	name?: string;
	text: MessageKey;
	ok: MessageKey;
	/**
	 * A second action, milder than ok, shown between Cancel and it; choose
	 * resolves to "other" when it is taken.
	 */
	other?: MessageKey;
}

/** The button a question was answered with; null: none, the question was cancelled. */
export type Answer = 'ok' | 'other' | null;

/** The one confirmation dialog's state; ConfirmDialog renders it. */
export const confirmState = reactive<{ open: boolean; question: Question | null }>({
	open: false,
	question: null,
});

let answer: ((choice: Answer) => void) | null = null;

/**
 * Shows a modal question and resolves to the button it was answered with. A
 * question asked meanwhile cancels this one.
 */
export function choose(question: Question): Promise<Answer> {
	answer?.(null);
	confirmState.question = question;
	confirmState.open = true;

	return new Promise((resolve) => {
		answer = resolve;
	});
}

/** Shows a modal question and resolves to true when the user confirms with ok. */
export async function ask(question: Question): Promise<boolean> {
	return (await choose(question)) === 'ok';
}

/** Closes the question with the user's answer; closing it any other way is null. */
export function settle(choice: Answer): void {
	confirmState.open = false;
	answer?.(choice);
	answer = null;
}
