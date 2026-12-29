<script lang="ts">
	import { goto, invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { onMount, tick, untrack } from 'svelte';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SectionNav } from '@more-than-code/product-kit-web/section-nav';
	import { accountTrail } from '$lib/account-trail';
	import { ApiError, failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { challengeFresh, passkeyUnsupported, type Prepared } from '$lib/passkey';
	import { signinLocation } from '$lib/safe-next';
	import { hasSavedKeys, keyGroupOf, keyText, prepareSettings, readSettings, settingGroups, type KeyGroupId, type ServerSettings } from '$lib/owner-settings';
	import KeysForm from './KeysForm.svelte';
	import SavedKeys from './SavedKeys.svelte';
	import SettingsList from './SettingsList.svelte';

	/** What a save or clear says: most groups wait for a restart. */
	const SAID = { 'assistant-actions': ['srvkeys_actions_saved_now', 'srvkeys_actions_cleared_now'], 'visitor-chats': ['srvkeys_day_saved_now', 'srvkeys_day_cleared_now'] } as const;
	const said = (id: KeyGroupId, cleared: 0 | 1) => t(id === 'assistant-actions' || id === 'visitor-chats' ? SAID[id][cleared] : cleared ? 'srvkeys_cleared_now' : 'srvkeys_saved_now');

	// The list lives here only, never in storage or the URL, and goes when the page is left.
	let list = $state.raw<ServerSettings | null>(null);
	/** A link to one key's form (`?set=robot-check`) opens it without the list. */
	const group = $derived(keyGroupOf(page.url.searchParams.get('set')));
	/** The list's sections in its order: `SavedKeys`, then what `SettingsList` draws. */
	const sections = $derived(
		list
			? [
					...(hasSavedKeys(list) ? [{ id: 'keys', label: t('srvkeys_title') }] : []),
					{ id: 'features', label: t('srvset_features') },
					...settingGroups(list).map(({ id }) => ({ id, label: t(`srvset_group_${id}`) }))
				]
			: []
	);
	/** What the last save or clear did. */
	let done = $state('');
	let message = $state('');
	let needsPasskey = $state(false);
	let unsupported = $state<string | null>(null);
	let busy = $state(true);
	/** The challenge for the next tap: Safari opens its prompt only straight from a tap. */
	let next: Prepared<PublicKeyCredentialRequestOptions> | null = null;
	let visit = new AbortController();
	let visits = $state(0);

	/** True when the page is no longer theirs to use, and is on its way out. */
	function lost(err: unknown): boolean {
		const status = err instanceof ApiError ? err.status : 0;
		if (status === 401) location.assign(signinLocation(page.url));
		// No longer the owner: the layout reads the session again and the load answers "not found".
		else if (status === 404) void invalidateAll();
		else return false;
		return true;
	}

	async function open() {
		const { signal } = visit;
		busy = true;
		message = '';
		try {
			const ready = challengeFresh(next) && next ? next : await prepareSettings();
			next = null;
			if (signal.aborted) return;
			const answer = await readSettings(ready, signal);
			if (signal.aborted) return;
			if (answer.ok) list = answer.list;
			else message = answer.message;
		} catch (err) {
			if (signal.aborted) return;
			if (lost(err)) return;
			needsPasskey = err instanceof ApiError && err.code === 'conflict';
			if (!needsPasskey) message = err instanceof ApiError && err.status === 403 ? t('srvset_refused') : failureMessage(err);
		} finally {
			if (!signal.aborted) busy = false;
		}
		if (list || needsPasskey) return;
		// A failure here waits for the tap, which prepares again and says what went wrong.
		const prepared = await prepareSettings().catch(() => null);
		if (!signal.aborted) next = prepared;
	}

	/** The answer of a save or clear is the new list, so the list needs no passkey of its own. */
	async function changed(next: ServerSettings, text: string) {
		list = next;
		done = text;
		if (group) await goto('/server-settings', { replaceState: true });
		await tick();
		document.getElementById('keys-done')?.focus();
	}

	/** A key made or removed changes what the daily limit's row says, without a new read of the list. */
	function visitorKey(on: boolean) {
		if (list?.visitorChats) list = { ...list, visitorChats: { ...list.visitorChats, key: on, now: on ? list.visitorChats.now : null } };
	}

	function start() {
		visit.abort();
		visit = new AbortController();
		next = null;
		needsPasskey = false;
		unsupported = passkeyUnsupported();
		if (unsupported) busy = false;
		else void open();
	}

	function leave() {
		visit.abort();
		list = null;
		done = '';
		// A new form, so a typed key does not stay in a page the browser keeps.
		visits += 1;
	}

	// The form asks for its own passkey, so the list's prompt waits until the form is left. A list read before stays.
	let mounted = $state(false);
	$effect(() => {
		if (!mounted) return;
		if (group) visit.abort();
		else if (!untrack(() => list)) untrack(start);
	});
	$effect(() => {
		if (group) untrack(() => (done = ''));
	});

	onMount(() => {
		mounted = true;
		return leave;
	});
</script>

<!-- A page the browser kept and shows again (Back from another site) starts over, like a reload. -->
<svelte:window onpagehide={leave} onpageshow={(event) => event.persisted && !group && start()} />

<svelte:head>
	<title>{t(group ? keyText('form', group) : 'srvset_title')} · Deploybot</title>
</svelte:head>

<!-- A link opens a form without the list, so the form itself says what the setting is for and where it belongs. -->
{#snippet before()}<Breadcrumbs items={accountTrail(...(group ? [{ label: t('srvset_title'), href: '/server-settings' }, { label: t(keyText('name', group)) }] : [{ label: t('srvset_title') }]))} />{/snippet}
<PageHeader {before} title={t(group ? keyText('form', group) : 'srvset_title')} subtitle={t(group ? keyText('about', group) : 'srvset_about')} />
{#if group}
	{#key `${group} ${visits}`}<KeysForm {group} onlost={lost} onsaved={(next) => changed(next, said(group, 0))} />{/key}
{:else if list}
	<div class="grid grid-cols-[minmax(0,1fr)] gap-6">
		{#if done}<div id="keys-done" tabindex="-1" class="outline-none"><Notice tone="success">{done}</Notice></div>{/if}
		<SectionNav {sections} class="grid gap-6">
			<SavedKeys {list} onlost={lost} oncleared={(next, id) => changed(next, said(id, 1))} onvisitorkey={visitorKey} />
			<SettingsList {list} />
		</SectionNav>
	</div>
{:else}
	<div class="grid max-w-prose justify-items-start gap-3">
		{#if unsupported}
			<Notice tone="error">{unsupported}</Notice>
		{:else if needsPasskey}
			<p class="text-sm">{t('srvset_needs')}</p>
			<Button href="/account/passkeys" class="max-sm:min-h-11">{t('passkey_add')}</Button>
		{:else}
			<p class="text-muted-foreground text-sm">{t('srvset_asks')}</p>
			{#if message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}
			{#if busy}
				<p class="text-muted-foreground text-sm" role="status">{t('envset_show_waiting')}</p>
			{:else}
				<Button type="button" class="max-sm:min-h-11" onclick={open}>{t('passkey_confirm')}</Button>
			{/if}
		{/if}
	</div>
{/if}
