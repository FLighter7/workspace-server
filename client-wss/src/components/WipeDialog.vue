<template>
	<VDialog
		v-model="open"
		max-width="560"
		:aria-labelledby="titleId"
		:aria-describedby="textId"
		@after-enter="focusCancel"
	>
		<VCard v-if="wipe" variant="elevated">
			<VCardTitle :id="titleId" tag="h2" class="text-wrap">{{ t(wipe.title) }}</VCardTitle>

			<VCardText class="pt-0">
				<p :id="textId" class="mb-4">{{ t(wipe.text) }}</p>

				<FactList>
					<template v-for="(fact, index) in wipe.facts" :key="index">
						<AppDataFacts
							v-if="fact.kind === 'apps'"
							:apps="fact.apps"
							:open="fact.open"
							@open="openFolder"
						/>
						<FactItem v-else-if="fact.kind === 'path'" :label="t(fact.label)">
							<code>{{ fact.path }}</code>
						</FactItem>
						<FactItem v-else-if="fact.kind === 'name'" :label="t(fact.label)">
							<bdi>{{ fact.value }}</bdi>
						</FactItem>
						<FactItem v-else :label="t(fact.label)">{{ format.number(fact.value) }}</FactItem>
					</template>
				</FactList>

				<p
					v-for="note in wipe.notes"
					:key="note.key"
					:class="['mt-4 mb-0', note.error && 'text-error']"
				>
					<MessageText :message="note" />
				</p>

				<StatusLine :message="message" />
			</VCardText>

			<VCardActions>
				<VSpacer />
				<VBtn ref="cancel" variant="text" @click="open = false">{{ t('cancel') }}</VBtn>
				<VBtn
					v-if="wipe.other"
					color="primary"
					variant="tonal"
					:disabled="busy"
					@click="run(wipe.other.action)"
				>
					{{ t(wipe.other.label) }}
				</VBtn>
				<VBtn
					:color="wipe.danger ? 'error' : 'primary'"
					variant="flat"
					:disabled="busy"
					@click="run(wipe.action)"
				>
					{{ t(wipe.ok) }}
				</VBtn>
			</VCardActions>
		</VCard>
	</VDialog>
</template>

<script setup lang="ts">
import { ref, useId, useTemplateRef, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { serverApi } from '@/api/client';
import { errorMessage, type Message } from '@/composables/messages';
import { useFormat } from '@/composables/useFormat';
import { notify } from '@/composables/useNotify';
import { useReturnFocus } from '@/composables/useReturnFocus';
import AppDataFacts from './AppDataFacts.vue';
import FactItem from './FactItem.vue';
import FactList from './FactList.vue';
import MessageText from './MessageText.vue';
import StatusLine from './StatusLine.vue';
import type { AppFactItem, Wipe } from './wipe';

defineProps<{ wipe: Wipe | null }>();
const open = defineModel<boolean>({ required: true });

const { t } = useI18n();
const format = useFormat();
const titleId = useId();
const textId = useId();
const cancel = useTemplateRef<{ $el: HTMLElement }>('cancel');
const busy = ref(false);
const message = ref<Message | null>(null);

useReturnFocus(open);

watch(open, (isOpen) => {
	if (isOpen) {
		busy.value = false;
		message.value = null;
	}
});

function focusCancel(): void {
	cancel.value?.$el.focus();
}

/**
 * "Open folder" beside an app, to copy its files before they go. The window is
 * the answer, so only an error is said, in the notification centre.
 */
async function openFolder(app: AppFactItem): Promise<void> {
	try {
		await serverApi.openFolder(app.id);
	} catch (error) {
		notify(errorMessage(error));
	}
}

async function run(action: () => Promise<void>): Promise<void> {
	busy.value = true;
	message.value = null;
	try {
		await action();
	} catch (error) {
		message.value = errorMessage(error);
		busy.value = false;
		return;
	}
	open.value = false;
}
</script>
