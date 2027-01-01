<script lang="ts">
	import { goto, invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import * as Select from '@more-than-code/product-kit-web/select';
	import { Switch } from '@more-than-code/product-kit-web/switch';
	import { untrack } from 'svelte';
	import { apiCall, failureMessage } from '$lib/api';
	import type { Project } from '$lib/api-types';
	import MessageText from '$lib/components/MessageText.svelte';
	import { formatWhen } from '$lib/format';
	import { t } from '$lib/i18n';
	import {
		hourText,
		LOG_DAYS,
		LOG_LINK_KEYS,
		logDays,
		logFailure,
		logLimitDraft,
		logLimitFromUrl,
		logLimitText,
		type LogLimitState,
		type LogLimitView
	} from '$lib/log-limit';
	import { toastLogLimitSaved } from '$lib/success-toast';
	import { browserTimeZone, timeZoneSource } from '$lib/time-zone';

	/**
	 * Settings, "Delete old logs" (api-v1 v1.153): the days, the hour in which an app may pause, and since when each host
	 * keeps the limit. An MCP link fills in a change; nothing is saved until the person taps Save.
	 */
	let { project, view }: { project: Project; view: LogLimitView | null } = $props();

	const HOURS = Array.from({ length: 24 }, (_, hour) => ({ value: String(hour), label: hourText(hour) }));
	const zones = timeZoneSource();
	const limit = $derived(view?.log_limit ?? null);
	const linked = $derived(logLimitFromUrl(page.url.searchParams, limit));
	const shown = $derived(linked.draft ?? logLimitDraft(limit));
	const shownKey = $derived(JSON.stringify(shown));

	// Follows the shown values only when they change, so a Refresh keeps what was typed.
	let draft = $state(untrack(() => ({ ...shown })));
	let followed = untrack(() => shownKey);
	$effect(() => {
		if (shownKey === followed) return;
		followed = shownKey;
		draft = { ...shown };
	});

	// The hour is in the zone of whoever set it; another person's Save keeps that zone unless they pick another hour.
	const zone = $derived(limit && draft.hour === String(limit.hour) ? limit.tz : (zones?.current ?? browserTimeZone() ?? 'UTC'));
	const next = $derived(draft.on ? { days: logDays(draft.days), hour: Number(draft.hour) } : null);
	const changed = $derived(draft.on !== (limit != null) || (limit != null && next != null && (next.days !== limit.days || next.hour !== limit.hour)));
	const proposal = $derived(linked.draft ? (linked.draft.on ? { days: Number(linked.draft.days), hour: Number(linked.draft.hour) } : null) : undefined);

	let saving = $state(false);
	let error = $state('');
	let badDays = $state(false);

	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (saving) return;
		error = '';
		badDays = draft.on && next?.days == null;
		if (badDays) {
			document.getElementById('log-limit-days')?.focus();
			return;
		}
		saving = true;
		const on = draft.on;
		try {
			await apiCall(fetch, `/v1/projects/${project.id}/log-limit`, { method: 'PUT', body: on ? { ...next, tz: zone } : { days: null } });
			toastLogLimitSaved(on);
			const url = new URL(page.url);
			for (const key of LOG_LINK_KEYS) url.searchParams.delete(key);
			if (url.href !== page.url.href) await goto(url, { replaceState: true, keepFocus: true, noScroll: true, invalidateAll: true });
			else await invalidateAll();
		} catch (err) {
			error = failureMessage(err);
		} finally {
			saving = false;
		}
	}
</script>

{#snippet stateLine(state: LogLimitState, webServer: boolean)}
	{#if state.state === 'holds'}
		<span class="text-muted-foreground">{t('loglimit_holds', { time: formatWhen(state.since, zones?.current) })}</span>
	{:else if state.state === 'waiting'}
		<span class="text-muted-foreground">{t('loglimit_waiting', { time: formatWhen(view?.next_check ?? null, zones?.current) })}</span>
	{:else if state.state === 'upgrade'}
		<Badge variant="outline">{t('loglimit_upgrade_badge')}</Badge>
		<span class="text-muted-foreground w-full">{t('loglimit_upgrade')}</span>
	{:else if state.state === 'stale'}
		<Badge variant="outline">{t('loglimit_stale_badge')}</Badge>
		<span class="text-muted-foreground w-full">{t('loglimit_stale', { time: formatWhen(state.checked_at, zones?.current) })}</span>
	{:else}
		<Badge variant="destructive">{t('loglimit_failed_badge')}</Badge>
		<span class="w-full wrap-anywhere">{logFailure(state, webServer)}</span>
	{/if}
{/snippet}

<Card.Root id="log-limit" class="mb-4">
	<Card.Header>
		<Card.Title>{t('loglimit_title')}</Card.Title>
		<Card.Description>{t('loglimit_about')}</Card.Description>
	</Card.Header>
	<Card.Content class="grid gap-4">
		{#if !view}
			<Notice tone="error">{t('loglimit_load_failed')}</Notice>
		{:else}
			{#if proposal !== undefined && logLimitText(proposal) !== logLimitText(limit)}
				<div data-log-limit-link>
					<Notice tone="info">{t('loglimit_link', { from: logLimitText(limit), to: logLimitText(proposal) })}</Notice>
				</div>
			{/if}
			{#if linked.bad}<Notice tone="error">{t('loglimit_link_bad')}</Notice>{/if}
			<form class="grid gap-4" onsubmit={save} novalidate>
				<Label class="flex min-h-11 items-center gap-3">
					<Switch bind:checked={draft.on} />
					{t('loglimit_switch')}
				</Label>
				{#if draft.on}
					<div class="grid max-w-md gap-4 sm:grid-cols-2">
						<div class="grid content-start gap-1.5">
							<Label for="log-limit-days">{t('loglimit_days')}</Label>
							<Input
								id="log-limit-days"
								type="text"
								inputmode="numeric"
								maxlength={3}
								autocomplete="off"
								bind:value={draft.days}
								oninput={() => (badDays = false)}
								aria-invalid={badDays ? 'true' : undefined}
								aria-describedby="log-limit-days-help"
							/>
							<span id="log-limit-days-help" class="text-xs {badDays ? 'text-destructive' : 'text-muted-foreground'}" role={badDays ? 'alert' : undefined}
								>{t(badDays ? 'loglimit_bad_days' : 'loglimit_days_help', LOG_DAYS)}</span
							>
						</div>
						<div class="grid content-start gap-1.5">
							<Label for="log-limit-hour">{t('loglimit_hour')}</Label>
							<Select.Root type="single" items={HOURS} bind:value={draft.hour}>
								<Select.Trigger id="log-limit-hour" class="w-full" aria-describedby="log-limit-hour-help">
									<Select.Value />
								</Select.Trigger>
								<Select.Content>
									{#each HOURS as item (item.value)}
										<Select.Item value={item.value}>{item.label}</Select.Item>
									{/each}
								</Select.Content>
							</Select.Root>
						</div>
					</div>
					<p id="log-limit-hour-help" class="text-sm">{t('loglimit_hour_help', { zone })}</p>
				{/if}
				<p class="text-muted-foreground text-sm">{t('loglimit_deploys', { count: view.deploy_days })} {t('loglimit_not_covered')}</p>
				{#if error}<Notice tone="error"><MessageText text={error} /></Notice>{/if}
				<div>
					<Button type="submit" disabled={saving || !changed} aria-busy={saving}>{saving ? t('alert_saving') : t('common_save')}</Button>
				</div>
			</form>
			{#if limit}
				<section class="grid gap-2" aria-labelledby="log-limit-hosts">
					<h3 id="log-limit-hosts" class="text-sm font-medium">{t('loglimit_hosts')}</h3>
					{#if view.hosts.length === 0}
						<p class="text-muted-foreground text-sm">{t('loglimit_no_hosts')}</p>
					{:else}
						<ul class="grid" data-log-limit-hosts>
							{#each view.hosts as host (host.host_id)}
								<li class="grid min-w-0 gap-1 border-b py-2 text-sm last:border-b-0">
									<div class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
										<a class="text-primary min-w-0 wrap-anywhere underline-offset-4 hover:underline max-sm:flex max-sm:min-h-11 max-sm:items-center" href="/hosts/{host.host_id}">{host.name}</a>
										{@render stateLine(host, false)}
									</div>
									{#if host.web && host.state !== 'upgrade'}
										<div class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
											<span>{t('loglimit_web')}</span>
											{@render stateLine(host.web, true)}
										</div>
									{/if}
								</li>
							{/each}
						</ul>
						{#if view.hosts.some((host) => host.web)}<p class="text-muted-foreground text-sm">{t('loglimit_web_help')}</p>{/if}
					{/if}
				</section>
			{/if}
		{/if}
	</Card.Content>
</Card.Root>
