<style lang="scss" module>
.folders {
	padding: 0;
	margin: 0;
	list-style: none;

	> li + li {
		border-block-start: thin solid rgba(var(--v-border-color), var(--v-border-opacity));
	}
}

.folder {
	display: flex;
	flex-wrap: wrap;
	align-items: center;
	gap: 0.5rem 1rem;
	padding: 0.75rem 1rem 0.75rem 1.25rem;

	code {
		flex: 1 1 16rem;
		min-width: 0;
		overflow-wrap: anywhere;
	}
}

.actions {
	display: flex;
	flex-wrap: wrap;
	gap: 0.75rem;
	margin-block-start: 1.5rem;
}
</style>

<template>
	<section aria-labelledby="folder-h">
		<h1 id="folder-h" tabindex="-1" :class="['text-headline-small', s.title]">
			{{ t('folderTitle') }}
		</h1>
		<p>{{ t('folderText') }}</p>

		<!-- The server keeps trying it; it opens by itself. -->
		<VAlert v-if="status.wanted" type="warning" variant="tonal" class="my-4">
			<I18nT keypath="folderWanted" tag="p" scope="global" class="ma-0">
				<template #path>
					<code>{{ status.wanted.path }}</code>
				</template>
			</I18nT>
			<p class="text-body-medium mt-2 mb-0">{{ status.wanted.reason }}</p>
		</VAlert>
		<StatusLine :message="failure" />

		<template v-if="recent.length">
			<h2 id="recent-h" :class="['text-title-large', s.subtitle]">{{ t('folderRecent') }}</h2>
			<VCard variant="flat">
				<ul :class="$style.folders" aria-labelledby="recent-h">
					<li v-for="path in recent" :key="path" :class="$style.folder">
						<code>{{ path }}</code>
						<VBtn
							:aria-label="t('folderOpenLabel', { path })"
							:loading="opening === path"
							:disabled="opening !== null"
							@click="open(path)"
						>
							{{ t('folderOpen') }}
						</VBtn>
					</li>
				</ul>
			</VCard>
		</template>
		<StatusLine :message="message" />

		<div :class="$style.actions">
			<VBtn
				color="primary"
				variant="flat"
				:prepend-icon="mdiFolderOpenOutline"
				:disabled="opening !== null"
				@click="choose"
			>
				{{ t('chooseFolder') }}
			</VBtn>
			<VBtn variant="text" :disabled="opening !== null" @click="stop">{{ t('stopButton') }}</VBtn>
		</div>

		<SettingDialog v-model="fieldOpen" :field="field" />
		<WipeDialog v-model="asking" :wipe="question" />
	</section>
</template>

<script setup lang="ts">
import { mdiFolderOpenOutline } from '@mdi/js';
import { computed, ref } from 'vue';
import { I18nT, useI18n } from 'vue-i18n';
import { serverApi } from '@/api/client';
import type { Status } from '@/api/types';
import SettingDialog from '@/components/SettingDialog.vue';
import type { SettingField } from '@/components/settingField';
import StatusLine from '@/components/StatusLine.vue';
import WipeDialog from '@/components/WipeDialog.vue';
import { errorMessage, type Message } from '@/composables/messages';
import { ask } from '@/composables/useConfirm';
import { useFolder } from '@/composables/useFolder';
import { usePolling } from '@/composables/usePolling';
import { showStopped } from '@/composables/useSection';
import { recentFolders } from '@/preferences';
import s from '@/styles/section.module.scss';

/**
 * The page of a server without an open folder: it asks for one, and offers the
 * folders opened from this browser before. A server started at login that
 * cannot open its folder says why here, and opens it by itself once it can;
 * the page then becomes that server's.
 */
const props = defineProps<{ status: Status }>();

const { t } = useI18n();
const status = ref(props.status);
const { question, asking, folderField, changeFolder } = useFolder(status);

const recent = recentFolders();
/** The recent folder being opened; the buttons wait for it. */
const opening = ref<string | null>(null);
const message = ref<Message | null>(null);
const field = ref<SettingField | null>(null);
const fieldOpen = ref(false);

/** Why the folder chosen last did not open. */
const failure = computed((): Message | null =>
	status.value.lastError
		? { key: 'restartError', values: { error: status.value.lastError }, error: true }
		: null,
);

usePolling(async () => {
	try {
		const now = await serverApi.status();
		if (now.dataDir !== '') location.reload();
		else status.value = now;
	} catch {
		// Restarting, or stopped: nothing to add to what the page says.
	}
});

async function open(path: string): Promise<void> {
	opening.value = path;
	message.value = null;
	await changeFolder(path, (said) => (message.value = said));
	opening.value = null;
}

function choose(): void {
	message.value = null;
	field.value = folderField(recent.length ? '' : status.value.suggested);
	fieldOpen.value = true;
}

async function stop(): Promise<void> {
	const login = status.value.autostart.on;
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
</script>
