<style lang="scss" module>
// The code in the middle: the time it has left over its QR code, and under it
// Copy the code, then Get a new code.
.code {
	display: flex;
	flex-direction: column;
	align-items: center;
	gap: 0.75rem;
	margin-block-start: 0.5rem;
	text-align: center;
}

.timer {
	margin: 0;
	font-variant-numeric: tabular-nums;
}

// The QR code keeps its own white background in the dark theme: phones scan
// dark modules on light best.
.qr {
	display: block;
	width: 16rem;
	max-width: 100%;
	height: auto;
	image-rendering: pixelated;
	border: 1px solid rgb(var(--v-theme-outline));
	border-radius: 0.5rem;
}

.expired {
	margin: 0;
}

.button {
	min-width: 14rem;
}

.status {
	text-align: center;
}
</style>

<template>
	<div ref="panel">
		<!-- The dialog's text drops its first child's margin; the panel's first is its own. -->
		<p class="mt-0 mb-4">{{ t('pairIntro') }}</p>
		<PairTargetField
			class="mb-4"
			:label="t('deviceGroup')"
			:model-value="code.machine"
			variant="outlined"
			density="comfortable"
			hide-details
			@update:model-value="newCode"
		/>

		<div :class="$style.code">
			<template v-if="code.qr">
				<p :class="$style.timer">
					<I18nT keypath="expiresIn" scope="global">
						<template #time>
							<bdi>{{ formatLeft(code.left) }}</bdi>
						</template>
					</I18nT>
				</p>
				<img :class="$style.qr" :src="code.qr" :alt="t('qrAlt')" width="512" height="512" />
				<VBtn
					:class="$style.button"
					color="primary"
					variant="tonal"
					:prepend-icon="copied ? mdiCheck : mdiContentCopy"
					@click="copy"
				>
					{{ t(copied ? 'codeCopied' : 'copyCode') }}
				</VBtn>
			</template>
			<p v-else-if="code.expired" :class="$style.expired">{{ t('pairExpired') }}</p>
			<VBtn
				:class="$style.button"
				color="primary"
				variant="flat"
				:prepend-icon="mdiRefresh"
				@click="newCode()"
			>
				{{ t('getNewCode') }}
			</VBtn>
		</div>
		<!-- The button shows that the code was copied; a screen reader hears it here. -->
		<p role="status" class="d-sr-only">{{ copied ? t('copied') : '' }}</p>
		<StatusLine :class="$style.status" :message="message" />

		<div v-if="refusals.length">
			<h3 :class="['text-title-large', s.subtitle]">{{ t('refusedTitle') }}</h3>
			<ul :class="s.cards">
				<ItemCard
					v-for="refusal in refusals"
					:key="`${refusal.at}|${refusal.app}|${refusal.device}`"
				>
					<p class="mb-3">
						<I18nT keypath="refused" scope="global">
							<template #app>
								<code
									><bdi>{{ refusal.app }}</bdi></code
								>
							</template>
						</I18nT>
					</p>
					<FactList>
						<FactItem :label="t('device')">
							<bdi v-if="refusal.device">{{ refusal.device }}</bdi>
							<template v-else>—</template>
						</FactItem>
						<FactItem :label="t('when')">{{ format.time(refusal.at) }}</FactItem>
					</FactList>
					<!-- Only an id the server could serve gets the offer. -->
					<template v-if="validAppId(refusal.app)" #actions>
						<VBtn color="primary" variant="flat" @click="addRefused(refusal.app)">
							{{ t('addIt') }}
						</VBtn>
					</template>
				</ItemCard>
			</ul>
		</div>
	</div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue';
import { I18nT, useI18n } from 'vue-i18n';
import { mdiCheck, mdiContentCopy, mdiRefresh } from '@mdi/js';
import { serverApi } from '@/api/client';
import { validAppId } from '@/api/ids';
import type { Refusal } from '@/api/types';
import FactItem from '@/components/FactItem.vue';
import FactList from '@/components/FactList.vue';
import ItemCard from '@/components/ItemCard.vue';
import PairTargetField from '@/components/PairTargetField.vue';
import StatusLine from '@/components/StatusLine.vue';
import { errorMessage, info, type Message } from '@/composables/messages';
import { useFormat } from '@/composables/useFormat';
import { formatLeft, ownCode } from '@/composables/usePairingCode';
import { usePolling } from '@/composables/usePolling';
import { rescueFocus } from '@/composables/useReturnFocus';
import s from '@/styles/section.module.scss';

const { t } = useI18n();
const format = useFormat();
const message = ref<Message | null>(null);
const refusals = ref<Refusal[]>([]);
const panel = useTemplateRef<HTMLElement>('panel');
const code = ownCode.state;

/** A new code, for machine when given (a device chosen in the field), else for the same one. */
async function newCode(machine?: string): Promise<void> {
	try {
		await ownCode.issue(machine);
	} catch (error) {
		message.value = errorMessage(error);
		return;
	}
	message.value = null;
}

/** How long Copy the code shows a check mark and "Copied" after a copy. */
const COPIED_MS = 3000;
/** The code was copied just now: its button says so. */
const copied = ref(false);
let copiedTimer: ReturnType<typeof setTimeout> | undefined;

function showCopied(on: boolean): void {
	clearTimeout(copiedTimer);
	copied.value = on;
	if (on) copiedTimer = setTimeout(() => (copied.value = false), COPIED_MS);
}

// A new code is not the one copied.
watch(
	() => code.text,
	() => showCopied(false),
);

/** The code's text, which the panel does not show, to paste on the device. */
async function copy(): Promise<void> {
	try {
		await navigator.clipboard.writeText(code.text);
	} catch {
		showCopied(false);
		message.value = { key: 'copyCodeFailed', error: true };
		return;
	}
	message.value = null;
	showCopied(true);
}

// Opening the dialog issues a code unless the one on screen is still valid,
// so opening it again does not revoke it. While it is open, a code that runs
// out is replaced by itself, the QR code staying on screen meanwhile; a closed
// dialog's code just runs out.
onMounted(() => {
	ownCode.renewWith(() => void newCode());
	if (!ownCode.valid()) void newCode();
});
onBeforeUnmount(() => {
	ownCode.renewWith(null);
	clearTimeout(copiedTimer);
});

async function loadRefusals(): Promise<void> {
	try {
		refusals.value = await serverApi.refusals();
	} catch {
		// The pairing itself still works; the next poll retries.
	}
}

usePolling(loadRefusals);

async function addRefused(id: string): Promise<void> {
	try {
		await serverApi.addApp({ id });
	} catch (error) {
		message.value = errorMessage(error);
		return;
	}
	message.value = info('addedRetry');
	await loadRefusals();
	// The panel lives in a dialog: the focus stays there, on the dialog's title.
	await rescueFocus(panel.value?.closest('[role="dialog"]')?.querySelector<HTMLElement>('h2'));
}
</script>
