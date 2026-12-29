<script lang="ts">
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { ChatsPage } from '@more-than-code/product-kit-web/help-page';
	import { accountTrail } from '$lib/account-trail';
	import { assistant } from '$lib/assistant.svelte';
	import { deleteChat, listChats, type PastChat } from '$lib/assistant-chats';
	import { formatWhen } from '$lib/format';
	import { HELP_PAGE } from '$lib/help';
	import { t } from '$lib/i18n';
	import { timeZoneSource } from '$lib/time-zone';

	// The person's own chats with the assistant (spec-support-agent, D17). The page is the kit's.
	const zone = timeZoneSource();

	let chats = $state.raw<PastChat[] | null>(null);
	let failed = $state(false);

	async function load() {
		try {
			chats = await listChats();
			failed = false;
		} catch {
			failed = true;
		}
	}

	$effect(() => {
		void assistant.changes;
		void load();
	});

	async function remove(chat: PastChat) {
		if (!(await deleteChat(chat.id))) throw new Error('not deleted');
		assistant.forget(chat.id);
		chats = chats?.filter((one) => one.id !== chat.id) ?? null;
	}
</script>

<svelte:head>
	<title>{t('assist_chats')} · Deploybot</title>
</svelte:head>

{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('help_title'), href: HELP_PAGE }, { label: t('assist_chats') })} />{/snippet}
<ChatsPage
	title={t('assist_chats')}
	subtitle={t('assist_chats_about')}
	{before}
	{chats}
	{failed}
	formatDate={(iso) => formatWhen(iso, zone?.current)}
	onretry={load}
	onopen={(chat) => assistant.resume(chat.id)}
	ondelete={remove}
/>
