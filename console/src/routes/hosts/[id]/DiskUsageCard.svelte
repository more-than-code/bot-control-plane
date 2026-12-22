<script lang="ts">
	import { enhance } from '$lib/forms';
	import { page } from '$app/state';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import type { HostDisk } from '$lib/api-types';
	import {
		dockerSums,
		dockerTotalRows,
		mountsByUse,
		type DockerUsage,
		type DockerUsageContainer,
		type DockerUsageImage,
		type DockerUsageVolume
	} from '$lib/disk-usage';
	import { formatDecimalBytes, formatPercent } from '$lib/format';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import * as Tooltip from '@more-than-code/product-kit-web/tooltip';

	/** What fills the host's disk (api-v1 v1.59): mount sizes for everyone, Docker usage for org owners and admins. */
	let {
		disks = [],
		canCheck = false,
		hostStatus = 'online',
		revoked = false,
		usage = null,
		message = null
	}: {
		disks?: HostDisk[];
		/** Org owner or admin of the host's org: the Check Docker usage button. The API decides. */
		canCheck?: boolean;
		/** The host's status: the button is disabled, with a tooltip, unless it is online. */
		hostStatus?: string;
		/** A revoked host gets no button. */
		revoked?: boolean;
		usage?: DockerUsage | null;
		message?: string | null;
	} = $props();

	let checking = $state(false);
	const offline = $derived(hostStatus !== 'online');
	const offlineNote = 'This host is offline; Docker usage needs it online.';

	const mounts = $derived(mountsByUse(disks));
	const totals = $derived(usage ? dockerTotalRows(usage) : []);
	const sums = $derived(usage ? dockerSums(usage) : null);

	type TotalRow = (typeof totals)[number];
	const mountColumns: Column<HostDisk>[] = [
		{ key: 'path', label: 'Mount' },
		{ key: 'used', label: 'Used', numeric: true },
		{ key: 'total', label: 'Size', numeric: true },
		{ key: 'used_percent', label: '%', numeric: true },
		{ key: 'at', label: 'As of' }
	];
	const totalColumns: Column<TotalRow>[] = [
		{ key: 'label', label: 'Type' },
		{ key: 'count', label: 'Count', numeric: true },
		{ key: 'size', label: 'Size', numeric: true },
		{ key: 'reclaimable', label: 'Reclaimable', numeric: true }
	];
	const imageColumns: Column<DockerUsageImage>[] = [
		{ key: 'ref', label: 'Image' },
		{ key: 'size', label: 'Size', numeric: true },
		{ key: 'containers', label: 'Containers', numeric: true }
	];
	const volumeColumns: Column<DockerUsageVolume>[] = [
		{ key: 'name', label: 'Volume' },
		{ key: 'size', label: 'Size', numeric: true },
		{ key: 'in_use', label: 'In use' }
	];
	const containerColumns: Column<DockerUsageContainer>[] = [
		{ key: 'name', label: 'Container' },
		{ key: 'state', label: 'State' },
		{ key: 'size', label: 'Size', numeric: true }
	];
	const tables = {
		mounts: tableUrl('disk-usage-mounts'),
		totals: tableUrl('docker-usage-totals'),
		images: tableUrl('docker-usage-images'),
		volumes: tableUrl('docker-usage-volumes'),
		containers: tableUrl('docker-usage-containers')
	};
</script>

<!-- A long name is cut to one line, whole in its tooltip. -->
{#snippet cut(text: string, extra?: string)}
	<span class="block truncate font-mono sm:max-w-64" title={text}>{text}{#if extra}{' '}<span class="text-muted-foreground">{extra}</span>{/if}</span>
{/snippet}

<Card.Root class="mb-4" data-disk-usage>
	<Card.Header class="max-sm:has-data-[slot=card-action]:grid-cols-1">
		<Card.Title>Disk usage</Card.Title>
		<Card.Description>Each mount's newest sample from the last 24 hours.</Card.Description>
		{#if canCheck && !revoked}
			<!-- Above the mounts it acts on; on a phone it is a row of its own under the title. -->
			<Card.Action class="max-sm:col-start-1 max-sm:row-span-1 max-sm:row-start-3 max-sm:justify-self-start">
				{#if offline}
					<Tooltip.Provider>
						<Tooltip.Root>
							<Tooltip.Trigger>
								{#snippet child({ props })}
									<!-- aria-disabled, not disabled: it stays focusable, so the tooltip shows on keyboard focus too. -->
									<Button
										{...props}
										type="button"
										variant="outline"
										class="w-max opacity-50"
										aria-disabled="true"
										aria-describedby="docker-usage-offline"
										data-docker-offline>Check Docker usage</Button
									>
								{/snippet}
							</Tooltip.Trigger>
							<Tooltip.Content>{offlineNote}</Tooltip.Content>
						</Tooltip.Root>
					</Tooltip.Provider>
					<span id="docker-usage-offline" class="sr-only">{offlineNote}</span>
				{:else}
					<form
						method="POST"
						action={actionUrlFrom(page.url, 'dockerUsage')}
						use:enhance={() => {
							checking = true;
							return async ({ update }) => {
								await update();
								checking = false;
							};
						}}
					>
						<Button type="submit" variant="outline" disabled={checking}>{checking ? 'Checking Docker usage…' : 'Check Docker usage'}</Button>
					</form>
				{/if}
			</Card.Action>
		{/if}
	</Card.Header>
	<Card.Content class="grid min-w-0 gap-3">
		<DataTable
			rows={mounts}
			columns={mountColumns}
			label="Mounts"
			empty="No disk data"
			rowKey={(disk) => disk.path}
			pageSize={25}
			bind:page={() => tables.mounts.page, (next) => (tables.mounts.page = next)}
		>
			{#snippet cell(disk, column)}
				{#if column.key === 'path'}{@render cut(disk.path)}
				{:else if column.key === 'used'}{formatDecimalBytes(disk.used)}
				{:else if column.key === 'total'}{formatDecimalBytes(disk.total)}
				{:else if column.key === 'used_percent'}{formatPercent(disk.used_percent)}
				{:else}<LocalTime iso={disk.at ?? null} />{/if}
			{/snippet}
		</DataTable>

		{#if message}
			<Notice tone="error">{message}</Notice>
		{/if}

		{#if usage && sums}
			<p class="text-sm">
				Docker uses {formatDecimalBytes(sums.size)}, of which {formatDecimalBytes(sums.reclaimable)} can be reclaimed. Checked <LocalTime iso={usage.at} />.
			</p>
			<DataTable
				rows={totals}
				columns={totalColumns}
				label="Docker totals"
				empty="No Docker data."
				rowKey={(t) => t.key}
				pageSize={25}
				bind:page={() => tables.totals.page, (next) => (tables.totals.page = next)}
			>
				{#snippet cell(t, column)}
					{#if column.key === 'label'}{t.label}
					{:else if column.key === 'count'}<span class="font-mono">{t.count}</span>
					{:else if column.key === 'size'}{formatDecimalBytes(t.size)}
					{:else}{formatDecimalBytes(t.reclaimable)}{/if}
				{/snippet}
			</DataTable>
			<DataTable
				rows={usage.images}
				columns={imageColumns}
				label="Largest images"
				empty="No images."
				rowKey={(im) => `${im.ref} ${im.id}`}
				pageSize={25}
				bind:page={() => tables.images.page, (next) => (tables.images.page = next)}
			>
				{#snippet cell(im, column)}
					{#if column.key === 'ref'}{@render cut(im.ref, im.id)}
					{:else if column.key === 'size'}{formatDecimalBytes(im.size)}
					{:else}<span class="font-mono">{im.containers}</span>{/if}
				{/snippet}
			</DataTable>
			<DataTable
				rows={usage.volumes}
				columns={volumeColumns}
				label="Largest volumes"
				empty="No volumes."
				rowKey={(v) => v.name}
				pageSize={25}
				bind:page={() => tables.volumes.page, (next) => (tables.volumes.page = next)}
			>
				{#snippet cell(v, column)}
					{#if column.key === 'name'}{@render cut(v.name)}
					{:else if column.key === 'size'}{formatDecimalBytes(v.size)}
					{:else}{v.in_use ? 'yes' : 'no'}{/if}
				{/snippet}
			</DataTable>
			<DataTable
				rows={usage.containers}
				columns={containerColumns}
				label="Largest containers"
				empty="No containers."
				rowKey={(c) => c.name}
				pageSize={25}
				bind:page={() => tables.containers.page, (next) => (tables.containers.page = next)}
			>
				{#snippet cell(c, column)}
					{#if column.key === 'name'}{@render cut(c.name)}
					{:else if column.key === 'state'}{c.state}
					{:else}{formatDecimalBytes(c.size)}{/if}
				{/snippet}
			</DataTable>
			<p class="text-muted-foreground text-sm" data-reclaim-note>
				Reclaim on the host with <code>docker image prune</code>, <code>docker builder prune</code> and <code>docker container prune</code>.
				Check a volume before removing it: it may hold data.
			</p>
		{/if}
	</Card.Content>
</Card.Root>
