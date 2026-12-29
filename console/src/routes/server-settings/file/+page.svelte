<script lang="ts">
	import { onMount } from 'svelte';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SectionNav } from '@more-than-code/product-kit-web/section-nav';
	import { accountTrail } from '$lib/account-trail';
	import { t } from '$lib/i18n';
	import { settingGroups } from '$lib/owner-settings';
	import { settingsVisit } from '$lib/settings-visit.svelte';
	import OpenSettings from '../OpenSettings.svelte';
	import SettingsList from '../SettingsList.svelte';

	// What Deploybot reads from its host at the start, read-only (docs/spec-where-settings-belong.md, Q3 and Q4).
	const visit = settingsVisit();
	const list = $derived(visit.list);
	const sections = $derived(list ? settingGroups(list).map(({ id }) => ({ id, label: t(`srvset_group_${id}`) })) : []);

	onMount(() => visit.start());
</script>

<svelte:head>
	<title>{t('srvset_on_server')} · Deploybot</title>
</svelte:head>

{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('srvset_title'), href: '/server-settings' }, { label: t('srvset_on_server') })} />{/snippet}
<PageHeader {before} title={t('srvset_on_server')} subtitle={t('srvset_file_about')} />
{#if list}
	<SectionNav {sections} class="grid gap-6"><SettingsList {list} /></SectionNav>
{:else}
	<OpenSettings {visit} says={t('srvset_asks')} />
{/if}
