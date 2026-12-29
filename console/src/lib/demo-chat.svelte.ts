import type { ChatSession } from '@more-than-code/product-kit-web/chat';
import type { Component } from 'svelte';
import { demoSeat } from './demo-seat.svelte';

/**
 * The assistant of the public demo in its console (docs/spec-public-demo.md, Part C): the demo page's own chat, never the
 * signed-in one (`$lib/assistant.svelte`). The server keeps the conversation with the visit, for both pages. Its code loads the first time it opens.
 */
class DemoChat {
	open = $state(false);
	/** Null until it opens the first time. */
	Panel = $state.raw<Component | null>(null);
	session = $state.raw<ChatSession | null>(null);

	async toggle(): Promise<void> {
		if (this.open) {
			this.open = false;
			return;
		}
		if (!this.session) {
			const [{ startDemoChat }, { default: Panel }] = await Promise.all([import('./demo-chat-session'), import('$lib/components/DemoChatPanel.svelte')]);
			this.Panel = Panel;
			// The answer may have changed the app; the strip follows both and reads the page again.
			if (!this.session) {
				this.session = startDemoChat(() => void demoSeat.read());
				// What was said so far, on the demo page too, and whether the chat is kept: known before the panel shows.
				await this.session.load();
			}
		}
		this.open = true;
	}
}

export const demoChat = new DemoChat();
