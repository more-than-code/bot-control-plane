<script lang="ts">
	import MessageCircle from '@lucide/svelte/icons/message-circle';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { assistant } from '$lib/assistant.svelte';
	import { deleteChat, listChats, type PastChat } from '$lib/assistant-chats';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { openHelp } from '$lib/help';
	import { t } from '$lib/i18n';

	/** On Help and feedback: the way to the support agent, and the person's own chats with it (spec-support-agent, D12 and D17). */
	let chats = $state.raw<PastChat[] | null>(null);
	let failed = $state(false);
	let openFailed = $state(false);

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

	async function open(chat: PastChat) {
		openFailed = false;
		try {
			await assistant.resume(chat.id);
		} catch {
			openFailed = true;
		}
	}

	let deleting = $state.raw<PastChat | null>(null);
	let asking = $state(false);
	let deleteFailed = $state(false);

	function askDelete(chat: PastChat) {
		deleting = chat;
		deleteFailed = false;
		asking = true;
	}

	async function remove() {
		if (!deleting) return;
		deleteFailed = !(await deleteChat(deleting.id));
		if (deleteFailed) return;
		asking = false;
		assistant.forget(deleting.id);
		await load();
	}
</script>

<section class="mb-8 grid max-w-prose gap-3" aria-labelledby="my-chats">
	<div class="grid justify-items-start gap-2">
		<Button onclick={() => void openHelp()}><MessageCircle aria-hidden="true" />{t('assist_ask')}</Button>
		<p class="text-muted-foreground text-sm">{t('assist_ask_about')}</p>
	</div>
	<h2 id="my-chats" class="mt-2 text-base font-medium">{t('assist_chats')}</h2>
	<p class="text-muted-foreground text-sm">{t('assist_chats_about')}</p>
	{#if openFailed}<Notice tone="error" text={t('assist_chat_open_failed')} />{/if}
	{#if failed}
		<Notice tone="error">
			{t('assist_chats_failed')}
			<Button variant="outline" size="sm" class="ml-2" onclick={() => void load()}>{t('help_retry')}</Button>
		</Notice>
	{:else if !chats}
		<p class="text-muted-foreground text-sm">{t('assist_chats_loading')}</p>
	{:else if chats.length === 0}
		<p class="text-muted-foreground text-sm">{t('assist_chats_empty')}</p>
	{:else}
		<ul class="divide-border divide-y rounded-lg border">
			{#each chats as chat (chat.id)}
				<li class="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2">
					<div class="min-w-48 flex-1">
						<p class="line-clamp-2 text-sm wrap-anywhere">{chat.title}</p>
						<p class="text-muted-foreground text-xs"><LocalTime iso={chat.updatedAt} /></p>
					</div>
					<div class="flex gap-2">
						<Button variant="outline" size="sm" onclick={() => void open(chat)}>{t('assist_chat_open')}</Button>
						<Button variant="outline" size="sm" onclick={() => askDelete(chat)}>{t('help_delete')}</Button>
					</div>
				</li>
			{/each}
		</ul>
	{/if}
</section>

<Confirm
	bind:open={asking}
	title={t('help_delete_title', { title: deleting?.title ?? '' })}
	message={t('assist_chat_delete_message')}
	confirmLabel={t('help_delete')}
	cancelLabel={t('common_cancel')}
	onconfirm={remove}
>
	{#snippet details()}
		{#if deleteFailed}<Notice tone="error" text={t('assist_chat_delete_failed')} />{/if}
	{/snippet}
</Confirm>
