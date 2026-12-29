<script lang="ts">
	import { beforeNavigate } from '$app/navigation';
	import { page } from '$app/state';
	import { onMount, tick } from 'svelte';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ServerSettings } from '@more-than-code/product-kit-web/server-settings';
	import { ApiError, failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import { formatWhen } from '$lib/format';
	import { t } from '$lib/i18n';
	import { dollars, FEATURE_SECTIONS, LIMIT_SECTIONS, loadSection, prepareLimits, saveLimits, sectionKeys, viewOnly, type LimitChange, type OpenSection, type SectionId } from '$lib/owner-settings';
	import { askPasskey, challengeFresh, type Prepared } from '$lib/passkey';
	import { limitGroups, limitWords } from '$lib/limit-words';
	import { settingsVisit } from '$lib/settings-visit.svelte';
	import OpenSettings from './OpenSettings.svelte';
	import SavedKeys from './SavedKeys.svelte';
	import SettingsList from './SettingsList.svelte';

	/**
	 * One section: its state, its limits, the keys saved here, and what only the server's file changes. A link to one with
	 * limits shows those without the passkey (D3 of the spec); the rest of the section comes after it.
	 */
	let { id }: { id: SectionId } = $props();

	const visit = settingsVisit();
	/** What the link shows, until the list is there. */
	let open = $state.raw<OpenSection | null>(null);
	let failed = $state('');
	const list = $derived(visit.list);
	const section = $derived(list ? list.sections.find((one) => one.id === id) : open?.section);
	const chats = $derived(id === 'visitor-chats' ? (list ?? open)?.visitorChats : null);
	const features = $derived(list?.features.filter((feature) => FEATURE_SECTIONS[feature.id] === id) ?? []);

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
		if (visit.done) void tick().then(() => document.getElementById('keys-done')?.focus());
		// The key for the demo server is one of the things behind the passkey.
		else if (LIMIT_SECTIONS.includes(id) && page.url.hash !== '#visitor-key') {
			visit.stop();
			if (!visit.list) void read();
		} else visit.start();
		return () => (visit.done = '');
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

	/** A key made or removed changes what the limit's row says; its limit is read again. */
	async function visitorKey(on: boolean) {
		if (list?.visitorChats) visit.list = { ...list, visitorChats: { ...list.visitorChats, key: on, now: on ? list.visitorChats.now : null } };
		await reload().catch(() => {});
	}
</script>

<div class="grid max-w-3xl grid-cols-[minmax(0,1fr)] gap-6">
	{#if visit.done}<div id="keys-done" tabindex="-1" class="outline-none"><Notice tone="success">{visit.done}</Notice></div>{/if}
	{#if features.length > 0}
		<ul class="flex flex-wrap gap-x-6 gap-y-2 text-sm">
			{#each features as feature (feature.id)}
				<li class="flex items-center gap-2">{t(`srvset_feature_${feature.id}`)} <Badge variant="outline" tone={feature.on ? 'success' : 'neutral'}>{t(feature.on ? 'common_on' : 'common_off')}</Badge></li>
			{/each}
		</ul>
	{/if}
	{#if section && lines.length > 0}<div class="grid max-w-prose gap-1 text-sm">{#each lines as line (line)}<p>{line}</p>{/each}</div>{/if}
	{#if section && section.limits.length > 0}
		<ServerSettings settings={section.limits} words={limitWords()} groups={limitGroups()} onsave={save} onreload={reload} note={note || t('srvlimits_passkey')} bind:dirty />
	{/if}
	{#if list}
		{#if sectionKeys(list, id).length > 0 || chats}
			<SavedKeys {list} section={id} onlost={visit.lost} oncleared={(next, group) => visit.changed(next, t(group === 'assistant-actions' ? 'srvkeys_actions_cleared_now' : 'srvkeys_cleared_now'))} onvisitorkey={visitorKey} />
		{/if}
		{#if viewOnly(list, id).length > 0}<SettingsList rows={viewOnly(list, id)} />{/if}
	{:else if failed}
		<Notice tone="error"><MessageText text={failed} /></Notice>
		<div><Button type="button" variant="outline" class="max-sm:min-h-11" onclick={read}>{t('help_retry')}</Button></div>
	{:else if open}
		<OpenSettings {visit} says={t('srvsec_more')} />
	{:else if visit.needsPasskey || visit.unsupported || !LIMIT_SECTIONS.includes(id) || visit.busy || visit.message}
		<OpenSettings {visit} says={t('srvset_asks')} />
	{:else}
		<p class="text-muted-foreground text-sm" role="status">{t('snippet_loading')}</p>
	{/if}
</div>
