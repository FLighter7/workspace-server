<style lang="scss" module>
.apps {
	display: flex;
	flex-wrap: wrap;
	gap: 0.25rem 0.75rem;
	padding: 0;
	margin: 0;
	list-style: none;
}

// Each stopped app with its Resume button beside it.
.stopped {
	gap: 0.5rem 1.25rem;

	> li {
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}
}

.note {
	margin-block: 0.75rem 0;
}

.error {
	color: rgb(var(--v-theme-error));
}
</style>

<template>
	<section aria-labelledby="upstream-h">
		<h2 id="upstream-h" ref="heading" tabindex="-1" :class="['text-title-large', s.subtitle]">
			{{ t('upstreamTitle') }}
		</h2>

		<VCard variant="flat">
			<VCardText>
				<FactList>
					<FactItem :label="t('upstreamMain')">
						<bdi>{{ upstream.name }}</bdi>
						{{ ' ' }}
						<code class="text-medium-emphasis">{{ upstream.serverId }}</code>
					</FactItem>
					<FactItem :label="t('upstreamState')">
						<StateBadge :tone="state.tone">{{ t(state.key) }}</StateBadge>
					</FactItem>
					<FactItem v-if="upstream.linkedAt" :label="t('linkedSince')">
						{{ format.time(upstream.linkedAt) }}
					</FactItem>
					<FactItem :label="t('lastSync')">
						{{ upstream.lastSync ? format.time(upstream.lastSync) : t('notYet') }}
					</FactItem>
					<FactItem :label="t('syncedApps')">
						<ul v-if="upstream.apps.length" :class="$style.apps">
							<li v-for="app in upstream.apps" :key="app">
								<code>{{ app }}</code>
							</li>
						</ul>
						<template v-else>{{ t('none') }}</template>
					</FactItem>
					<FactItem v-if="stopped.length" :label="t('stoppedApps')">
						<ul :class="[$style.apps, $style.stopped]">
							<li v-for="app in stopped" :key="app">
								<code>{{ app }}</code>
								<!-- A halted link syncs nothing until the server starts again. -->
								<VBtn
									v-if="!upstream.halted"
									size="small"
									:aria-label="t('resumeLabel', { app })"
									:loading="resuming === app"
									@click="resume(app)"
								>
									{{ t('resumeButton') }}
								</VBtn>
							</li>
						</ul>
					</FactItem>
					<FactItem v-if="diverged.length" :label="t('divergedApps')">
						<ul :class="$style.apps">
							<li v-for="app in diverged" :key="app">
								<code>{{ app }}</code>
							</li>
						</ul>
					</FactItem>
					<FactItem v-if="failing.length" :label="t('failingApps')">
						<ul :class="$style.apps">
							<li v-for="app in failing" :key="app">
								<code>{{ app }}</code>
							</li>
						</ul>
					</FactItem>
					<FactItem :label="t('admittedDevices')">
						{{ format.number(upstream.devices ?? 0) }}
					</FactItem>
				</FactList>
				<p v-if="stopped.length" :class="$style.note">
					{{ t(upstream.halted ? 'stoppedAppsHaltedText' : 'stoppedAppsText') }}
				</p>
				<p v-if="diverged.length" :class="$style.note">{{ t('divergedAppsText') }}</p>
				<p v-if="failing.length" :class="$style.note">{{ t('failingAppsText') }}</p>
				<p v-if="upstream.halted" :class="[$style.note, $style.error]">
					{{ t(haltedKey(upstream.reason)) }}
				</p>
				<p v-else-if="lookingForMain" :class="$style.note">{{ t('mainSteppedDownText') }}</p>
				<p v-else-if="!upstream.connected" :class="$style.note">{{ t('connectingText') }}</p>

				<div :class="[s.actions, 'mt-4']">
					<!-- A halted link reaches no main, and only the main issues codes. -->
					<VBtn v-if="!upstream.halted" color="primary" variant="flat" @click="inviteOpen = true">
						{{ t('inviteButton') }}
					</VBtn>
					<VBtn :loading="promoting" @click="promote">{{ t('promoteButton') }}</VBtn>
					<VBtn @click="unlink">{{ t('unlinkButton') }}</VBtn>
				</div>
			</VCardText>
		</VCard>

		<StatusLine :message="message" />

		<InviteDialog v-model="inviteOpen" :main="upstream.name ?? ''" />
	</section>
</template>

<script setup lang="ts">
import { computed, ref, useTemplateRef } from 'vue';
import { useI18n } from 'vue-i18n';
import { ApiError, serverApi } from '@/api/client';
import type { UpstreamStatus } from '@/api/types';
import FactItem from '@/components/FactItem.vue';
import FactList from '@/components/FactList.vue';
import StateBadge from '@/components/StateBadge.vue';
import StatusLine from '@/components/StatusLine.vue';
import { info, type Message } from '@/composables/messages';
import { haltedKey, resumeError, upstreamError } from '@/composables/upstream';
import { ask } from '@/composables/useConfirm';
import { useFormat } from '@/composables/useFormat';
import { notify } from '@/composables/useNotify';
import { invitedCode } from '@/composables/usePairingCode';
import { rescueFocus } from '@/composables/useReturnFocus';
import type { MessageKey } from '@/i18n';
import s from '@/styles/section.module.scss';
import InviteDialog from './InviteDialog.vue';

/**
 * The link to this server's main, while it is a subordinate: the link's
 * state, resuming an app the write guard stopped, the apps that wait for a
 * device's choice or that the quota holds, pairing this computer's browser
 * through the main, making this server the main, and unlinking. The section
 * polls the link; making this server the main or unlinking ends it, and the
 * panel goes with it.
 */
const props = defineProps<{
	/** Reads the link again; the panel goes when it has ended. */
	reload: () => Promise<void>;
}>();
const upstream = defineModel<UpstreamStatus>('upstream', { required: true });

const { t } = useI18n();
const format = useFormat();

const message = ref<Message | null>(null);
const promoting = ref(false);
/** The app whose Resume is in flight. */
const resuming = ref<string | null>(null);
const inviteOpen = ref(false);
const heading = useTemplateRef<HTMLElement>('heading');

const stopped = computed(() => upstream.value.stopped ?? []);
/** The apps whose files diverged from the main's, waiting for a device's choice. */
const diverged = computed(() => upstream.value.diverged ?? []);
/** The apps whose sync with the main the quota holds. */
const failing = computed(() =>
	Object.entries(upstream.value.failing ?? {})
		.filter(([, reason]) => reason === 'quota')
		.map(([app]) => app)
		.sort(),
);
/** The main stepped down to another one, which this server looks for. */
const lookingForMain = computed(
	() => !upstream.value.connected && upstream.value.reason === 'mainSteppedDown',
);

const state = computed((): { key: MessageKey; tone: 'on' | 'off' | 'error' } => {
	if (upstream.value.halted) return { key: 'stateHalted', tone: 'error' };
	if (upstream.value.connected) return { key: 'stateConnected', tone: 'on' };
	if (lookingForMain.value) return { key: 'stateLookingForMain', tone: 'off' };
	return { key: 'stateConnecting', tone: 'off' };
});

/**
 * "Resume" beside an app the write guard stopped: it syncs with the main
 * again at once, or once the main is in reach, with a fresh count. No
 * question: nothing is lost, and a write loop that goes on stops it again.
 */
async function resume(app: string): Promise<void> {
	if (resuming.value !== null) return;
	resuming.value = app;
	try {
		upstream.value = await serverApi.resume(app);
		message.value = {
			key: upstream.value.connected ? 'resumed' : 'resumedLater',
			values: { app },
		};
	} catch (error) {
		// The list in step: the app may have been resumed meanwhile, by a
		// restart or on another tab.
		await props.reload();
		message.value = resumeError(error);
	} finally {
		resuming.value = null;
	}
	// The button went with its row: the focus stays in the section.
	await rescueFocus(heading.value);
}

/**
 * "Make this server the main": a planned switch while the main is
 * reachable, confirmed; when it is not, or turns out not to be, a forced
 * switch behind a confirmation that says what happens next.
 */
async function promote(): Promise<void> {
	const name = upstream.value.name ?? '';
	const reachable = upstream.value.connected && !upstream.value.halted;
	if (reachable) {
		if (!(await ask({ title: 'promoteTitle', text: 'promoteText', ok: 'promoteOk' }))) return;
		const outcome = await switchTo(false);
		if (outcome !== 'unreachable') return;
	}
	if (
		!(await ask({
			title: 'promoteForceTitle',
			name,
			text: 'promoteForceText',
			ok: 'promoteForceOk',
		}))
	) {
		return;
	}
	await switchTo(true);
}

/**
 * Asks the server to become the main, and says how it went: in the
 * notification centre once it is the main, since the link and this panel end
 * with it; here when it is not.
 */
async function switchTo(force: boolean): Promise<'done' | 'unreachable' | 'failed'> {
	const name = upstream.value.name ?? '';
	promoting.value = true;
	message.value = info('promoting');
	try {
		const result = await serverApi.promote(force);
		message.value = null;
		if (force) notify(info('promotedForced'));
		else notify({ key: result.followed ? 'promoted' : 'promotedNotFollowed', values: { name } });
	} catch (error) {
		if (!force && error instanceof ApiError && error.reason === 'unreachable') {
			message.value = null;
			return 'unreachable';
		}
		message.value = upstreamError(error);
		return 'failed';
	} finally {
		promoting.value = false;
	}
	// A code of the old main means nothing here any more.
	invitedCode.drop();
	await ended();
	return 'done';
}

async function unlink(): Promise<void> {
	const name = upstream.value.name ?? '';
	if (!(await ask({ title: 'unlinkTitle', name, text: 'unlinkText', ok: 'unlinkOk' }))) return;
	try {
		const result = await serverApi.unlink();
		notify(info(result.forgotten ? 'unlinked' : 'unlinkedNotTold'));
	} catch (error) {
		message.value = upstreamError(error);
		return;
	}
	// A code of the old main means nothing here any more.
	invitedCode.drop();
	await ended();
}

/** The link ended: the panel goes with it, and the focus to the section's heading. */
async function ended(): Promise<void> {
	await props.reload();
	await rescueFocus();
}
</script>
