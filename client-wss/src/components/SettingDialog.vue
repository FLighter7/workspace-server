<style lang="scss" module>
// A hint that warns: the UDP port's, which every paired device pays for.
.warning :global(.v-messages) {
	color: rgb(var(--v-theme-warning));
	opacity: 1;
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
					<VTextField
						ref="input"
						v-model="value"
						:class="field.warning && $style.warning"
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
					<StatusLine :message="message" />
				</VCardText>

				<VCardActions>
					<VSpacer />
					<VBtn variant="text" @click="open = false">{{ t('cancel') }}</VBtn>
					<VBtn type="submit" color="primary" variant="flat" :loading="busy" :disabled="busy">
						{{ t('save') }}
					</VBtn>
				</VCardActions>
			</VCard>
		</VForm>
	</VDialog>
</template>

<script setup lang="ts">
import { ref, useId, useTemplateRef, watch } from 'vue';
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
 * changes nothing.
 */
const props = defineProps<{ field: SettingField | null }>();
const open = defineModel<boolean>({ required: true });

const { t } = useI18n();
const titleId = useId();
const form = useTemplateRef<VForm>('form');
const input = useTemplateRef<{ focus: () => void }>('input');
const value = ref('');
const busy = ref(false);
const message = ref<Message | null>(null);

useReturnFocus(open);

// Filled once on opening: the status behind the dialog may be read again
// meanwhile, and must not undo what is being typed.
watch(open, (isOpen) => {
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

async function save(): Promise<void> {
	const field = props.field;
	if (!field || busy.value) return;
	if (value.value.trim() === field.value) {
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
