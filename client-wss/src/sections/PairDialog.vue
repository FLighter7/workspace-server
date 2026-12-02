<style lang="scss" module>
.title {
	outline: none;
}
</style>

<template>
	<VDialog
		v-model="open"
		max-width="560"
		scrollable
		:aria-labelledby="titleId"
		@after-enter="focusTitle"
		@after-leave="shown = false"
	>
		<VCard variant="elevated">
			<VCardTitle
				:id="titleId"
				ref="heading"
				tag="h2"
				tabindex="-1"
				:class="['text-wrap', $style.title]"
			>
				{{ t('pairDevice') }}
			</VCardTitle>

			<VCardText class="pt-2">
				<!-- Mounted from opening until it has faded out: opening issues a code,
				     and the refusals are polled only while they are on screen. -->
				<PairPanel v-if="shown" />
			</VCardText>

			<VCardActions>
				<VSpacer />
				<VBtn variant="text" @click="open = false">{{ t('close') }}</VBtn>
			</VCardActions>
		</VCard>
	</VDialog>
</template>

<script setup lang="ts">
import { ref, useId, useTemplateRef, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { useReturnFocus } from '@/composables/useReturnFocus';
import PairPanel from './PairPanel.vue';

/** Pair a device: a dialog the size of Add an app's, around the pairing panel. */
const open = defineModel<boolean>({ required: true });

const { t } = useI18n();
const titleId = useId();
const heading = useTemplateRef<{ $el: HTMLElement }>('heading');
/** The panel is mounted: from opening until the dialog has faded out. */
const shown = ref(false);

watch(
	open,
	(isOpen) => {
		if (isOpen) shown.value = true;
	},
	{ immediate: true },
);

useReturnFocus(open);

/** The title first, so a screen reader starts at the top, before the texts. */
function focusTitle(): void {
	heading.value?.$el.focus();
}
</script>
