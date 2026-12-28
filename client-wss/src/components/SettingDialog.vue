<style lang="scss" module>
// A hint that warns: the UDP port's, which every paired device pays for.
.warning :global(.v-messages) {
	color: rgb(var(--v-theme-warning));
	opacity: 1;
}

// A value chosen in the system's window too: its button beside the field, a
// little lower than the field and level with its middle, and under it where
// the dialog is narrow.
.row {
	display: flex;
	flex-wrap: wrap;
	align-items: flex-start;
	gap: 0.75rem;
}

.field {
	flex: 1 1 18rem;
	min-width: 0;
}

.pick {
	margin-top: 0.75rem;
}
</style>

<template>
	<VDialog v-model="open" max-width="560" :aria-labelledby="titleId" @after-enter="focusInput">
		<!-- The form around the card, not in it: Vuetify gives a dialog card's parts its room
		     only as the card's own children. -->
		<VForm v-if="field" ref="form" @submit.prevent="save">
			<VCard variant="elevated">
				<VCardTitle :id="titleId" tag="h2" class="text-wrap">{{ t(field.title) }}</VCardTitle>

				<VCardText class="pt-2">
					<div :class="$style.row">
						<VTextField
							ref="input"
							v-model="value"
							:class="[$style.field, field.warning && $style.warning]"
							:label="t(field.label)"
							:hint="t(field.hint)"
							persistent-hint
							:inputmode="field.numeric ? 'numeric' : undefined"
							autocomplete="off"
							autocapitalize="none"
							spellcheck="false"
							:rules="field.rules"
							@beforeinput="keepDigits"
						/>
						<VBtn
							v-if="field.pick"
							:class="$style.pick"
							:prepend-icon="mdiFolderOpenOutline"
							:loading="picking"
							:disabled="busy"
							@click="pick"
						>
							{{ t('pickFolder') }}
						</VBtn>
					</div>
					<StatusLine :message="message" />
				</VCardText>

				<VCardActions>
					<VSpacer />
					<VBtn variant="text" @click="open = false">{{ t('cancel') }}</VBtn>
					<VBtn
						type="submit"
						color="primary"
						variant="flat"
						:loading="busy"
						:disabled="busy || picking"
					>
						{{ t(field.ok ?? 'save') }}
					</VBtn>
				</VCardActions>
			</VCard>
		</VForm>
	</VDialog>
</template>

<script setup lang="ts">
import { mdiFolderOpenOutline } from '@mdi/js';
import { nextTick, onScopeDispose, ref, useId, useTemplateRef, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import type { VForm } from 'vuetify/components';
import { digitsOnly } from '@/composables/digitsOnly';
import { errorMessage, type Message } from '@/composables/messages';
import { useReturnFocus } from '@/composables/useReturnFocus';
import type { SettingField } from './settingField';
import StatusLine from './StatusLine.vue';

/**
 * One of the server's settings, changed on its own: its field, with the hint
 * that says what a change brings, then Save. Saving the value as it opened
 * changes nothing. A folder can be chosen in the system's window too, which
 * closes with the dialog.
 */
const props = defineProps<{ field: SettingField | null }>();
const open = defineModel<boolean>({ required: true });

const { t } = useI18n();
const titleId = useId();
const form = useTemplateRef<VForm>('form');
const input = useTemplateRef<{ focus: () => void }>('input');
const value = ref('');
const busy = ref(false);
const picking = ref(false);
const message = ref<Message | null>(null);
/** Gives up the system's window open for this dialog, which closes it. */
let pickAbort: AbortController | null = null;

useReturnFocus(open);

function stopPicking(): void {
	pickAbort?.abort();
	pickAbort = null;
	picking.value = false;
}

onScopeDispose(stopPicking);

// Filled once on opening: the status behind the dialog may be read again
// meanwhile, and must not undo what is being typed.
watch(open, (isOpen) => {
	stopPicking();
	if (!isOpen) return;
	value.value = props.field?.value ?? '';
	busy.value = false;
	message.value = null;
});

function focusInput(): void {
	input.value?.focus();
}

function keepDigits(event: InputEvent): void {
	if (props.field?.numeric) digitsOnly(event);
}

/** Chooses the value in the system's window, which opens at the value typed. */
async function pick(): Promise<void> {
	const field = props.field;
	if (!field?.pick || picking.value) return;
	const abort = new AbortController();
	pickAbort = abort;
	picking.value = true;
	message.value = null;
	try {
		const chosen = await field.pick(value.value.trim(), abort.signal);
		if (abort.signal.aborted || chosen === null) return;
		value.value = chosen;
		await nextTick();
		void form.value?.validate();
		focusInput();
	} catch (error) {
		if (!abort.signal.aborted) message.value = errorMessage(error);
	} finally {
		if (pickAbort === abort) {
			pickAbort = null;
			picking.value = false;
		}
	}
}

async function save(): Promise<void> {
	const field = props.field;
	if (!field || busy.value || picking.value) return;
	if (!field.unsaved && value.value.trim() === field.value) {
		open.value = false;
		return;
	}
	if (!(await form.value?.validate())?.valid) return;

	busy.value = true;
	message.value = null;
	let done = false;
	try {
		done = await field.save(value.value.trim(), (said) => (message.value = said));
	} catch (error) {
		message.value = errorMessage(error);
	}
	busy.value = false;
	if (done) open.value = false;
}
</script>
