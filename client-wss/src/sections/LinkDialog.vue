<template>
	<VDialog v-model="open" max-width="560" :aria-labelledby="titleId" @after-enter="focusInput">
		<VForm @submit.prevent="link(pasted)">
			<VCard variant="elevated">
				<VCardTitle :id="titleId" tag="h2" class="text-wrap">{{ t('linkTitle') }}</VCardTitle>

				<VCardText class="pt-2">
					<p>{{ t('linkIntro') }}</p>
					<p class="text-medium-emphasis mt-3">{{ t('linkHow') }}</p>
					<p class="text-medium-emphasis mt-3 mb-5">{{ t('linkDataNote') }}</p>
					<VTextarea
						ref="input"
						v-model="pasted"
						:label="t('linkCodeLabel')"
						rows="3"
						auto-grow
						autocomplete="off"
						autocapitalize="none"
						spellcheck="false"
					/>
					<CodeScanner v-if="scanning" @code="scanned" />
					<StatusLine :message="message" />
				</VCardText>

				<VCardActions class="flex-wrap">
					<VBtn :aria-pressed="scanning" @click="scanning = !scanning">
						{{ scanning ? t('scanStop') : t('scanButton') }}
					</VBtn>
					<VSpacer />
					<VBtn variant="text" @click="open = false">{{ t('cancel') }}</VBtn>
					<VBtn
						type="submit"
						color="primary"
						variant="flat"
						:loading="linking"
						:disabled="linking || pasted.trim() === ''"
					>
						{{ t('linkButton') }}
					</VBtn>
				</VCardActions>
			</VCard>
		</VForm>
	</VDialog>
</template>

<script setup lang="ts">
import { ref, useId, useTemplateRef, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { serverApi } from '@/api/client';
import type { UpstreamStatus } from '@/api/types';
import CodeScanner from '@/components/CodeScanner.vue';
import StatusLine from '@/components/StatusLine.vue';
import { info, type Message } from '@/composables/messages';
import { upstreamError } from '@/composables/upstream';
import { notify } from '@/composables/useNotify';
import { useReturnFocus } from '@/composables/useReturnFocus';

/**
 * Linking this server, a main, to another main as its subordinate: what that
 * means, where the main's pairing code comes from, and the code, pasted or
 * scanned with the camera. Once linked, the section shows the link, and the
 * focus goes to its heading.
 */
const open = defineModel<boolean>({ required: true });
const emit = defineEmits<{ linked: [upstream: UpstreamStatus] }>();

const { t } = useI18n();
const titleId = useId();
const input = useTemplateRef<{ focus: () => void }>('input');
const pasted = ref('');
const scanning = ref(false);
const linking = ref(false);
const message = ref<Message | null>(null);

// The row that opened the dialog goes with the link: the link's section takes its place.
useReturnFocus(open, () => document.getElementById('upstream-h'));

// A closed dialog keeps no code and no camera.
watch(open, (isOpen) => {
	if (isOpen) {
		pasted.value = '';
		message.value = null;
		linking.value = false;
	}
	scanning.value = false;
});

function focusInput(): void {
	input.value?.focus();
}

async function link(code: string): Promise<void> {
	const text = code.trim();
	if (text === '' || linking.value) return;
	linking.value = true;
	scanning.value = false;
	message.value = info('linking');
	let upstream: UpstreamStatus;
	try {
		upstream = await serverApi.link(text);
	} catch (error) {
		message.value = upstreamError(error);
		return;
	} finally {
		linking.value = false;
	}

	emit('linked', upstream);
	notify({ key: 'linked', values: { name: upstream.name ?? '' } });
	open.value = false;
}

/** A code the camera saw: linked at once, and the camera stops. */
function scanned(code: string): void {
	if (!linking.value) void link(code);
}
</script>
