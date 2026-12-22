<script lang="ts">
	import { page } from '$app/state';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { messageText, t } from '$lib/i18n';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
</script>

<svelte:head>
	<title>{page.status} · Deploybot</title>
</svelte:head>

<PageHeader title={String(page.status)} subtitle={page.error?.message ? messageText(page.error.message) : t('shell_went_wrong')} />
<p><Button href="/projects" variant="link">{t('shell_projects')}</Button></p>
