<script lang="ts">
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { PROJECTS_MAX } from '$lib/save-link-page';

	/** A save link that can't be shown (docs/spec-save-pages.md): what is wrong with it, and that nothing was changed. */
	let { title, view, message, missing }: { title: string; view: 'invalid' | 'many' | 'missing' | 'error'; message: string | null; missing: string } = $props();
</script>

<PageHeader {title} />
<div class="mt-4">
	{#if view === 'error'}
		<Notice tone="error"><MessageText text={message ?? ''} /></Notice>
	{:else}
		<Notice tone="info">{view === 'missing' ? missing : view === 'many' ? t('save_link_many', { max: PROJECTS_MAX }) : t('save_link_bad')}</Notice>
	{/if}
</div>
