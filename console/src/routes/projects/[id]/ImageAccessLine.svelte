<script lang="ts">
	import Plug from '@lucide/svelte/icons/plug';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { t } from '$lib/i18n';
	import { accessLineText, type AccessLineState } from '$lib/settings-auto';

	/**
	 * The one line under the Image field (api-v1 v1.29 item 6). A polite status, so a new answer is read out, and the
	 * field's `aria-describedby` names `id`. Connect GitHub is a button when the API offers it and the person is an
	 * admin (`onConnect` opens GitHub in a new tab, so the unsaved edit stays); otherwise a link to Settings.
	 */
	let {
		id,
		state,
		settingsHref,
		canConnect = false,
		onConnect
	}: {
		id: string;
		state: AccessLineState;
		settingsHref: string;
		canConnect?: boolean;
		onConnect?: () => void;
	} = $props();

	const line = $derived(accessLineText(state));
</script>

<p {id} role="status" class="text-muted-foreground flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-sm break-words" data-image-access>
	<span class="min-w-0">{line.text}</span>
	{#if line.github}
		<!-- api-v1 v1.53: an organization has not granted the GitHub app; the fix is on GitHub, not here. -->
		<a class="text-foreground underline underline-offset-3" href={line.github} rel="noopener noreferrer" target="_blank"
			>{t('image_access_grant')}<span class="sr-only">{` ${t('tag_new_tab')}`}</span></a
		>
	{:else if line.connect && canConnect && onConnect}
		<Button type="button" variant="outline" size="sm" onclick={onConnect}>
			<Plug class="size-4" />
			{t('github_connect')}<span class="sr-only">{` ${t('tag_new_tab')}`}</span>
		</Button>
	{:else if line.connect || line.settings}
		<!-- A new tab keeps the unsaved edit in this drawer. -->
		<a class="text-foreground underline underline-offset-3" href={settingsHref} rel="noopener noreferrer" target="_blank"
			>{t('tag_registries_link')}<span class="sr-only">{` ${t('tag_new_tab')}`}</span></a
		>
	{/if}
</p>
