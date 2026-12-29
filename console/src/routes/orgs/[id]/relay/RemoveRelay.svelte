<script lang="ts">
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { page } from '$app/state';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { t } from '$lib/i18n';
	import type { Relay } from '$lib/relay-setup';
	import { actionUrlFrom } from '$lib/url';

	let { relay, onremoved }: { relay: Relay; onremoved: () => void } = $props();
</script>

<section class="grid justify-items-start gap-2" aria-labelledby="relay-remove">
	<h3 id="relay-remove" class="text-lg font-semibold tracking-tight">{t('relay_remove')}</h3>
	<p class="text-muted-foreground text-sm">{t('relay_remove_about', { hosts: relay.hosts.map((host) => host.name).join(t('who_ssh_comma')) })}</p>
	<ConfirmAction
		id="remove-relay"
		action={actionUrlFrom(page.url, 'removeRelay')}
		label={t('relay_remove')}
		confirmLabel={t('relay_remove')}
		message={t('relay_remove_confirm')}
		icon={Trash2}
		destructive
		passkeyNeeds={t('relay_needs_passkey')}
		onSuccess={onremoved}
	/>
</section>
