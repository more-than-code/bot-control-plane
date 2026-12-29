<script lang="ts">
	import { onMount } from 'svelte';
	import { csrfFetch } from '@more-than-code/product-kit-web';
	import { Chat, ChatSession } from '@more-than-code/product-kit-web/chat';
	import { HumanCheck } from '@more-than-code/product-kit-web/human-check';
	import { ErrorState, LoadingState } from '@more-than-code/product-kit-web/state';
	import { createTheme } from '@more-than-code/product-kit-web/theme';
	import { ASK_ACTION, askFetch, askLink, ASK_PATH, askStopPath, problemKey } from '$lib/ask/ask';
	import { t } from '$lib/ask/i18n';
	import { count } from '$lib/count';
	import { CHAT_MAX_LENGTH } from '$lib/chat';
	import { CSRF_HEADER, readState } from '$lib/demo';
	import { SITE_URL, SUPPORT_EMAIL } from '$lib/site';

	// The support chat of deploybot.dev, which shows this page in a frame. It has no button that changes anything.
	// A link to the site changes the site's page, which loads this one anew: `load` below brings the conversation
	// back. The microphone shows once the site's script answers and its frame allows it.
	createTheme({ key: 'deploybot.theme' });

	let on = $state<boolean | null>(null);
	let siteKey = $state('');
	let offline = $state(false);
	/** Someone waits for the human check: the first question is on its way. */
	let check = $state<{ pass: (token: string) => void; fail: () => void } | null>(null);

	function pass(signal?: AbortSignal | null): Promise<string> {
		return new Promise<string>((resolve, reject) => {
			check = { pass: resolve, fail: () => reject(new Error('human check')) };
			signal?.addEventListener('abort', () => reject(new Error('stopped')), { once: true });
		}).finally(() => (check = null));
	}
	const session: ChatSession = new ChatSession({
		url: ASK_PATH,
		stopUrl: askStopPath,
		fetch: askFetch(csrfFetch(CSRF_HEADER), pass, () => session.keepFields)
	});

	async function start() {
		offline = false;
		try {
			const state = await readState();
			// Before the chat shows, so that its notice is right from the start.
			if (state.ask) await session.load();
			[on, siteKey] = [state.ask, state.site_key];
			// deploybot.dev has counted its own page; this counts only that the chat was opened on it.
			if (on) count('site-chat');
		} catch {
			offline = true;
		}
	}
	onMount(() => void start());
</script>

<svelte:head><title>{t('title')}</title></svelte:head>

{#snippet notice()}
	{#if check}
		<div class="text-foreground pb-3">
			<HumanCheck {siteKey} action={ASK_ACTION} onpass={(token) => token && check?.pass(token)} onfail={() => check?.fail()} />
		</div>
	{/if}
	{t('notice')}{#if session.keep === 'off'}{' '}{t('notice_not_kept')}{/if}
	<!-- Always a new tab, never the site's page: the Privacy Policy has no chat, so a half-written question would be lost. -->
	<a class="underline underline-offset-4" href="{SITE_URL}/privacy" target="_blank" rel="noopener" onclick={(event) => event.stopPropagation()}>{t('privacy')}</a>
{/snippet}

<main class="bg-background flex h-dvh flex-col">
	<h1 class="sr-only">{t('title')}</h1>
	{#if on}
		<Chat
			{session}
			closeTo={SITE_URL}
			dictation
			intro={t('intro')}
			placeholder={t('placeholder')}
			{notice}
			keepLate={t('keep_late')}
			starters={[t('starter_what'), t('starter_safe'), t('starter_start')]}
			maxLength={CHAT_MAX_LENGTH}
			markdown={{ link: (address) => askLink(address, location.href) }}
			problemText={(problem) => {
				const key = problemKey(problem.code);
				return key && t(key);
			}}
		/>
	{:else if on === false}
		<p class="p-4 text-sm">{t('off')} <a class="text-primary underline-offset-4 hover:underline" href="mailto:{SUPPORT_EMAIL}">{SUPPORT_EMAIL}</a></p>
	{:else if offline}
		<div class="p-4"><ErrorState message={t('offline')} onretry={start} /></div>
	{:else}
		<div class="p-4"><LoadingState /></div>
	{/if}
</main>
