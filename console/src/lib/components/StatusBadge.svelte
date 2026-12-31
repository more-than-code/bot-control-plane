<script lang="ts">
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { t } from '$lib/i18n';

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
		'auto_log_limit',
		'auto_log_limit_failed',
		'refused'
	] as const;
	const text = $derived(known.find((value) => value === status) ?? 'unknown');

	const tone: Record<(typeof known)[number], string> = {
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
		auto_log_limit: 'text-status-asleep',
		auto_log_limit_failed: 'text-status-down',
		refused: 'text-status-revoked'
	};
</script>

<Badge variant="outline" class={tone[text]}>
	<span class="size-1.5 rounded-full bg-current" aria-hidden="true"></span>
	{shown ?? t(`status_${text}`)}
</Badge>
