<script lang="ts">
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { accountTrail } from '$lib/account-trail';
	import { t } from '$lib/i18n';
	import { sectionName } from '$lib/owner-settings';
	import SectionSettings from '../SectionSettings.svelte';

	let { data } = $props();
	const name = $derived(t(sectionName(data.section)));
</script>

<svelte:head>
	<title>{name} · Deploybot</title>
</svelte:head>

{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('srvset_title'), href: '/server-settings' }, { label: name })} />{/snippet}
<PageHeader {before} title={name} subtitle={t(sectionName(data.section, 'about'))} />
{#key data.section}<SectionSettings id={data.section} />{/key}
