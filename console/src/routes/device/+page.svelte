<script lang="ts">
	import { enhance } from '$lib/forms';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t, textParts } from '$lib/i18n';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { ApprovalEffects } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { actionUrl } from '$lib/url';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { actImpact, appEffects } from '$lib/approval-pages';
	import { visibleName } from '$lib/request-shape';
	import { appWho } from '$lib/approval-who';

	let { data, form } = $props();

	const message = $derived(form?.message || data.message);
	const statusText = (status: string) =>
		status === 'pending' || status === 'approved' || status === 'denied' || status === 'expired' ? t(`device_${status}`) : t('device_unusable');
</script>

<svelte:head>
	<title>{t('device_page')} · Deploybot</title>
</svelte:head>

<PageBody width="narrow">
	<PageHeader title={t('device_title')} />
	{#if data.device?.status === 'pending'}<div class="mb-4"><ApprovalGlance impact={actImpact('app')} who={appWho(data, data.device.client_name)} /></div>{/if}
	{#if message}
		<Notice tone="error"><MessageText text={message} /></Notice>
	{/if}

	{#if data.device}
		{#if data.device.status !== 'pending'}
			<p class="wrap-anywhere">
				{#each textParts('device_acts') as part, index (index)}{#if part.name}<strong>{visibleName(data.device.client_name)}</strong>{:else}{part.text}{/if}{/each}
			</p>
		{/if}
		<p class="text-muted-foreground text-sm">{#each textParts('device_code_expires') as part, index (index)}{#if part.name === 'code'}<span class="text-foreground font-mono">{data.device.user_code}</span>{:else if part.name}<LocalTime iso={data.device.expires_at} />{:else}{part.text}{/if}{/each}</p>
		<p class="text-muted-foreground mb-4 text-sm">{statusText(data.device.status)}</p>
		{#if data.device.status === 'pending'}
			<ApprovalEffects class="mb-6" title={t('appr_does')} effects={appEffects(data.device.client_name)} />
			<div class="flex flex-wrap gap-2">
				<form method="POST" action={actionUrl('approve', { code: data.code || undefined })} use:enhance>
					<Input type="hidden" name="code" value={data.code} />
					<Button type="submit">{t('appr_app_button')}</Button>
				</form>
				<form method="POST" action={actionUrl('deny', { code: data.code || undefined })} use:enhance>
					<Input type="hidden" name="code" value={data.code} />
					<Button type="submit" variant="destructive">{t('device_deny')}</Button>
				</form>
			</div>
		{/if}
	{:else}
		<Card.Root>
			<Card.Content>
				<form method="GET" class="grid gap-3">
					<Label class="grid gap-1.5" for="device-code">
						{t('device_code')}
						<Input
							id="device-code"
							class="font-mono"
							name="code"
							value={data.code}
							autocomplete="off"
							autocapitalize="off"
							spellcheck="false"
							required
						/>
					</Label>
					<div>
						<Button type="submit">{t('device_continue')}</Button>
					</div>
				</form>
			</Card.Content>
		</Card.Root>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
