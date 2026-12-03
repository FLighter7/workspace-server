<style lang="scss" module>
// The server's icon, its name and role centred on it, and its state at the top
// right; a phone puts the state under them.
.head {
	display: flex;
	flex-wrap: wrap;
	align-items: flex-start;
	gap: 0.75rem 1.25rem;
	padding: 1.5rem;
}

.who {
	display: flex;
	flex: 1 1 16rem;
	align-items: center;
	gap: 1.25rem;
	min-width: 0;
}

.icon {
	display: grid;
	flex: none;
	place-items: center;
	width: 4rem;
	height: 4rem;
	color: rgb(var(--v-theme-primary));
	background: rgba(var(--v-theme-primary), 0.1);
	border-radius: 1rem;
}

.name {
	margin: 0;
	font-weight: 600;
	overflow-wrap: anywhere;
}

// The text, then the dot: green while devices can connect, red when they cannot.
.state {
	display: inline-flex;
	align-items: center;
	gap: 0.5em;
	color: rgb(var(--v-theme-success));

	&::after {
		content: '';
		flex: none;
		width: 0.55em;
		height: 0.55em;
		background: currentColor;
		border-radius: 50%;
	}
}

.down {
	color: rgb(var(--v-theme-error));
}

// What is wrong, said only when something is.
.alerts {
	display: grid;
	gap: 0.5rem;
	padding: 0 1.5rem 1rem;

	p {
		margin: 0;
	}
}

.error {
	color: rgb(var(--v-theme-error));
}

.warning {
	color: rgb(var(--v-theme-warning));
}

// The facts under a line, close together: the copy buttons do not push the
// rows apart.
.facts {
	display: grid;
	grid-template-columns: minmax(8.75rem, max-content) minmax(0, 1fr);
	align-items: center;
	gap: 0.25rem 1rem;
	margin: 0;
	padding: 0.75rem 0.75rem 0.875rem 1.5rem;
	border-block-start: thin solid rgba(var(--v-border-color), var(--v-border-opacity));

	@media (max-width: 30rem) {
		grid-template-columns: minmax(0, 1fr);
		gap: 0;
	}

	> div {
		display: contents;
	}

	dt {
		color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
	}

	dd {
		display: flex;
		align-items: center;
		gap: 0.25rem;
		min-width: 0;
		min-height: 1.75rem;
		margin: 0;
		overflow-wrap: anywhere;

		@media (max-width: 30rem) {
			margin-block-end: 0.5rem;
		}
	}
}

.copy {
	margin-block: -0.25rem;
}
</style>

<template>
	<VCard variant="flat" tag="section" :aria-labelledby="nameId">
		<div :class="$style.head">
			<div :class="$style.who">
				<span :class="$style.icon"><VIcon :icon="mdiServer" size="2rem" /></span>
				<div>
					<h2 :id="nameId" :class="['text-headline-small', $style.name]">
						<bdi>{{ status.name }}</bdi>
					</h2>
					<p class="text-body-medium text-medium-emphasis ma-0">
						{{ t(role === 'subordinate' ? 'roleSubordinate' : 'roleMain') }}
					</p>
				</div>
			</div>
			<p :class="['text-body-medium', 'ma-0', $style.state, !status.listening && $style.down]">
				{{ t(status.listening ? 'listening' : 'notListeningState') }}
			</p>
		</div>

		<div v-if="!status.listening || !status.mdnsRunning" :class="$style.alerts">
			<p v-if="!status.listening" :class="['text-body-medium', $style.error]">
				{{ t('notListening') }}
			</p>
			<p v-if="!status.mdnsRunning" :class="['text-body-medium', $style.warning]">
				{{ t('mdnsDown') }}
			</p>
		</div>

		<dl :class="['text-body-medium', $style.facts]">
			<div>
				<dt>{{ t('serverId') }}</dt>
				<dd>
					<code>{{ status.serverId }}</code>
					<VBtn
						:class="$style.copy"
						:icon="copied === 'id' ? mdiCheck : mdiContentCopy"
						:aria-label="t('copyServerId')"
						:title="t('copyServerId')"
						variant="text"
						size="small"
						density="comfortable"
						@click="copy('id', status.serverId)"
					/>
				</dd>
			</div>
			<div>
				<dt>{{ t('mdnsName') }}</dt>
				<dd>
					<code>{{ status.mdnsName }}</code>
					<VBtn
						:class="$style.copy"
						:icon="copied === 'mdns' ? mdiCheck : mdiContentCopy"
						:aria-label="t('copyMdnsName')"
						:title="t('copyMdnsName')"
						variant="text"
						size="small"
						density="comfortable"
						@click="copy('mdns', status.mdnsName)"
					/>
				</dd>
			</div>
			<div>
				<dt>{{ t('addresses') }}</dt>
				<dd>
					<span v-if="status.addresses.length">
						<template v-for="(address, i) in status.addresses" :key="address">
							<template v-if="i > 0">, </template><code>{{ address }}</code>
						</template>
					</span>
					<span v-else :class="$style.error">{{ t('noAddresses') }}</span>
				</dd>
			</div>
		</dl>

		<!-- The button shows that a value was copied; a screen reader hears it here. -->
		<p role="status" class="d-sr-only">{{ copied ? t('copied') : '' }}</p>
	</VCard>
</template>

<script setup lang="ts">
import { mdiCheck, mdiContentCopy, mdiServer } from '@mdi/js';
import { onBeforeUnmount, ref, useId } from 'vue';
import { useI18n } from 'vue-i18n';
import type { Role, Status } from '@/api/types';
import { notify } from '@/composables/useNotify';

/**
 * The server itself, at the top of its section: its name and role, whether
 * devices can connect, what is wrong when something is, and the facts a
 * device or a person may need, the ID and the .local name with Copy.
 */
defineProps<{ status: Status; role: Role }>();

const { t } = useI18n();
const nameId = useId();

/** How long a copy button shows a check mark after a copy. */
const COPIED_MS = 3000;
/** Which value was copied just now: its button shows a check mark. */
const copied = ref<'id' | 'mdns' | null>(null);
let copiedTimer: ReturnType<typeof setTimeout> | undefined;

async function copy(which: 'id' | 'mdns', text: string): Promise<void> {
	clearTimeout(copiedTimer);
	try {
		await navigator.clipboard.writeText(text);
	} catch {
		copied.value = null;
		notify({ key: 'copyValueFailed', error: true });
		return;
	}
	copied.value = which;
	copiedTimer = setTimeout(() => (copied.value = null), COPIED_MS);
}

onBeforeUnmount(() => clearTimeout(copiedTimer));
</script>
