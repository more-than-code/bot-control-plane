<script lang="ts">
	import * as Table from '@more-than-code/product-kit-web/table';
	import { BUILT_INS, builtInName, builtInStateBadge, type BuiltInServiceRow } from '$lib/built-in';
	import { portsText, SERVICES_CELL } from '$lib/catalog-copies';
	import BuiltInActions from '$lib/components/BuiltInActions.svelte';
	import CutText from '$lib/components/CutText.svelte';
	import type { BuiltInSwitch as Off } from '$lib/api-types';
	import { t } from '$lib/i18n';
	import { copyOfText } from '$lib/service-view';
	import BuiltInOff from './BuiltInOff.svelte';
	import RuntimeBadge from './RuntimeBadge.svelte';

	/** What a built-in service is, and its state on each host of the project (docs/spec-builtin-services.md), laid out as `ServicesTable`. */
	let { row, canManage, off = null }: { row: BuiltInServiceRow; canManage: boolean; off?: Off | null } = $props();

	const name = $derived(builtInName(row.builtIn));
	const ports = $derived(portsText(BUILT_INS[row.builtIn].ports));
</script>

<div class="bg-muted/40 rounded-lg px-1 py-1" data-built-in-lines={row.builtIn}>
	<p class="text-muted-foreground px-2 pt-1 pb-2 text-sm">{t(BUILT_INS[row.builtIn].about)} {t('builtin_web_whole_host')}</p>
	{#if off?.on === false}<p class="px-2 pb-2 text-sm"><BuiltInOff {off} /></p>{/if}
	<Table.Root aria-label={t('catalog_services_of', { name })}>
		<Table.Header class="max-sm:hidden">
			<Table.Row class="border-b hover:bg-transparent">
				<Table.Head class="text-muted-foreground h-8 text-xs font-normal">{t('catalog_host')}</Table.Head>
				<Table.Head class="text-muted-foreground h-8 text-xs font-normal">{t('copy_status')}</Table.Head>
				<Table.Head class="text-muted-foreground h-8 text-xs font-normal">{t('hsvc_ports')}</Table.Head>
				<Table.Head class="text-muted-foreground h-8 text-xs font-normal">{t('builtin_image')}</Table.Head>
				<Table.Head class="h-8"><span class="sr-only">{t('common_actions')}</span></Table.Head>
			</Table.Row>
		</Table.Header>
		<Table.Body>
			{#each row.lines as line (line.host.id)}
				{@const badge = builtInStateBadge(line.state)}
				<tr class="hover:bg-muted/50 border-b last:border-b-0" data-built-in-line="{row.builtIn} {line.host.id}">
					<td class={SERVICES_CELL.host}>
						<div class="flex min-w-0 flex-wrap items-center gap-x-2">
							<span class="sr-only">{copyOfText(name)}</span>
							<a class="text-primary min-w-0 truncate underline-offset-4 hover:underline" href="/hosts/{line.host.id}?tab=services">{line.host.name}</a>
							<span class="sm:hidden"><RuntimeBadge status={badge.tone} text={badge.text} detail={line.detail} /></span>
						</div>
						<div class="text-muted-foreground font-mono text-xs sm:hidden">{ports}</div>
					</td>
					<td class={SERVICES_CELL.status}><RuntimeBadge status={badge.tone} text={badge.text} detail={line.detail} /></td>
					<td class={SERVICES_CELL.port}>{ports}</td>
					<td class={SERVICES_CELL.digest}>{#if line.image}<CutText value={line.image} class="max-w-56 font-mono text-xs" />{/if}</td>
					<td class={SERVICES_CELL.actions}>{#if canManage}<BuiltInActions {line} canStop={false} />{/if}</td>
				</tr>
			{/each}
		</Table.Body>
	</Table.Root>
</div>
