<script lang="ts">
	import { t } from '$lib/i18n';
	import { ReleaseList } from '@more-than-code/product-kit-web/release-notes';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';

	let { data } = $props();
</script>

<svelte:head>
	<title>{t('shell_whats_new')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('shell_whats_new')} subtitle={t('news_about')} />
<!-- The kit's list: one section per release, id v0.2.56 (the bell links to it), the date, code spans. -->
<!-- The changelog itself is written in English only. -->
<div lang="en">
	<ReleaseList releases={data.releases} unreleasedLabel={t('news_unreleased')} />
</div>
