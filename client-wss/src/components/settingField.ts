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
	/** A port: digits alone, typed as text so that the browser draws no spin buttons. */
	numeric?: boolean;
	rules: ((value: string) => true | string)[];
	/**
	 * Saves a changed value, saying in the dialog what it came to meanwhile.
	 * Resolves to true when the dialog may close; the dialog stays busy until it
	 * resolves, and shows what it throws.
	 */
	save: (value: string, say: (message: Message) => void) => Promise<boolean>;
}
