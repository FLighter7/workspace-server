import { ref, watch, type Ref } from 'vue';
import { useI18n } from 'vue-i18n';
import { ApiError, serverApi } from '@/api/client';
import type { DataDirChange, DataDirCheck, FolderAction, Status } from '@/api/types';
import type { SettingField } from '@/components/settingField';
import type { Wipe, WipeFact } from '@/components/wipe';
import { rememberFolder } from '@/preferences';
import { errorMessage, info, type Message } from './messages';
import { useRules } from './rules';
import { notify } from './useNotify';
import { MOVE_WAIT_MS, RESTART_WAIT_MS, waitRestart } from './useRestart';

/**
 * Choosing the server's folder, on the page that asks for one and on the
 * Server section: the folder is checked first, then its server is opened, a
 * new one is made there, or the open one moves there, after a question. The
 * question is shown by a WipeDialog of the caller's, on `question` and
 * `asking`.
 *
 * status: the last one read; its dataDir is "" while no folder is open.
 */
export function useFolder(status: Readonly<Ref<Status | null>>) {
	const { t } = useI18n();
	const rules = useRules();

	const question = ref<Wipe | null>(null);
	const asking = ref(false);
	/** What the question was answered: true once an action of it ran, false when it was closed. */
	let answer: ((done: boolean) => void) | null = null;

	watch(asking, (open) => {
		if (open || answer === null) return;
		answer(false);
		answer = null;
	});

	function confirm(asked: Wipe): Promise<boolean> {
		return new Promise((resolve) => {
			answer = resolve;
			const answered = (action: () => Promise<void>) => async () => {
				await action();
				answer = null;
				resolve(true);
			};
			question.value = {
				...asked,
				action: answered(asked.action),
				other: asked.other && { ...asked.other, action: answered(asked.other.action) },
			};
			asking.value = true;
		});
	}

	/** The folder as SettingDialog changes it, starting from the folder start. */
	function folderField(start: string): SettingField {
		const open = status.value?.dataDir ?? '';
		return {
			title: open ? 'changeFolder' : 'chooseFolder',
			label: 'folderLabel',
			hint: open ? 'folderHint' : 'folderHintFirst',
			ok: 'folderContinue',
			value: start,
			unsaved: open === '',
			rules: [rules.required],
			save: changeFolder,
			// The server shows the window: a page never learns the path of a folder chosen in
			// the browser.
			pick: status.value?.folderPicker
				? async (from, signal) =>
						(await serverApi.pickFolder(t('folderPickTitle'), from, signal)).path
				: undefined,
		};
	}

	/**
	 * Opens the folder path, as found there and answered. Resolves to true when
	 * nothing is left to do, false when it was not to be; when the server
	 * changes, it says so until the page is reloaded, and resolves only if the
	 * server does not come back.
	 */
	async function changeFolder(path: string, say: (message: Message) => void): Promise<boolean> {
		const before = status.value?.dataDir ?? '';
		let check: DataDirCheck;
		try {
			check = await serverApi.checkDataDir(path);
		} catch (error) {
			say(errorMessage(error));
			return false;
		}

		if (check.verdict === 'same') {
			notify(info('folderSame'));
			return true;
		}
		if (check.verdict === 'unavailable') {
			say({ key: 'errFolder', detail: check.message, error: true });
			return false;
		}

		let change: DataDirChange | null = null;
		let moves = false;
		const act = (action: FolderAction) => async (): Promise<void> => {
			moves = action === 'move';
			change = await serverApi.setDataDir(check.path, check.verdict, action);
		};
		if (check.verdict === 'server' && before === '') {
			// The server the user asked for, and none it takes the place of.
			try {
				await act('open')();
			} catch (error) {
				say(folderError(error));
				return false;
			}
		} else if (!(await confirm(folderQuestion(check, before, act)))) {
			return false;
		}

		const { restarting, httpPort } = change as unknown as DataDirChange;
		if (!restarting) return true;
		rememberFolder(check.folder);
		say({ key: moves ? 'folderMoving' : 'restarting' });
		if (httpPort !== pagePort()) {
			// The server's page is on another port, which is open already: the browser waits
			// there for the server, and is sent back here if it does not start.
			location.assign(`http://${location.hostname}:${httpPort}/#server`);
			return new Promise(() => {});
		}
		await waitRestart(
			say,
			(st) => (st.dataDir !== before && st.dataDir !== '') || st.lastError !== '',
			{
				waitMs: moves ? MOVE_WAIT_MS : RESTART_WAIT_MS,
				saying: moves ? 'folderMoving' : 'restarting',
			},
		);
		return false;
	}

	return { question, asking, folderField, changeFolder };
}

/** The port this page came from. */
const pagePort = (): number => Number(location.port || 80);

/** A folder the server refuses: why, in its own words. */
function folderError(error: unknown): Message {
	return error instanceof ApiError && error.code === 'invalid'
		? { key: 'errFolder', detail: error.message, error: true }
		: errorMessage(error);
}

/** What to ask before the folder is opened; before is the folder open now, "" for none. */
function folderQuestion(
	check: DataDirCheck,
	before: string,
	act: (action: FolderAction) => () => Promise<void>,
): Wipe {
	const folder: WipeFact = { kind: 'path', label: 'folderFact', path: check.folder };
	const here: WipeFact = { kind: 'path', label: 'folderNowFact', path: before };
	const apps = (list: DataDirCheck['current']): WipeFact => ({
		kind: 'apps',
		apps: list,
		open: false,
	});
	/** Another server takes the place of the open one, which stays where it is. */
	const stays: Message[] = before ? [{ key: 'folderStays', values: { path: before } }] : [];

	if (check.verdict === 'server') {
		const { name = '', devices = 0, copy = false } = check.server ?? {};
		return {
			title: 'openTitle',
			text: 'openText',
			ok: 'openOk',
			danger: false,
			facts: [
				{ kind: 'name', label: 'serverName', value: name },
				folder,
				apps(check.target),
				{ kind: 'count', label: 'devicesFact', value: devices },
			],
			notes: copy ? [...stays, { key: 'folderCopy', error: true }] : stays,
			action: act('open'),
		};
	}
	if (check.verdict === 'data') {
		return {
			title: 'dataTitle',
			text: 'dataText',
			ok: 'newOk',
			danger: false,
			facts: [folder, apps(check.target)],
			notes: stays,
			action: act('new'),
		};
	}
	if (before === '') {
		return {
			title: 'newTitle',
			text: 'newText',
			ok: 'newOk',
			danger: false,
			facts: [folder],
			action: act('new'),
		};
	}
	return {
		title: 'emptyTitle',
		text: 'emptyText',
		ok: 'moveOk',
		danger: false,
		facts: [here, { ...folder, label: 'folderNewFact' }, apps(check.current)],
		action: act('move'),
		other: { label: 'newOk', action: act('new') },
	};
}
