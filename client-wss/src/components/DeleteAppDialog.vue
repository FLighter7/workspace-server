<style lang="scss" module>
// Keeping a copy: the advice on a faint tile, Open folder at the right of it,
// or under it when the dialog is too narrow for both on one line.
.copy {
	display: flex;
	flex-wrap: wrap;
	align-items: center;
	justify-content: flex-end;
	gap: 0.25rem 1rem;
	margin-block-start: 1rem;
	padding: 0.75rem 0.5rem 0.75rem 1rem;
	background: rgba(var(--v-theme-on-surface), 0.04);
	border-radius: 0.5rem;

	p {
		flex: 1 1 16rem;
		margin: 0;
	}
}

// Three buttons may not fit on one line on a phone: the last goes under the
// others, at the right.
.actions {
	flex-wrap: wrap;
	justify-content: flex-end;
}
</style>

<template>
	<VDialog v-model="open" max-width="560" :aria-labelledby="titleId" @after-enter="focusInput">
		<VCard v-if="app" variant="elevated">
			<VCardTitle :id="titleId" tag="h2" class="text-wrap">
				<I18nT keypath="deleteTitle" scope="global">
					<template #name>
						<bdi>{{ app.name }}</bdi>
					</template>
				</I18nT>
			</VCardTitle>

			<VForm @submit.prevent="remove(shown === 'subordinate' ? 'here' : 'family')">
				<VCardText class="pt-0">
					<p class="mb-4">{{ t(TEXT[shown]) }}</p>

					<FactList>
						<FactItem :label="t('deleteSize')">{{ format.bytes(app.size) }}</FactItem>
						<FactItem :label="t('deleteDevices')">
							<template v-if="devices.length">
								<template v-for="(device, i) in devices" :key="device.id"
									><template v-if="i > 0">, </template
									><bdi>{{ deviceLabel(device, machines) }}</bdi></template
								>
							</template>
							<template v-else>{{ t('none') }}</template>
						</FactItem>
					</FactList>

					<div v-if="app.files > 0" :class="$style.copy">
						<p class="text-body-medium">{{ t('deleteCopy') }}</p>
						<VBtn
							variant="text"
							color="primary"
							:prepend-icon="mdiFolderOpenOutline"
							:aria-label="t('openFolderLabel', { app: app.name })"
							:loading="opening"
							@click="openFolder"
						>
							{{ t('openFolder') }}
						</VBtn>
					</div>

					<!-- The control is the VTextField below, whose input carries inputId: the rule cannot see into it. -->
					<!-- eslint-disable-next-line vuejs-accessibility/label-has-for -->
					<label :for="inputId" class="d-block mt-4 mb-2">
						<I18nT keypath="typeId" scope="global">
							<template #id>
								<code>{{ app.id }}</code>
							</template>
						</I18nT>
					</label>
					<VTextField
						:id="inputId"
						ref="input"
						v-model="typed"
						density="compact"
						hide-details
						autocomplete="off"
						autocapitalize="none"
						spellcheck="false"
					/>

					<StatusLine :message="message" />
				</VCardText>

				<!-- On a subordinate, Only on this server is the form's one submit button, so
				     Enter in the field takes the milder of the two. -->
				<VCardActions :class="$style.actions">
					<VBtn variant="text" @click="open = false">{{ t('cancel') }}</VBtn>
					<template v-if="shown === 'subordinate'">
						<VBtn type="submit" color="error" variant="tonal" :disabled="!ready">
							{{ t('onlyHere') }}
						</VBtn>
						<VBtn color="error" variant="flat" :disabled="!ready" @click="remove('family')">
							{{ t('deleteEverywhere') }}
						</VBtn>
					</template>
					<VBtn v-else type="submit" color="error" variant="flat" :disabled="!ready">
						{{ t(everywhereKey('delete', shown)) }}
					</VBtn>
				</VCardActions>
			</VForm>
		</VCard>
	</VDialog>
</template>

<script setup lang="ts">
import { computed, ref, useId, useTemplateRef, watch } from 'vue';
import { I18nT, useI18n } from 'vue-i18n';
import { mdiFolderOpenOutline } from '@mdi/js';
import { serverApi } from '@/api/client';
import type { AppInfo, DeviceInfo, MachineInfo, Scope } from '@/api/types';
import { deviceLabel } from '@/composables/deviceKind';
import { doneKey, everywhereKey, type Standing } from '@/composables/family';
import { errorMessage, type Message } from '@/composables/messages';
import { useFormat } from '@/composables/useFormat';
import { notify } from '@/composables/useNotify';
import { useReturnFocus } from '@/composables/useReturnFocus';
import type { MessageKey } from '@/i18n';
import FactItem from './FactItem.vue';
import FactList from './FactList.vue';
import StatusLine from './StatusLine.vue';

const props = defineProps<{
	app: AppInfo | null;
	/** The app's devices, which go with it. */
	devices: readonly DeviceInfo[];
	/** The names the user gave the devices, each before its pairing's own. */
	machines: readonly MachineInfo[];
	/** Where this server stands in its family: where the app can be deleted. */
	standing: Standing;
}>();
const open = defineModel<boolean>({ required: true });
/** done: what to say of it, "Deleted everywhere" or the like. */
const emit = defineEmits<{ deleted: [done: MessageKey] }>();

/** What deleting does, by where this server stands. */
const TEXT: Record<Standing, MessageKey> = {
	alone: 'deleteText',
	main: 'deleteFamilyText',
	subordinate: 'deleteChoiceText',
};

const { t } = useI18n();
const format = useFormat();
const titleId = useId();
const inputId = useId();
const input = useTemplateRef<{ focus: () => void }>('input');
const typed = ref('');
const busy = ref(false);
const opening = ref(false);
const message = ref<Message | null>(null);
/**
 * The standing the dialog opened with: a poll that changes it meanwhile
 * changes no button under the pointer.
 */
const shown = ref<Standing>(props.standing);
const ready = computed(() => typed.value === props.app?.id && !busy.value);

useReturnFocus(open);

watch(open, (isOpen) => {
	if (isOpen) {
		typed.value = '';
		busy.value = false;
		message.value = null;
		shown.value = props.standing;
	}
});

function focusInput(): void {
	input.value?.focus();
}

/**
 * "Open folder", to copy the files elsewhere before they go. The window is the
 * answer, so only an error is said, in the notification centre.
 */
async function openFolder(): Promise<void> {
	if (!props.app || opening.value) return;
	opening.value = true;
	try {
		await serverApi.openFolder(props.app.id);
	} catch (error) {
		notify(errorMessage(error));
	} finally {
		opening.value = false;
	}
}

/** Deletes the app everywhere ("family") or, on a subordinate, only on this server ("here"). */
async function remove(scope: Scope): Promise<void> {
	const app = props.app;
	if (!app || !ready.value) return;
	busy.value = true;
	try {
		await serverApi.deleteApp(app.id, typed.value, scope);
	} catch (error) {
		message.value = errorMessage(error);
		busy.value = false;
		return;
	}
	open.value = false;
	emit('deleted', doneKey('delete', shown.value, scope));
}
</script>
