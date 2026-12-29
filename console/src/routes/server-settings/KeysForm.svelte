<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { HumanCheck } from '@more-than-code/product-kit-web/human-check';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import * as Select from '@more-than-code/product-kit-web/select';
	import { replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { ApiError, failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { t } from '$lib/i18n';
	import { ACTION_CHOICES, dollars, filesFromLink, KEY_GROUPS, keyProblem, KEYS_CHECK_ACTION, keysRefusal, keyText, parseDollars, prepareSettings, saveKeys, valuesToSave, withoutLinkValues, type KeyFacts, type KeyGroupId, type ServerSettings } from '$lib/owner-settings';
	import { PasskeyPrompt } from '$lib/passkey-step.svelte';
	import { PASSWORD_MANAGER_IGNORE, secretInput, supportsTextMask } from '$lib/secret-input';

	/**
	 * Saves one group of the server's own keys (api-v1 v1.118). A link opens it without the list, so the passkey is asked
	 * once, at Save. What is typed lives here only and goes when the form does.
	 */
	let { group, onsaved, onlost }: { group: KeyGroupId; onsaved: (list: ServerSettings) => void; onlost: (err: unknown) => boolean } = $props();

	// The page draws a new form for another group.
	const id = untrack(() => group);
	const robot = id === 'robot-check';
	/** A choice in place of a key: who the assistant prepares changes for. */
	const choice = id === 'assistant-actions';
	/** An amount in US dollars: what the visitors' chats may cost in a day. */
	const day = id === 'visitor-chats';
	const LABELS = { BOT_API_TURNSTILE_SITE_KEY: 'srvkeys_site_key', BOT_API_TURNSTILE_SECRET_KEY: 'srvkeys_secret_key', BOT_API_AGENT_RELEASE_WEBHOOK_SECRET: 'srvkeys_webhook_secret', BOT_ASSISTANT_API_KEY: 'srvkeys_claude_key', BOT_ASSISTANT_ACTIONS: 'srvkeys_actions_who', BOT_FILES_PROJECT: 'srvkeys_files_project', BOT_FILES_KEY: 'srvkeys_files_key', BOT_FILES_EMAIL: 'srvkeys_files_email', BOT_FILES_PASSWORD: 'srvkeys_files_password', VISITOR_CHATS_DAY_USD: 'srvkeys_day_amount' } as const;
	const SITE = 'BOT_API_TURNSTILE_SITE_KEY';
	const PROJECT = 'BOT_FILES_PROJECT';
	/** Not secret, so shown as typed. */
	const OPEN: readonly string[] = [SITE, PROJECT, 'BOT_FILES_KEY', 'BOT_FILES_EMAIL'];
	/** What the link fills in (api-v1 v1.136), to be checked before Save. */
	const linked: Record<string, string | undefined> = id === 'report-pictures' ? filesFromLink(page.url.searchParams) : {};

	let values = $state<Record<string, string>>(Object.fromEntries(KEY_GROUPS[id].map((name) => [name, linked[name] ?? ''])));
	let problems = $state<Record<string, string>>({});
	let message = $state('');
	/** The server cannot save this group now, whatever is typed. */
	let blocked = $state('');
	let sending = $state(false);
	let facts = $state.raw<KeyFacts>({ mail: null, trial: null, project: null, visitorChats: null });
	const typed = $derived(day ? parseDollars(values.VISITOR_CHATS_DAY_USD) : null);
	const chats = $derived(facts.visitorChats);
	let canMask = $state(false);
	const secret = $derived(secretInput(true, canMask));

	// Cloudflare's box: shown for the site key once typing pauses, and anew after each refusal, because its token works once.
	let boxKey = $state('');
	let boxRound = $state(0);
	let boxFailed = $state(false);
	let proof = $state('');
	function newBox() {
		proof = '';
		boxFailed = false;
		boxRound += 1;
	}
	$effect(() => {
		const typed = robot ? values[SITE].trim() : '';
		if (typed === untrack(() => boxKey)) return;
		untrack(() => (proof = ''));
		const timer = setTimeout(() => {
			const problem = keyProblem(id, typed);
			problems = problem ? { ...problems, [SITE]: t(problem) } : {};
			boxKey = problem ? '' : typed;
			newBox();
		}, 600);
		return () => clearTimeout(timer);
	});

	const prompt = new PasskeyPrompt(async () => {
		try {
			const prepared = await prepareSettings('save', id);
			facts = { mail: prepared.mail, trial: prepared.trial, project: prepared.project, visitorChats: prepared.visitorChats };
			return prepared;
		} catch (err) {
			if (onlost(err)) throw err;
			const own = err instanceof ApiError && (err.code === 'conflict' || err.code === 'unavailable') ? keysRefusal(err, id, 'prepare') : null;
			if (own) blocked = t(own);
			throw err;
		}
	});
	const busy = $derived(sending || prompt.waiting);
	const filled = $derived(KEY_GROUPS[id].every((name) => values[name].trim() !== '') && (!robot || proof !== ''));

	onMount(() => {
		canMask = supportsTextMask();
		void prompt.start();
		// The link's values are in the form now, so they leave the address bar. The router is ready a moment after the mount.
		const clean = withoutLinkValues(page.url);
		if (!clean) return;
		const timer = setTimeout(() => replaceState(clean, page.state));
		return () => clearTimeout(timer);
	});

	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (busy || !prompt.ready || !filled) return;
		message = '';
		problems = Object.fromEntries(
			KEY_GROUPS[id].flatMap((name) => {
				const problem = keyProblem(id, values[name], name);
				return problem ? [[name, t(problem)]] : [];
			})
		);
		const least = chats?.now?.least ?? 0;
		if (typed && typed < least) problems = { VISITOR_CHATS_DAY_USD: t('srvkeys_day_small', { least: dollars(least) }) };
		if (Object.keys(problems).length > 0) return;
		const credential = await prompt.ask();
		if (!credential) return;
		sending = true;
		try {
			onsaved(await saveKeys(credential, valuesToSave(id, values, boxKey), proof));
		} catch (err) {
			if (onlost(err)) return;
			const own = keysRefusal(err, id, 'save');
			message = own ? t(own) : failureMessage(err);
			if (robot) newBox();
			void prompt.start();
		} finally {
			sending = false;
		}
	}
</script>

<form class="grid max-w-prose gap-4" onsubmit={save} novalidate>
	<p class="text-sm">{t(keyText('from', id), { host: page.url.hostname })}</p>
	{#if blocked}
		<Notice tone="warning">{blocked}</Notice>
		<div class="flex flex-wrap gap-2">
			{#if day}<Button href="/server-settings#visitor-key" class="max-sm:min-h-11">{t('visitq_key')}</Button>{/if}
			<Button href="/server-settings" variant="outline" class="max-sm:min-h-11">{t('srvset_title')}</Button>
		</div>
	{:else}
		{#each KEY_GROUPS[id] as name (name)}
			{@const masked = !OPEN.includes(name) && !day}
			<div class="grid gap-1.5">
				<Label for={name}>{t(LABELS[name])}</Label>
				{#if choice}
					{@const chosen = ACTION_CHOICES.find((one) => one === values[name])}
					<Select.Root type="single" bind:value={values[name]} disabled={busy}>
						<Select.Trigger id={name} class="w-full">{chosen ? t(`srvkeys_actions_${chosen}`) : t('srvkeys_actions_pick')}</Select.Trigger>
						<Select.Content>
							{#each ACTION_CHOICES as one (one)}
								<Select.Item value={one} label={t(`srvkeys_actions_${one}`)}>{t(`srvkeys_actions_${one}`)}</Select.Item>
							{/each}
						</Select.Content>
					</Select.Root>
				{:else}
					<Input
						id={name}
						bind:value={values[name]}
						oninput={() => (problems = { ...problems, [name]: '' })}
						type={masked ? secret.type : 'text'}
						class="font-mono {masked ? secret.maskClass : ''}"
						autocomplete={masked ? secret.autocomplete : 'off'}
						inputmode={day ? 'decimal' : undefined}
						autocapitalize="none"
						spellcheck="false"
						disabled={busy}
						aria-invalid={problems[name] ? true : undefined}
						aria-describedby={problems[name] ? `${name}-problem` : undefined}
						{...PASSWORD_MANAGER_IGNORE}
					/>
				{/if}
				{#if problems[name]}<p id="{name}-problem" class="text-destructive text-sm">{problems[name]}</p>{/if}
				{#if name === PROJECT}
					{@const typed = values[PROJECT].trim()}
					{#if facts.project && typed && facts.project !== typed}
						<Notice tone="warning">{t('srvkeys_files_other', { project: facts.project })}</Notice>
					{:else}
						<p class="text-muted-foreground text-sm">{t(facts.project && typed ? 'srvkeys_files_same' : 'srvkeys_files_check')}</p>
					{/if}
				{/if}
			</div>
		{/each}
		{#if robot}
			{#if boxFailed}
				<div class="grid justify-items-start gap-2">
					<Notice tone="error">{t('srvkeys_box_failed', { host: page.url.hostname })}</Notice>
					<Button type="button" variant="outline" class="max-sm:min-h-11" onclick={newBox}>{t('srvkeys_box_again')}</Button>
				</div>
			{:else if boxKey}
				{#key boxRound}
					<HumanCheck siteKey={boxKey} action={KEYS_CHECK_ACTION} onpass={(token) => (proof = token ?? '')} onfail={() => (boxFailed = true)} />
				{/key}
			{:else}
				<p class="text-muted-foreground text-sm">{t('srvkeys_box_first')}</p>
			{/if}
		{/if}
		{#if day}
			{#if chats?.now}<p class="text-sm">{t('srvkeys_day_now', { amount: dollars(chats.now.inUse), spent: dollars(chats.now.spent) })}</p>{/if}
			{#if typed === 0}
				<p class="text-sm">{t('srvkeys_day_zero')}</p>
			{:else if typed != null}
				<p class="text-sm">{t('srvkeys_day_month', { amount: dollars(typed * 30) })}</p>
			{/if}
		{/if}
		<p class="text-muted-foreground text-sm">{t(day ? 'srvkeys_day_when' : choice ? 'srvkeys_actions_at_once' : 'srvkeys_never_shown')}</p>
		<p class="text-muted-foreground text-sm">{t(choice || day ? 'srvkeys_only_you_setting' : 'srvkeys_only_you')}</p>
		{#if id === 'support-agent'}
			{#if facts.trial != null}<p class="text-sm">{t(facts.trial ? 'srvkeys_claude_trial' : 'srvkeys_claude_open')}</p>{/if}
			<p class="text-sm">{t('srvkeys_claude_account')}</p>
			{#if facts.mail != null}<p class="text-sm">{t(facts.mail ? 'srvkeys_claude_mail' : 'srvkeys_claude_no_mail')}</p>{/if}
		{/if}
		{#if message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}
		<PasskeyNote step={prompt} busy={sending} asks={t('bstore_asks_passkey')} needs={t('srvkeys_needs')} />
		<div class="flex flex-wrap gap-2">
			<Button type="submit" class="max-sm:min-h-11" disabled={busy || !prompt.ready || !filled}>{t('common_save')}</Button>
			<Button href="/server-settings" variant="outline" class="max-sm:min-h-11">{t('common_cancel')}</Button>
		</div>
	{/if}
</form>
