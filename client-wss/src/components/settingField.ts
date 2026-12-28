import type { Message } from '@/composables/messages';
import type { MessageKey } from '@/i18n';

/** One of the server's settings, as SettingDialog changes it. */
export interface SettingField {
	/** The dialog's title: the name of the button that opened it. */
	title: MessageKey;
	label: MessageKey;
	hint: MessageKey;
	/** The hint warns of what a change brings: the theme's warning colour. */
	warning?: boolean;
	/** The value now. */
	value: string;
	/** The value is only offered: Save runs even when it is left as it is. */
	unsaved?: boolean;
	/** The button that saves, when that is not "Save". */
	ok?: MessageKey;
	/** A port: digits alone, typed as text so that the browser draws no spin buttons. */
	numeric?: boolean;
	rules: ((value: string) => true | string)[];
	/**
	 * Chooses the value in the system's window instead of typing it, starting
	 * from the value in the field: a folder. Resolves to null when the window was
	 * closed without a choice; aborting signal closes the window.
	 */
	pick?: (start: string, signal: AbortSignal) => Promise<string | null>;
	/**
	 * Saves a changed value, saying in the dialog what it came to meanwhile.
	 * Resolves to true when the dialog may close; the dialog stays busy until it
	 * resolves, and shows what it throws.
	 */
	save: (value: string, say: (message: Message) => void) => Promise<boolean>;
}
