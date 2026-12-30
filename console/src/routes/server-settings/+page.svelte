<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { onMount, tick } from 'svelte';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SectionNav } from '@more-than-code/product-kit-web/section-nav';
	import { accountTrail } from '$lib/account-trail';
	import { t } from '$lib/i18n';
	import { keyGroupOf, keyText, savedKeys, sectionHref, sectionName, SECTIONS, tableHref, type KeyGroupId, type ServerSettings } from '$lib/owner-settings';
	import { settingsVisit } from '$lib/settings-visit.svelte';
	import KeysForm from './KeysForm.svelte';
	import LimitRows from './LimitRows.svelte';
	import OnServer from './OnServer.svelte';
	import OpenSettings from './OpenSettings.svelte';
	import SavedKeys from './SavedKeys.svelte';
	import SecretLocks from './SecretLocks.svelte';

	const visit = settingsVisit();
	const list = $derived(visit.list);
	/** A link to one key's form (`?set=robot-check`) opens it without the list: the form asks for its own passkey. */
	const group = $derived(keyGroupOf(page.url.searchParams.get('set')));
	/** The visitors' amount is a limit now, so a link to its old form leads to its page. */
	const moved = $derived(page.url.searchParams.get('set') === 'visitor-chats');
	/** The tables have a page of their own, so an old link to one leads there. */
	const table = $derived(tableHref(page.url.hash));
	/** The sidebar: each section's title with the titles in it below, in the page's order. */
	const sections = $derived(
		list
			? [
					{
						heading: t('srvkeys_title'),
						items: [
							...savedKeys(list).map((id) => ({ id: `key-${id}`, label: t(keyText('name', id)) })),
							...(list.visitorChats ? [{ id: 'visitor-key', label: t('visitq_key') }] : [])
						]
					},
					{ heading: t('srvlimits_counts'), items: SECTIONS.map((id) => ({ id: `limit-${id}`, label: t(sectionName(id)) })) },
					...(list.locks ? [{ heading: t('srvlock_title'), items: [{ id: 'aws-key', label: t('srvlock_aws') }, { id: 'recovery-key', label: t('bstore_recovery') }] }] : []),
					{
						heading: t('srvset_on_server'),
						items: [{ id: 'features', label: t('srvset_features') }, { id: 'file', label: t('srvset_file') }]
					}
				]
			: []
	);

	let mounted = $state(false);
	onMount(() => {
		mounted = true;
		return () => (visit.done = '');
	});
	$effect(() => {
		if (!mounted) return;
		if (moved) void goto(sectionHref('visitor-chats'), { replaceState: true });
		else if (table && !group) void goto(table, { replaceState: true });
		else if (group) {
			visit.stop();
			visit.done = '';
		}
		else visit.start();
	});

	/** After a save or a clear; the assistant's choice counts at once, a key after a restart. */
	const changed = (next: ServerSettings, id: KeyGroupId, step: 'saved' | 'cleared') => done(next, t(id === 'assistant-actions' ? `srvkeys_actions_${step}_now` : `srvkeys_${step}_now`));

	async function done(next: ServerSettings, says: string) {
		visit.changed(next, says);
		if (group) await goto('/server-settings', { replaceState: true });
		await tick();
		document.getElementById('keys-done')?.focus();
	}

	/** A key made or removed changes what the limit's row says, without a new read of the list. */
	function visitorKey(on: boolean) {
		if (list?.visitorChats) visit.list = { ...list, visitorChats: { key: on, now: on ? list.visitorChats.now : null } };
	}
</script>

<svelte:head>
	<title>{t(group ? keyText('form', group) : 'srvset_title')} · Deploybot</title>
</svelte:head>

<!-- A link opens a form without the list, so the form itself says what the setting is for and where it belongs. -->
{#snippet before()}<Breadcrumbs items={accountTrail(...(group ? [{ label: t('srvset_title'), href: '/server-settings' }, { label: t(keyText('name', group)) }] : [{ label: t('srvset_title') }]))} />{/snippet}
<PageHeader {before} title={t(group ? keyText('form', group) : 'srvset_title')} subtitle={t(group ? keyText('about', group) : 'srvset_about')} />
{#if group}
	{#key group}<KeysForm {group} onlost={visit.lost} onsaved={(next) => changed(next, group, 'saved')} />{/key}
{:else if list}
	<div class="grid grid-cols-[minmax(0,1fr)] gap-6">
		{#if visit.done}<div id="keys-done" tabindex="-1" class="outline-none"><Notice tone="success">{visit.done}</Notice></div>{/if}
		<SectionNav {sections} class="grid gap-6">
			<SavedKeys {list} onlost={visit.lost} oncleared={(next, id) => changed(next, id, 'cleared')} onvisitorkey={visitorKey} />
			<LimitRows {list} />
			{#if list.locks}<SecretLocks locks={list.locks} onlost={visit.lost} onconfirmed={(next) => done(next, t('srvlock_confirmed_now'))} />{/if}
			<OnServer {list} />
		</SectionNav>
	</div>
{:else if !moved && !table}
	<OpenSettings {visit} says={t('srvset_asks')} />
{/if}
