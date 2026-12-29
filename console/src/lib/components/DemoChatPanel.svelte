<script lang="ts">
	import { ChatPanel } from '@more-than-code/product-kit-web/chat';
	import { demoChat } from '$lib/demo-chat.svelte';
	import { DEMO_CHAT_MAX_LENGTH, DEMO_STARTERS, demoProblemKey, demoToolKey } from '$lib/demo-chat-session';
	import { demoSeat } from '$lib/demo-seat.svelte';
	import { t } from '$lib/i18n';
	import { SIGNUP_URL, SITE_URL } from '$lib/site-url';

	/** The demo's assistant beside the page. The chat is the kit's; the words are the demo page's. */
</script>

{#if demoChat.session}
	<!-- "Clear" and not "New chat": the visit has one conversation, which the assistant goes on remembering. -->
	<ChatPanel
		bind:open={demoChat.open}
		session={demoChat.session}
		title={t('assist_name')}
		newLabel={t('demo_chat_clear')}
		placeholder={t('demo_chat_placeholder')}
		notice={demoChat.session.keep === 'off' ? `${t('demo_chat_notice')} ${t('demo_chat_notice_deleted')}` : t('demo_chat_notice')}
		keepLate={t('demo_chat_keep_late')}
		intro={t('demo_chat_intro')}
		starters={DEMO_STARTERS.map((key) => t(key))}
		maxLength={DEMO_CHAT_MAX_LENGTH}
		dictation
		toolLabel={(tool) => {
			const key = demoToolKey(tool);
			return key && t(key);
		}}
		links={[SITE_URL, SIGNUP_URL, demoSeat.view?.address ?? SITE_URL]}
		problemText={(problem) => {
			const key = demoProblemKey(problem);
			return key && t(key);
		}}
	/>
{/if}
