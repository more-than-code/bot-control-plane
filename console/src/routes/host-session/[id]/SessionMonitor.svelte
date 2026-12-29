<script lang="ts">
	import { untrack } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { CommandOutput, LiveOutput, OutputReader } from '@more-than-code/product-kit-web/live-output';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { readSessionOutput } from '$lib/host-session-output';
	import { t } from '$lib/i18n';
	import { SESSION_TONE, sessionActive, sessionBadgeText, type SessionPage } from '$lib/ssh-access';

	/** Every command the agent sends and what it prints, as it comes. Nobody types here (spec-ssh-relay.md). */
	let { id, session, disabled, onend, onchanged }: { id: string; session: SessionPage; disabled: boolean; onend: () => void; onchanged: () => void } = $props();

	const reader = new OutputReader({
		read: (since, signal) =>
			readSessionOutput(fetch, untrack(() => id), since, signal, (now) => {
				if (now.state !== session.state) onchanged();
			})
	});
	/** Counted from the server's time at the last answer, so a clock that is off does not matter. */
	const left = $derived(session.state === 'open' && session.ends_at && reader.answeredAt != null ? Math.max(0, Date.parse(session.ends_at) - reader.answeredAt) : null);
	const clock = $derived(left == null ? '' : `${Math.floor(left / 60_000)}:${String(Math.floor(left / 1000) % 60).padStart(2, '0')}`);
</script>

<LiveOutput title={session.host_name} level={2} {reader}>
	{#snippet status()}<StatusBadge status={SESSION_TONE[session.state]} text={sessionBadgeText(session.state)} />{/snippet}
	{#snippet controls()}
		{#if clock}<span class="text-muted-foreground text-sm tabular-nums">{t('ssh_left', { time: clock })}</span>{/if}
		{#if sessionActive(session)}<Button type="button" variant="destructive" size="sm" {disabled} onclick={onend}>{t('ssh_end')}</Button>{/if}
	{/snippet}
	<CommandOutput {reader} />
</LiveOutput>
