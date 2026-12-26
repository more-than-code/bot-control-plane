<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { onMount } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { ApiError, failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { passkeyUnsupported, type Prepared } from '$lib/passkey';
	import { signinLocation } from '$lib/safe-next';
	import { challengeFresh, prepareSettings, readSettings, type ServerSettings } from '$lib/server-settings';
	import SettingsList from './SettingsList.svelte';

	// The list lives here only, never in storage or the URL, and goes when the page is left.
	let list = $state.raw<ServerSettings | null>(null);
	let message = $state('');
	let needsPasskey = $state(false);
	let unsupported = $state<string | null>(null);
	let busy = $state(true);
	/** The challenge for the next tap: Safari opens its prompt only straight from a tap. */
	let next: Prepared<PublicKeyCredentialRequestOptions> | null = null;
	let visit = new AbortController();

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
			const status = err instanceof ApiError ? err.status : 0;
			if (status === 401) return location.assign(signinLocation(page.url));
			// No longer the owner: the layout reads the session again and the load answers "not found".
			if (status === 404) return void (await invalidateAll());
			needsPasskey = err instanceof ApiError && err.code === 'conflict';
			if (!needsPasskey) message = status === 403 ? t('srvset_refused') : failureMessage(err);
		} finally {
			if (!signal.aborted) busy = false;
		}
		if (list || needsPasskey) return;
		// A failure here waits for the tap, which prepares again and says what went wrong.
		const prepared = await prepareSettings().catch(() => null);
		if (!signal.aborted) next = prepared;
	}

	function start() {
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
	}

	onMount(() => {
		start();
		return leave;
	});
</script>

<!-- A page the browser kept and shows again (Back from another site) starts over, like a reload. -->
<svelte:window onpagehide={leave} onpageshow={(event) => event.persisted && start()} />

<svelte:head>
	<title>{t('srvset_title')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('srvset_title')} subtitle={t('srvset_about')} />
{#if list}
	<SettingsList {list} />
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
