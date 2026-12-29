<style lang="scss" module>
// The danger zone: set apart by the theme's error colour, its heading on a
// faint red, and each action on a row of its own, what it does at the left and
// its button at the right; the buttons grow redder as the actions grow worse.
.danger {
	margin-block: 2.5rem 0;
	overflow: hidden;
	background: rgb(var(--v-theme-surface));
	border: thin solid rgb(var(--v-theme-error));
	border-radius: 0.75rem;
}

.head {
	display: flex;
	align-items: flex-start;
	gap: 0.75rem;
	padding: 1rem 1.25rem;
	background: rgba(var(--v-theme-error), 0.08);
}

.title {
	margin: 0;
	font-weight: 600;
	color: rgb(var(--v-theme-error));
}

.row {
	display: flex;
	flex-wrap: wrap;
	align-items: center;
	gap: 0.75rem 1.5rem;
	padding: 1rem 1.25rem;
	border-block-start: thin solid rgba(var(--v-theme-error), 0.3);

	h3,
	p {
		margin: 0;
	}
}

.what {
	flex: 1 1 20rem;
	min-width: 0;
}

.action {
	min-width: 11rem;
}

.status {
	padding-inline: 1.25rem;
}
</style>

<template>
	<section aria-labelledby="manage-h" :class="$style.danger">
		<div :class="$style.head">
			<VIcon :icon="mdiAlertOutline" color="error" class="mt-1" />
			<div>
				<h2 id="manage-h" :class="['text-title-large', $style.title]">{{ t('manageTitle') }}</h2>
				<p class="text-body-medium ma-0">{{ t('manageIntro') }}</p>
			</div>
		</div>

		<div :class="$style.row">
			<div :class="$style.what">
				<h3 class="text-title-medium">{{ t('stopButton') }}</h3>
				<p :id="stopId" class="text-body-medium text-medium-emphasis">{{ t('stopRowText') }}</p>
			</div>
			<VBtn
				:class="$style.action"
				color="error"
				variant="outlined"
				:aria-describedby="stopId"
				@click="stopServer"
			>
				{{ t('stopAction') }}
			</VBtn>
		</div>
		<div :class="$style.row">
			<div :class="$style.what">
				<h3 class="text-title-medium">{{ t('resetButton') }}</h3>
				<p :id="resetId" class="text-body-medium text-medium-emphasis">{{ t('resetRowText') }}</p>
			</div>
			<VBtn
				:class="$style.action"
				color="error"
				variant="tonal"
				:aria-describedby="resetId"
				@click="resetData"
			>
				{{ t('resetButton') }}
			</VBtn>
		</div>
		<div :class="$style.row">
			<div :class="$style.what">
				<h3 class="text-title-medium">{{ t('deleteServerButton') }}</h3>
				<p :id="deleteId" class="text-body-medium text-medium-emphasis">
					{{ t('deleteServerRowText') }}
				</p>
			</div>
			<VBtn
				:class="$style.action"
				color="error"
				variant="flat"
				:aria-describedby="deleteId"
				@click="deleteServer"
			>
				{{ t('deleteAllButton') }}
			</VBtn>
		</div>

		<StatusLine :class="$style.status" :message="message" />

		<WipeDialog v-model="wipeOpen" :wipe="wipe" />
	</section>
</template>

<script setup lang="ts">
import { mdiAlertOutline } from '@mdi/js';
import { ref, useId } from 'vue';
import { useI18n } from 'vue-i18n';
import { serverApi } from '@/api/client';
import type { Status } from '@/api/types';
import StatusLine from '@/components/StatusLine.vue';
import WipeDialog from '@/components/WipeDialog.vue';
import type { Wipe, WipeFact } from '@/components/wipe';
import { errorMessage, type Message } from '@/composables/messages';
import { ask } from '@/composables/useConfirm';
import { ownCode } from '@/composables/usePairingCode';
import { waitRestart } from '@/composables/useRestart';
import { showStopped } from '@/composables/useSection';
import { forgetFolder } from '@/preferences';

/**
 * Stopping the server, deleting its data, and deleting it with everything it
 * keeps: each asks first, the deletions listing what they remove.
 */
const props = defineProps<{ /** The server starts at login. */ autostart: boolean }>();

const { t } = useI18n();
const stopId = useId();
const resetId = useId();
const deleteId = useId();

const message = ref<Message | null>(null);
const wipeOpen = ref(false);
const wipe = ref<Wipe | null>(null);

function confirmWipe(question: Wipe): void {
	wipe.value = question;
	wipeOpen.value = true;
}

async function stopServer(): Promise<void> {
	const login = props.autostart;
	const text = login ? 'stopTextAutostart' : 'stopText';
	if (!(await ask({ title: 'stopTitle', text, ok: 'stopOk' }))) return;
	try {
		await serverApi.stop();
	} catch (error) {
		message.value = errorMessage(error);
		return;
	}
	showStopped(login ? 'stoppedTextAutostart' : 'stoppedText');
}

/** What a reset or a deletion removes, and the status it was read with. */
async function wipeFacts(withFolder: boolean): Promise<{ status: Status; facts: WipeFact[] }> {
	const [st, apps, devices] = await Promise.all([
		serverApi.status(),
		serverApi.apps(),
		serverApi.devices(),
	]);
	const facts: WipeFact[] = [
		{ kind: 'apps', apps, open: true },
		{ kind: 'count', label: 'devicesFact', value: devices.length },
	];
	if (withFolder) {
		facts.push({ kind: 'path', label: 'folderFact', path: st.dataDir });
		if (st.mainServer && st.program) {
			facts.push({ kind: 'path', label: 'programFact', path: st.program });
		}
	}

	return { status: st, facts };
}

async function resetData(): Promise<void> {
	let gathered: Awaited<ReturnType<typeof wipeFacts>>;
	try {
		gathered = await wipeFacts(false);
	} catch (error) {
		message.value = errorMessage(error);
		return;
	}

	confirmWipe({
		title: 'resetTitle',
		text: 'resetText',
		ok: 'resetOk',
		danger: true,
		facts: gathered.facts,
		action: async () => {
			await serverApi.reset();
			ownCode.drop();
			void waitRestart(
				(said) => {
					message.value = said;
				},
				(st) => st.serverId !== gathered.status.serverId || st.lastError !== '',
			);
		},
	});
}

async function deleteServer(): Promise<void> {
	let gathered: Awaited<ReturnType<typeof wipeFacts>>;
	try {
		gathered = await wipeFacts(true);
	} catch (error) {
		message.value = errorMessage(error);
		return;
	}

	confirmWipe({
		title: 'deleteServerTitle',
		text: 'deleteServerText',
		ok: 'deleteServerOk',
		danger: true,
		facts: gathered.facts,
		action: async () => {
			await serverApi.deleteServer();
			forgetFolder(gathered.status.dataDir);
			showStopped('stoppedDeletedText');
		},
	});
}
</script>
