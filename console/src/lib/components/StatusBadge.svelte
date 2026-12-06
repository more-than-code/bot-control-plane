<script lang="ts">
	import { Badge } from '@more-than-code/product-kit-web/badge';

	/** `text` replaces the shown word; the colour still follows `status`. */
	let { status, text: shown = null }: { status: string; text?: string | null } = $props();

	const known = [
		'online',
		'offline',
		'asleep',
		'revoked',
		'up',
		'down',
		'unknown',
		'stopped',
		'gone',
		'succeeded',
		'unchanged',
		'failed',
		'timeout',
		'rolled_back',
		'rollback_failed',
		'image_unavailable',
		'forbidden_spec',
		'conflict',
		'in_flight',
		'auto_restarted',
		'auto_rolled_back',
		'auto_gave_up',
		'auto_failed',
		'refused'
	] as const;
	const text = $derived(known.includes(status as (typeof known)[number]) ? status : 'unknown');

	/** Words for statuses whose wire value does not read well. Others show as sent. */
	const label: Record<string, string> = {
		in_flight: 'running',
		auto_restarted: 'Automatic restart',
		auto_rolled_back: 'Automatic rollback',
		auto_gave_up: 'Automatic: gave up',
		auto_failed: 'Automatic action failed'
	};

	const tone: Record<string, string> = {
		online: 'text-status-online',
		offline: 'text-status-offline',
		asleep: 'text-status-asleep',
		revoked: 'text-status-revoked',
		up: 'text-status-up',
		down: 'text-status-down',
		unknown: 'text-status-unknown',
		stopped: 'text-status-offline',
		gone: 'text-status-unknown',
		succeeded: 'text-status-up',
		unchanged: 'text-status-up',
		failed: 'text-status-down',
		timeout: 'text-status-down',
		rolled_back: 'text-status-asleep',
		rollback_failed: 'text-status-down',
		image_unavailable: 'text-status-down',
		forbidden_spec: 'text-status-revoked',
		conflict: 'text-status-offline',
		in_flight: 'text-status-asleep',
		auto_restarted: 'text-status-asleep',
		auto_rolled_back: 'text-status-asleep',
		auto_gave_up: 'text-status-down',
		auto_failed: 'text-status-down',
		refused: 'text-status-revoked'
	};
</script>

<Badge variant="outline" class={tone[text] ?? 'text-status-unknown'}>
	<span class="size-1.5 rounded-full bg-current" aria-hidden="true"></span>
	{shown ?? label[text] ?? text}
</Badge>
