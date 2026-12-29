<script lang="ts">
	import { beforeNavigate } from '$app/navigation';
	import { onMount } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ServerSettings } from '@more-than-code/product-kit-web/server-settings';
	import { ApiError, failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import { formatWhen } from '$lib/format';
	import { t } from '$lib/i18n';
	import { dollars, loadSection, prepareLimits, saveLimits, type LimitChange, type SectionId, type OpenSection } from '$lib/owner-settings';
	import { askPasskey, challengeFresh, type Prepared } from '$lib/passkey';
	import { limitGroups, limitWords } from '$lib/limit-words';
	import { settingsVisit } from '$lib/settings-visit.svelte';
	import OpenSettings from './OpenSettings.svelte';

	/** The limits of one part of the server, and what was spent of them. They show without the passkey; Save asks for it. */
	let { id }: { id: SectionId } = $props();

	const visit = settingsVisit();
	/** What the page read itself, when it was not opened from the list. */
	let open = $state.raw<OpenSection | null>(null);
	let failed = $state('');
	const list = $derived(visit.list);
	const section = $derived(list ? list.sections.find((one) => one.id === id) : open?.section);
	const chats = $derived(id === 'visitor-chats' ? (list ?? open)?.visitorChats : null);

	/** What was spent, and what stands in the way. */
	const lines = $derived.by(() => {
		if (section?.spent != null && section.resetsAt) return [t('srvsec_spent_until', { spent: dollars(section.spent), when: formatWhen(section.resetsAt) })];
		if (!chats) return [];
		if (chats.now) return [t('srvkeys_day_spent', { spent: dollars(chats.now.spent), when: formatWhen(chats.now.resetsAt) })];
		return [t(chats.key ? 'srvkeys_day_silent' : 'srvkeys_day_no_key')];
	});

	async function read() {
		failed = '';
		try {
			open = await loadSection(id);
		} catch (err) {
			if (visit.lost(err)) return;
			if (err instanceof ApiError && err.code === 'conflict') visit.needsPasskey = true;
			else failed = failureMessage(err);
		}
	}

	onMount(() => {
		visit.stop();
		if (!visit.list) void read();
	});

	/** After a refusal for an old value: the values now, without a passkey. */
	async function reload() {
		const now = await loadSection(id);
		if (list) visit.list = { ...list, sections: list.sections.map((one) => (one.id === id ? now.section : one)), visitorChats: now.visitorChats ?? list.visitorChats };
		else open = now;
	}

	let dirty = $state(false);
	/** At Save: that it asks for the passkey, or why nothing was saved. */
	let note = $state('');
	/** A prompt for the same changes, for the next tap: Safari may refuse one that waited for the API. */
	let ready: { changes: string; prompt: Prepared<PublicKeyCredentialRequestOptions> } | null = null;

	async function save(changes: LimitChange[]): Promise<boolean> {
		note = '';
		const asked = JSON.stringify(changes);
		try {
			const prompt = ready?.changes === asked && challengeFresh(ready.prompt) ? ready.prompt : await prepareLimits(id, changes);
			ready = null;
			const answer = await askPasskey(prompt);
			if (!answer.ok) {
				note = answer.message;
				void prepareLimits(id, changes).then((prompt) => (ready = { changes: asked, prompt }), () => {});
				return false;
			}
			visit.changed(await saveLimits(answer.credential, id, changes), '');
			return true;
		} catch (err) {
			if (visit.lost(err)) return false;
			// The kit words these two, at the fields.
			if (err instanceof ApiError && (err.code === 'invalid_settings' || err.code === 'settings_changed')) throw err;
			note = err instanceof ApiError && err.code === 'forbidden' ? t('srvset_refused') : failureMessage(err);
			return false;
		}
	}

	// Leaving with changes: the browser asks before a page goes, and a link is stopped once, with a word at Save.
	let warned = false;
	$effect(() => {
		if (!dirty) warned = false;
	});
	beforeNavigate((navigation) => {
		if (!dirty || warned) return;
		navigation.cancel();
		if (navigation.type === 'leave') return;
		warned = true;
		note = t('srvlimits_leave');
	});
</script>

<div class="grid max-w-3xl grid-cols-[minmax(0,1fr)] gap-6">
	{#if section}
		{#if lines.length > 0}<div class="grid max-w-prose gap-1 text-sm">{#each lines as line (line)}<p>{line}</p>{/each}</div>{/if}
		{#if chats && !chats.key}<div><Button href="/server-settings#visitor-key" variant="outline" class="max-sm:min-h-11">{t('visitq_key')}</Button></div>{/if}
		<ServerSettings settings={section.limits} words={limitWords()} groups={limitGroups()} onsave={save} onreload={reload} note={note || t('srvlimits_passkey')} bind:dirty />
	{:else if failed}
		<Notice tone="error"><MessageText text={failed} /></Notice>
		<div><Button type="button" variant="outline" class="max-sm:min-h-11" onclick={read}>{t('help_retry')}</Button></div>
	{:else if visit.needsPasskey}
		<OpenSettings {visit} says={t('srvset_asks')} />
	{:else}
		<p class="text-muted-foreground text-sm" role="status">{t('snippet_loading')}</p>
	{/if}
</div>
