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

.switch {
	flex: none;
}

// The space free on the folder's volume: smaller than the path, and bold, so it stands out.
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
							<p>{{ t('folderFact') }}</p>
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
						<VBtn :class="$style.change" :aria-label="t('changeFolder')" @click="edit('folder')">
							{{ t('change') }}
						</VBtn>
					</li>
					<li :class="$style.setting">
						<div :class="$style.what">
							<p :id="autostartId">{{ t('autostart') }}</p>
							<div :id="autostartTextId" class="text-body-medium text-medium-emphasis">
								<p v-if="autostartOther">{{ t('autostartOther') }}</p>
								<I18nT v-else-if="autostartOn" keypath="autostartOn" tag="p" scope="global">
									<template #program>
										<code>{{ status.autostart.program }}</code>
									</template>
								</I18nT>
								<p v-else>{{ t(autostartOffText) }}</p>
								<template v-if="autostartOther">
									<p>
										<code>{{ status.autostart.program }}</code>
									</p>
									<p v-if="status.autostart.folder">
										<code>{{ status.autostart.folder }}</code>
									</p>
								</template>
							</div>
							<StatusLine :message="autostartMessage" />
						</div>
						<VSwitch
							role="switch"
							:class="$style.switch"
							:model-value="autostartOn"
							:disabled="status.autostart.unavailable !== ''"
							:readonly="autostartWanted !== null"
							:loading="autostartWanted !== null"
							:aria-labelledby="autostartId"
							:aria-describedby="autostartTextId"
							color="primary"
							density="compact"
							hide-details
							@update:model-value="setAutostart($event === true)"
						/>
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

			<ManagePanel :autostart="status.autostart.on" />
		</template>

		<SettingDialog v-model="fieldOpen" :field="field" />
		<LinkDialog v-model="linkOpen" @linked="upstream = $event" />
		<WipeDialog v-model="asking" :wipe="question" />
	</section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue';
import { I18nT, useI18n } from 'vue-i18n';
import { serverApi } from '@/api/client';
import type { Autostart, ConfigChange, Role, Status, UpstreamStatus } from '@/api/types';
import SettingDialog from '@/components/SettingDialog.vue';
import type { SettingField } from '@/components/settingField';
import StatusLine from '@/components/StatusLine.vue';
import ThisServerCard from '@/components/ThisServerCard.vue';
import WipeDialog from '@/components/WipeDialog.vue';
import { errorMessage, info, type Message } from '@/composables/messages';
import { useRules } from '@/composables/rules';
import { ask } from '@/composables/useConfirm';
import { useFolder } from '@/composables/useFolder';
import { useFormat } from '@/composables/useFormat';
import { notify } from '@/composables/useNotify';
import { ownCode } from '@/composables/usePairingCode';
import { usePolling } from '@/composables/usePolling';
import type { MessageKey } from '@/i18n';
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
/** What the row says while the server does not start at login, by why it cannot. */
const AUTOSTART_OFF: Record<Autostart['unavailable'], MessageKey> = {
	'': 'autostartOff',
	development: 'autostartDevelopment',
	named: 'autostartNamed',
	system: 'autostartSystem',
};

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
const { question, asking, folderField } = useFolder(status);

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

// ---- Starting at login ------------------------------------------------------

const autostartId = useId();
const autostartTextId = useId();
/** What the switch was set to, until the server has answered; null otherwise. */
const autostartWanted = ref<boolean | null>(null);
const autostartFailure = ref<Message | null>(null);

const autostartOn = computed(() => autostartWanted.value ?? status.value?.autostart.on ?? false);
/** Something else starts at login; not said while the switch is changing it. */
const autostartOther = computed(
	() => autostartWanted.value === null && (status.value?.autostart.other ?? false),
);
const autostartOffText = computed(() => AUTOSTART_OFF[status.value?.autostart.unavailable ?? '']);
const autostartMessage = computed((): Message | null => {
	const error = status.value?.autostart.error;
	if (autostartFailure.value || !error) return autostartFailure.value;
	return { key: 'autostartUnknown', detail: error, error: true };
});

/** The switch follows the click at once, and goes back when the server refuses. */
async function setAutostart(on: boolean): Promise<void> {
	if (autostartWanted.value !== null) return;
	autostartWanted.value = on;
	autostartFailure.value = null;
	try {
		const autostart = await serverApi.setAutostart(on);
		if (status.value) status.value = { ...status.value, autostart };
		notify(info('saved'));
	} catch (error) {
		autostartFailure.value = errorMessage(error);
	}
	autostartWanted.value = null;
}

// ---- The settings -----------------------------------------------------------

function edit(which: 'name' | 'udp' | 'http' | 'folder'): void {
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
		folder: () => folderField(st.dataDir),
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
</script>
