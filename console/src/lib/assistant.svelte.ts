/**
 * The support agent's panel (docs/spec-support-agent.md, D12): one for the whole console, so a chat goes on from page to
 * page. The root layout shows it; `openHelp` in `$lib/help` opens it. Its code is loaded the first time it opens.
 */
import type { ChatActions, ChatMessage, ChatSession } from '@more-than-code/product-kit-web/chat';
import type { ReportStatus } from '@more-than-code/product-kit-web/report-card';
import type { Component } from 'svelte';
import { SvelteMap } from 'svelte/reactivity';
import { readChat, turnOf } from './assistant-chats';
import { reportPages } from './reports';
import { randomUuid } from './uuid';

export type HelpTopic = 'project' | 'host' | 'deploy';
/** One proposed report: the id it is sent under, and how far it got. */
export type ReportCardState = { id: string; status: ReportStatus | 'dropped' };

/** The proposals of a stored chat that the person has sent: a turn's first one went under the turn's id. */
async function sentReports(messages: ChatMessage[]): Promise<Map<string, string>> {
	const proposed = new Map<string, string>();
	for (const message of messages) {
		const part = message.parts.find((one) => one.type === 'tool-propose_report');
		if (part && 'toolCallId' in part) proposed.set(part.toolCallId, turnOf(message));
	}
	if (proposed.size === 0) return proposed;
	try {
		const { reports } = await reportPages(fetch)();
		const ids = new Set(reports.map((report) => String(report.id)));
		return new Map([...proposed].filter(([, id]) => ids.has(id)));
	} catch {
		// Reports are off or not readable: the card stays a draft, and sending it again files nothing twice.
		return new Map();
	}
}

class Assistant {
	#account: string | null = $state(null);
	open = $state(false);
	/** Null until it opens the first time. */
	Panel = $state.raw<Component | null>(null);
	session = $state.raw<ChatSession | null>(null);
	/** The changes prepared in this chat, beside its session. */
	actions = $state.raw<ChatActions | null>(null);
	/** The assistant may prepare changes for this account (api-v1 v1.124). */
	mayChange = $state(false);
	/** From the root layout: a page's own `projects` replaces the layout's in `page.data`. */
	hasProjects = $state(true);
	chatId = $state('');
	topic = $state<HelpTopic>();
	/** By the call that proposed it, so a card keeps its state while the panel is closed. */
	readonly reports = new SvelteMap<string, ReportCardState>();
	/** Goes up when a list of chats is out of date. */
	changes = $state(0);

	get available(): boolean {
		return this.#account !== null;
	}

	/** Null: signed out, or the server has no agent for this account. The next person must not find the last one's chat. */
	forAccount(account: string | null, mayChange = false, hasProjects = true): void {
		this.hasProjects = hasProjects;
		this.mayChange = account !== null && mayChange;
		if (account === this.#account) return;
		this.#drop();
		this.#account = account;
	}

	#drop(): void {
		this.session?.stop();
		this.session = null;
		this.actions = null;
		this.open = false;
		this.chatId = '';
		this.reports.clear();
	}

	async #start(id: string, messages: ChatMessage[]): Promise<void> {
		const account = this.#account;
		const [{ startSession }, { startActions }, { default: Panel }] = await Promise.all([import('./assistant-session'), import('./assistant-actions'), import('$lib/components/AssistantPanel.svelte')]);
		if (account === null || account !== this.#account) return;
		const next = startSession(id, messages, () => (this.changes += 1));
		if (this.session) {
			this.session.stop();
			next.draft = this.session.draft;
		}
		this.reports.clear();
		this.Panel = Panel as Component;
		this.session = next;
		this.actions = startActions(next, id, () => this.session === next);
		this.chatId = id;
	}

	async show(topic?: HelpTopic): Promise<void> {
		this.topic = topic;
		if (!this.session) await this.#start(randomUuid(), []);
		this.open = this.session !== null;
	}

	/** A new chat. The one before stays in the person's list. */
	fresh(): Promise<void> {
		return this.#start(randomUuid(), []);
	}

	/** Goes on with an earlier chat; the one that is open already just comes into view. */
	async resume(id: string): Promise<void> {
		if (id !== this.chatId || !this.session) {
			const messages = await readChat(id);
			const sent = await sentReports(messages);
			await this.#start(id, messages);
			for (const [call, report] of sent) this.reports.set(call, { id: report, status: 'sent' });
		}
		this.open = this.session !== null;
	}

	/** A deleted chat must not stay on the screen. */
	forget(id: string): void {
		if (id !== this.chatId) return;
		this.#drop();
	}
}

export const assistant = new Assistant();
