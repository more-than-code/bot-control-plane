<script lang="ts">
	import { untrack } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import * as Select from '@more-than-code/product-kit-web/select';
	import MessageText from '$lib/components/MessageText.svelte';
	import { failureMessage } from '$lib/api';
	import { formatDay } from '$lib/format';
	import { t } from '$lib/i18n';
	import { deleteChat, searchChats, VISITOR_CHATS, type ChatFilter, type KeptChat } from '$lib/visitor-questions';

	// The chats of the last 30 days, as plain text and without links: strangers wrote them.
	let { first, ondeleted }: { first: { chats: KeptChat[]; next: string }; ondeleted: () => void } = $props();

	let filter = $state<ChatFilter>({ chat: '', day: '', words: '' });
	/** What the shown list was asked for; "Show more" goes on with it, not with what is being typed. */
	let shown = $state.raw<ChatFilter>({ chat: '', day: '', words: '' });
	let chats = $state.raw(untrack(() => first.chats));
	let next = $state(untrack(() => first.next));
	let busy = $state(false);
	let error = $state('');
	let removing = $state.raw<KeptChat | null>(null);
	let confirming = $state(false);

	const day = (value: string) => formatDay(value, 'UTC');
	const filtered = $derived(shown.chat !== '' || shown.day !== '' || shown.words !== '');
	const chatLabel = (chat: ChatFilter['chat']) => t(chat === '' ? 'visitq_both' : `visitq_chat_${chat}`);

	async function step(run: () => Promise<void>) {
		if (busy) return;
		busy = true;
		error = '';
		try {
			await run();
		} catch (err) {
			error = failureMessage(err);
		} finally {
			busy = false;
		}
	}

	const search = () =>
		step(async () => {
			const asked = { ...filter };
			const answer = await searchChats(fetch, asked);
			shown = asked;
			chats = answer.chats;
			next = answer.next;
		});

	const more = () =>
		step(async () => {
			const answer = await searchChats(fetch, shown, next);
			chats = [...chats, ...answer.chats];
			next = answer.next;
		});

	const remove = () =>
		step(async () => {
			const gone = removing;
			if (!gone) return;
			try {
				await deleteChat(gone.id);
				chats = chats.filter((chat) => chat.id !== gone.id);
				ondeleted();
			} finally {
				confirming = false;
			}
		});

	function submit(event: SubmitEvent) {
		event.preventDefault();
		void search();
	}

	function clear() {
		filter = { chat: '', day: '', words: '' };
		void search();
	}
</script>

<div class="grid min-w-0 gap-4">
	{#if filtered || chats.length > 0}<form class="flex flex-wrap items-end gap-3" onsubmit={submit}>
		<div class="grid gap-1.5 max-sm:w-full">
			<Label for="visitor-chat">{t('visitq_chat')}</Label>
			<Select.Root type="single" value={filter.chat || 'both'} onValueChange={(value) => (filter.chat = VISITOR_CHATS.find((name) => name === value) ?? '')}>
				<Select.Trigger id="visitor-chat" class="w-48 max-sm:w-full"><Select.Value>{chatLabel(filter.chat)}</Select.Value></Select.Trigger>
				<Select.Content>
					<Select.Item value="both">{chatLabel('')}</Select.Item>
					{#each VISITOR_CHATS as name (name)}<Select.Item value={name}>{chatLabel(name)}</Select.Item>{/each}
				</Select.Content>
			</Select.Root>
		</div>
		<div class="grid gap-1.5 max-sm:w-full">
			<Label for="visitor-day">{t('visitq_day')}</Label>
			<Input id="visitor-day" type="date" class="w-40 max-sm:h-11 max-sm:w-full" bind:value={filter.day} />
		</div>
		<div class="grid gap-1.5 max-sm:w-full">
			<Label for="visitor-words">{t('visitq_words')}</Label>
			<Input id="visitor-words" class="w-56 max-sm:h-11 max-sm:w-full" maxlength={200} autocomplete="off" bind:value={filter.words} />
		</div>
		<Button type="submit" variant="outline" disabled={busy} aria-busy={busy}>{t('visitq_search')}</Button>
		{#if filtered}<Button variant="ghost" disabled={busy} onclick={clear}>{t('common_clear')}</Button>{/if}
	</form>{/if}
	{#if error}<Notice tone="error"><MessageText text={error} /></Notice>{/if}
	<div role="status" class="text-muted-foreground text-sm">
		{#if chats.length === 0 && !next}{t(filtered ? 'visitq_none_found' : 'visitq_none')}{/if}
	</div>
	{#if chats.length > 0}
		<div class="border-border divide-border divide-y rounded-lg border">
			{#each chats as chat (chat.id)}
				<details class="min-w-0 px-4">
					<summary class="cursor-pointer py-3 text-sm">
						<span class="font-medium wrap-anywhere" lang={chat.language}>{chat.turns[0]?.question.slice(0, 160)}</span>
						<span class="text-muted-foreground block text-xs">{chatLabel(chat.chat)} · {day(chat.day)} · {t('visitq_questions', { count: chat.turns.length })}</span>
					</summary>
					<div class="grid gap-4 pb-4 text-sm">
						{#each chat.turns as turn, index (index)}
							<div class="grid gap-1">
								<p class="font-medium wrap-anywhere whitespace-pre-wrap" lang={chat.language}><span class="sr-only">{t('visitq_visitor')}{' '}</span>{turn.question}</p>
								{#if turn.answer}<p class="text-muted-foreground wrap-anywhere whitespace-pre-wrap" lang={chat.language}><span class="sr-only">{t('assist_name')}{' '}</span>{turn.answer}</p>{/if}
								{#if turn.end !== 'answered'}<p class="text-muted-foreground text-xs">{t(`visitq_end_${turn.end}`)}</p>{/if}
							</div>
						{/each}
						<div>
							<Button size="sm" variant="outline" disabled={busy} onclick={() => { removing = chat; confirming = true; }}>{t('visitq_delete')}</Button>
						</div>
					</div>
				</details>
			{/each}
		</div>
	{/if}
	{#if next}<div><Button variant="outline" disabled={busy} aria-busy={busy} onclick={() => void more()}>{t('visitq_more')}</Button></div>{/if}
</div>

<Confirm
	bind:open={confirming}
	title={t('visitq_delete_title')}
	message={t('visitq_delete_message')}
	confirmLabel={t('visitq_delete')}
	cancelLabel={t('common_cancel')}
	destructive
	{busy}
	onconfirm={remove}
/>
