<style lang="scss" module>
// Each setting on a row of its own: its name and value at the left, Change at
// the right, every button the same width.
.settings {
	padding: 0;
	margin: 0;
	list-style: none;

	> li + li {
		border-block-start: thin solid rgba(var(--v-border-color), var(--v-border-opacity));
	}
}

.setting {
	display: flex;
	flex-wrap: wrap;
	align-items: center;
	gap: 0.5rem 1rem;
	padding: 0.875rem 1rem 0.875rem 1.25rem;

	p {
		margin: 0;
	}
}

.what {
	flex: 1 1 16rem;
	min-width: 0;
	overflow-wrap: anywhere;
}

.change {
	min-width: 7.5rem;
}

// The space free on the data folder's volume: smaller than the path, and bold, so it stands out.
// Nested to outweigh the typography class's own weight, whatever order the styles load in.
.what .free {
	font-weight: 700;
}

// The servers this one waits for, after it took the role of main over.
.waiting {
	display: flex;
	flex-wrap: wrap;
	gap: 0.25rem 0.75rem;
	padding: 0;
	margin: 0.25rem 0;
	list-style: none;
}
</style>

<template>
	<section aria-labelledby="server-h">
		<!-- Not drawn: the header's link names the page, and the card names the server. It stays
		     for a screen reader, and as the focus's fallback when a button leaves with its row. -->
		<h1 id="server-h" tabindex="-1" class="d-sr-only">{{ t('tabServer') }}</h1>
		<StatusLine :message="message" />
		<StatusLine :message="upstreamMessage" />

		<template v-if="status">
			<ThisServerCard :status="status" :role="role" />

			<h2 id="settings-h" :class="['text-title-large', s.subtitle]">{{ t('settingsTitle') }}</h2>
			<VCard variant="flat">
				<ul :class="$style.settings" aria-labelledby="settings-h">
					<li :class="$style.setting">
						<div :class="$style.what">
							<p>{{ t('serverName') }}</p>
							<I18nT
								keypath="serverNameRow"
								tag="p"
								scope="global"
								class="text-body-medium text-medium-emphasis"
							>
								<template #name>
									<bdi>{{ status.name }}</bdi>
								</template>
							</I18nT>
						</div>
						<VBtn :class="$style.change" :aria-label="t('changeServerName')" @click="edit('name')">
							{{ t('change') }}
						</VBtn>
					</li>
					<li :class="$style.setting">
						<div :class="$style.what">
							<p>{{ t('syncPort') }}</p>
							<p class="text-body-medium text-medium-emphasis">
								{{ t('udpPortRow', { port: String(status.udpPort) }) }}
							</p>
						</div>
						<VBtn :class="$style.change" :aria-label="t('changeUdpPort')" @click="edit('udp')">
							{{ t('change') }}
						</VBtn>
					</li>
					<li :class="$style.setting">
						<div :class="$style.what">
							<p>{{ t('pagePort') }}</p>
							<p class="text-body-medium text-medium-emphasis">{{ status.httpPort }}</p>
						</div>
						<VBtn :class="$style.change" :aria-label="t('changeHttpPort')" @click="edit('http')">
							{{ t('change') }}
						</VBtn>
					</li>
					<li :class="$style.setting">
						<div :class="$style.what">
							<p>{{ t('dataDirLabel') }}</p>
							<p class="text-body-medium text-medium-emphasis">
								<code>{{ status.dataDir }}</code>
							</p>
							<!-- Always a line of its own: a long path wraps, and the space would land anywhere. -->
							<p
								v-if="status.dataFree !== null"
								:class="['text-body-small', 'text-medium-emphasis', $style.free]"
							>
								{{ t('dataFreeRow', { size: format.bytes(status.dataFree) }) }}
							</p>
						</div>
						<VBtn :class="$style.change" :aria-label="t('changeDataDir')" @click="edit('dataDir')">
							{{ t('change') }}
						</VBtn>
					</li>
					<!-- A main's link: none, and a way to make one. A subordinate's has a section below. -->
					<li v-if="upstream && !upstream.linked" :class="$style.setting">
						<div :class="$style.what">
							<p>{{ t('upstreamTitle') }}</p>
							<p class="text-body-medium text-medium-emphasis">
								{{ t(upstream.subordinates > 0 ? 'upstreamHasSubordinates' : 'upstreamNone') }}
							</p>
							<template v-if="waiting.length">
								<p class="text-body-medium text-medium-emphasis mt-2">{{ t('waitingText') }}</p>
								<ul :class="['text-body-medium', $style.waiting]">
									<li v-for="server in waiting" :key="server.serverId">
										<bdi>{{ server.name }}</bdi>
									</li>
								</ul>
								<p class="text-body-medium text-medium-emphasis">{{ t('waitingRemoveText') }}</p>
							</template>
						</div>
						<VBtn
							v-if="upstream.subordinates === 0"
							:class="$style.change"
							@click="linkOpen = true"
						>
							{{ t('linkOpen') }}
						</VBtn>
					</li>
				</ul>
			</VCard>

			<UpstreamPanel v-if="upstream?.linked" v-model:upstream="upstream" :reload="loadUpstream" />

			<ManagePanel />
		</template>

		<SettingDialog v-model="fieldOpen" :field="field" />
		<LinkDialog v-model="linkOpen" @linked="upstream = $event" />
		<WipeDialog v-model="wipeOpen" :wipe="wipe" />
	</section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { I18nT, useI18n } from 'vue-i18n';
import { ApiError, serverApi } from '@/api/client';
import type { ConfigChange, DataDirCheck, Role, Status, UpstreamStatus } from '@/api/types';
import SettingDialog from '@/components/SettingDialog.vue';
import type { SettingField } from '@/components/settingField';
import StatusLine from '@/components/StatusLine.vue';
import ThisServerCard from '@/components/ThisServerCard.vue';
import WipeDialog from '@/components/WipeDialog.vue';
import type { Wipe, WipeFact } from '@/components/wipe';
import { errorMessage, info, type Message } from '@/composables/messages';
import { useRules } from '@/composables/rules';
import { ask } from '@/composables/useConfirm';
import { useFormat } from '@/composables/useFormat';
import { notify } from '@/composables/useNotify';
import { ownCode } from '@/composables/usePairingCode';
import { usePolling } from '@/composables/usePolling';
import { waitRestart } from '@/composables/useRestart';
import s from '@/styles/section.module.scss';
import LinkDialog from './LinkDialog.vue';
import ManagePanel from './ManagePanel.vue';
import UpstreamPanel from './UpstreamPanel.vue';

/**
 * The server: its card (name, role, whether devices can connect, its ID,
 * .local name and addresses), its settings, each changed in a dialog of its
 * own, the link to a main (a row on a main, a section on a subordinate), and
 * the danger zone.
 */
const { t } = useI18n();
const format = useFormat();
const rules = useRules();
const portRule = rules.wholeNumber(1, 65535);

const status = ref<Status | null>(null);
const upstream = ref<UpstreamStatus | null>(null);
/** What the status read came to: an error, or a restart that did not finish. */
const message = ref<Message | null>(null);
/** An error the link's poll met; it goes once the server answers again. */
const upstreamMessage = ref<Message | null>(null);

const field = ref<SettingField | null>(null);
const fieldOpen = ref(false);
const linkOpen = ref(false);
const wipeOpen = ref(false);
const wipe = ref<Wipe | null>(null);

/** The link, which is polled, says it before the status, which is read once. */
const role = computed((): Role => {
	if (upstream.value) return upstream.value.linked ? 'subordinate' : 'main';
	return status.value?.role ?? 'main';
});
const waiting = computed(() => upstream.value?.waiting ?? []);

async function loadStatus(): Promise<void> {
	let loaded: Status;
	try {
		loaded = await serverApi.status();
	} catch (error) {
		message.value = errorMessage(error);
		return;
	}

	status.value = loaded;
	message.value = loaded.lastError
		? { key: 'restartError', values: { error: loaded.lastError }, error: true }
		: null;
}

async function loadUpstream(): Promise<void> {
	try {
		upstream.value = await serverApi.upstream();
	} catch (error) {
		upstreamMessage.value = errorMessage(error);
		return;
	}
	upstreamMessage.value = null;
}

onMounted(loadStatus);
usePolling(loadUpstream);

// ---- Name and ports --------------------------------------------------------

function edit(which: 'name' | 'udp' | 'http' | 'dataDir'): void {
	const st = status.value;
	if (!st) return;
	const fields: Record<typeof which, () => SettingField> = {
		name: () => ({
			title: 'changeServerName',
			label: 'serverName',
			hint: 'serverNameHint',
			value: st.name,
			rules: [rules.required],
			save: (value) => saveConfig({ name: value }),
		}),
		udp: () => ({
			title: 'changeUdpPort',
			label: 'udpPort',
			hint: 'udpWarning',
			warning: true,
			numeric: true,
			value: String(st.udpPort),
			rules: [portRule],
			save: (value) => saveConfig({ udpPort: Number(value) }),
		}),
		http: () => ({
			title: 'changeHttpPort',
			label: 'httpPort',
			hint: 'httpHint',
			numeric: true,
			value: String(st.httpPort),
			rules: [portRule],
			save: (value, say) => saveConfig({ httpPort: Number(value) }, say),
		}),
		dataDir: () => ({
			title: 'changeDataDir',
			label: 'dataDirLabel',
			hint: 'dataDirHint',
			value: st.dataDir,
			rules: [rules.required],
			save: changeDataDir,
			// The server shows the window: a page never learns the path of a folder chosen in
			// the browser.
			pick: st.folderPicker
				? async (start, signal) =>
						(await serverApi.pickFolder(t('dataDirPickTitle'), start, signal)).path
				: undefined,
		}),
	};
	field.value = fields[which]();
	fieldOpen.value = true;
}

/** Saves a name or a port; a new UDP port, which every device pays for, after a question. */
async function saveConfig(
	change: ConfigChange,
	say: (message: Message) => void = () => {},
): Promise<boolean> {
	if (
		change.udpPort !== undefined &&
		!(await ask({ title: 'confirmUdpTitle', text: 'confirmUdpText', ok: 'confirmUdpButton' }))
	) {
		return false;
	}

	await serverApi.setConfig(change);

	// A code on screen carries the old port and name; the pairing dialog
	// issues a new one the next time it opens.
	if (change.udpPort !== undefined || change.name !== undefined) ownCode.drop();

	if (change.httpPort !== undefined) {
		// The server now answers on the new port only; the browser follows.
		const url = `http://${location.hostname}:${change.httpPort}/#server`;
		say({ key: 'movedTo', links: { url } });
		await new Promise((resolve) => setTimeout(resolve, 1500));
		location.assign(url);
		return false;
	}

	notify(info('saved'));
	await loadStatus();
	return true;
}

// ---- The data folder -------------------------------------------------------

/** What the wipe dialog was answered: true once its action ran, false when it was closed. */
let wipeAnswer: ((done: boolean) => void) | null = null;

/** Asks the wipe dialog's question over the data folder's dialog. */
function confirmWipe(question: Wipe): Promise<boolean> {
	return new Promise((resolve) => {
		wipeAnswer = resolve;
		wipe.value = {
			...question,
			action: async () => {
				await question.action();
				wipeAnswer = null;
				resolve(true);
			},
		};
		wipeOpen.value = true;
	});
}

watch(wipeOpen, (isOpen) => {
	if (isOpen || wipeAnswer === null) return;
	wipeAnswer(false);
	wipeAnswer = null;
});

/**
 * A new data folder: checked first, then moved to, adopted or created, after
 * a question when there is data to move or to take over. The dialog stays
 * open, and says so, until the server is back with it.
 */
async function changeDataDir(path: string, say: (message: Message) => void): Promise<boolean> {
	const before = status.value?.dataDir;
	let check: DataDirCheck;
	try {
		check = await serverApi.checkDataDir(path);
	} catch (error) {
		say(errorMessage(error));
		return false;
	}

	const target = check.path;
	/** True when the server restarts with the folder, false when it is the current one. */
	let restarts = false;
	const apply = async (): Promise<void> => {
		restarts = (await serverApi.setDataDir(target, check.verdict)) !== null;
	};
	const folder: WipeFact = { kind: 'path', label: 'dataDirFact', path: target };

	switch (check.verdict) {
		case 'same':
			notify(info('saved'));
			return true;
		case 'conflict':
			say({ key: 'errDataExists', error: true });
			return false;
		case 'unavailable':
			say({ key: 'errDataInvalid', detail: check.message, error: true });
			return false;
		case 'adopt': {
			const facts: WipeFact[] = [folder, { kind: 'apps', apps: check.target, open: false }];
			const question = { title: 'adoptTitle', text: 'adoptText', ok: 'adoptOk' } as const;
			if (!(await confirmWipe({ ...question, danger: false, facts, action: apply }))) {
				return false;
			}
			break;
		}
		case 'move':
		case 'create':
			if (check.current.length > 0) {
				const facts: WipeFact[] = [folder, { kind: 'apps', apps: check.current, open: false }];
				const question = { title: 'moveTitle', text: 'moveText', ok: 'moveOk' } as const;
				if (!(await confirmWipe({ ...question, danger: false, facts, action: apply }))) {
					return false;
				}
				break;
			}
			// Create, or move with nothing to move: no question.
			try {
				await apply();
			} catch (error) {
				say(
					error instanceof ApiError && error.code === 'invalid'
						? { key: 'errDataInvalid', detail: error.message, error: true }
						: errorMessage(error),
				);
				return false;
			}
			break;
	}

	if (!restarts) {
		notify(info('saved'));
		return true;
	}
	// The status names the WSS-Data folder the server keeps in the chosen one;
	// once the server is back, it is another folder. waitRestart reloads the
	// page then, and comes back only when the server did not.
	await waitRestart(say, (st) => st.dataDir !== before || st.lastError !== '');
	return false;
}
</script>
