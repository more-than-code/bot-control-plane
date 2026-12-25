<script lang="ts">
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { t } from '$lib/i18n';
	import type { RestoreService } from '$lib/restore-request';

	/** The services that a restore or a final move stops, posted as `service`. */
	let { services, title, help, disabled }: { services: RestoreService[]; title: string; help: string; disabled: boolean } = $props();
	const uid = $props.id();

	// Starts with what the request suggests and what takes the connection URL. A change stays when the page loads again.
	let changed = $state<Record<string, boolean>>({});
	const ticked = $derived(services.filter((service) => changed[service.name] ?? (service.uses || service.suggested)).map((service) => service.name));
</script>

<div class="grid gap-1" role="group" aria-labelledby="{uid}-title" aria-describedby="{uid}-help">
	<h2 id="{uid}-title" class="text-sm font-medium">{title}</h2>
	<p id="{uid}-help" class="text-muted-foreground text-sm">{services.length > 0 ? help : t('restore_services_none')}</p>
	{#each services as service (service.name)}
		<Label class="flex min-h-11 min-w-0 items-center gap-2 font-normal">
			<Checkbox checked={ticked.includes(service.name)} {disabled} onCheckedChange={(on) => (changed[service.name] = on === true)} />
			<span class="min-w-0 wrap-anywhere">
				<span class="font-mono">{service.name}</span>
				<span class="text-muted-foreground"> · {service.hosts.join(t('common_list_separator'))}{service.uses ? ` · ${t('restore_uses')}` : ''}</span>
			</span>
		</Label>
	{/each}
	{#each ticked as name (name)}<Input type="hidden" name="service" value={name} />{/each}
</div>
