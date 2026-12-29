<script lang="ts">
	import ScrollText from '@lucide/svelte/icons/scroll-text';
	import { untrack } from 'svelte';
	import { CommandOutput, LiveOutput, OutputReader } from '@more-than-code/product-kit-web/live-output';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import * as Sheet from '@more-than-code/product-kit-web/sheet';
	import DrawerResize from '$lib/components/DrawerResize.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { formatWhen } from '$lib/format';
	import { readSessionLog } from '$lib/host-session-output';
	import { t } from '$lib/i18n';
	import { SESSION_TONE, sessionBadgeText, type SshSession } from '$lib/ssh-access';
	import { timeZoneSource } from '$lib/time-zone';

	/** What was run in a session and what it printed, for every owner and admin; an open session goes on as it runs. Only to read. */
	let { session }: { session: SshSession } = $props();

	const zones = timeZoneSource();
	const when = $derived(session.opened_at ?? session.created_at);
	let open = $state(false);
	/** How it stood at the last answer: it can end while somebody reads. */
	let standing = $state.raw(untrack(() => session.state));
	/** Reads only while the drawer is open, and from the start each time. */
	const reader = $derived(
		open
			? new OutputReader({
					read: (since, signal) => readSessionLog(fetch, untrack(() => session), since, signal, (now) => (standing = now.state))
				})
			: null
	);
</script>

<Sheet.Root bind:open>
	<RowAction label={t('ssh_log_from', { time: formatWhen(when, zones?.current) })} icon={ScrollText}>
		{#snippet trigger(props)}
			<Sheet.Trigger {...props}><ScrollText class="size-4" /></Sheet.Trigger>
		{/snippet}
	</RowAction>
	<Sheet.Content side="right" class="data-[side=right]:w-full data-[side=right]:sm:max-w-2xl">
		{#snippet after()}<DrawerResize type="logs" />{/snippet}
		<Sheet.Header class="pr-12 pb-0">
			<Sheet.Title>{t('ssh_log')}</Sheet.Title>
			<Sheet.Description class="wrap-anywhere"><LocalTime iso={when} /> · <bdi>{session.reason}</bdi></Sheet.Description>
		</Sheet.Header>
		<div class="flex min-h-0 flex-1 flex-col gap-3 px-4 pb-4">
			<p class="text-muted-foreground text-sm">{t('ssh_log_about')}</p>
			{#if reader}
				<LiveOutput title={session.host_name} level={3} {reader} class="max-h-full">
					{#snippet status()}<StatusBadge status={SESSION_TONE[standing]} text={sessionBadgeText(standing)} />{/snippet}
					<CommandOutput {reader} />
				</LiveOutput>
			{/if}
		</div>
	</Sheet.Content>
</Sheet.Root>
