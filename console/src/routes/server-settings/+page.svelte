<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { onMount } from 'svelte';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SettingsGroup, SettingsRow } from '@more-than-code/product-kit-web/settings';
	import { accountTrail } from '$lib/account-trail';
	import { t } from '$lib/i18n';
	import { KEY_SECTIONS, keyGroupOf, keyText, sectionHref, sectionName, SECTIONS } from '$lib/owner-settings';
	import { sectionState } from '$lib/limit-words';
	import { settingsVisit } from '$lib/settings-visit.svelte';
	import KeysForm from './KeysForm.svelte';
	import OpenSettings from './OpenSettings.svelte';

	const visit = settingsVisit();
	/** A link to one key's form (`?set=robot-check`) opens it without the list: the form asks for its own passkey. */
	const group = $derived(keyGroupOf(page.url.searchParams.get('set')));
	/** Links from before the sections. */
	const old = $derived(page.url.hash === '#visitor-key' ? '#visitor-key' : page.url.searchParams.get('set') === 'visitor-chats' ? '' : null);

	let mounted = $state(false);
	onMount(() => {
		mounted = true;
	});
	$effect(() => {
		if (!mounted) return;
		if (old != null) void goto(sectionHref('visitor-chats') + old, { replaceState: true });
		else if (group) visit.stop();
		else visit.start();
	});
</script>

<svelte:head>
	<title>{t(group ? keyText('form', group) : 'srvset_title')} · Deploybot</title>
</svelte:head>

<!-- A link opens a form without the list, so the form itself says what the setting is for and where it belongs. -->
{#snippet before()}
	<Breadcrumbs
		items={accountTrail(
			...(group ? [{ label: t('srvset_title'), href: '/server-settings' }, { label: t(sectionName(KEY_SECTIONS[group])), href: sectionHref(KEY_SECTIONS[group]) }, { label: t(keyText('name', group)) }] : [{ label: t('srvset_title') }])
		)}
	/>
{/snippet}
<PageHeader {before} title={t(group ? keyText('form', group) : 'srvset_title')} subtitle={t(group ? keyText('about', group) : 'srvset_about')} />
{#if group}
	{#key group}
		<KeysForm
			{group}
			onlost={visit.lost}
			onsaved={(list) => {
				visit.changed(list, t(group === 'assistant-actions' ? 'srvkeys_actions_saved_now' : 'srvkeys_saved_now'));
				void goto(sectionHref(KEY_SECTIONS[group]), { replaceState: true });
			}}
		/>
	{/key}
{:else if visit.list}
	{@const list = visit.list}
	<SettingsGroup kind="product" title={t('srvset_sections')} class="max-w-3xl">
		{#each SECTIONS as id (id)}<SettingsRow title={t(sectionName(id))} description={sectionState(list, id)} href={sectionHref(id)} />{/each}
	</SettingsGroup>
{:else if old == null}
	<OpenSettings {visit} says={t('srvset_asks')} />
{/if}
