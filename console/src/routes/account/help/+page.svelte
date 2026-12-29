<script lang="ts">
	import { afterNavigate } from '$app/navigation';
	import { tick } from 'svelte';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { HelpPage } from '@more-than-code/product-kit-web/help-page';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ReportCard, type ReportDraft, type ReportStatus } from '@more-than-code/product-kit-web/report-card';
	import { accountTrail } from '$lib/account-trail';
	import { CHATS_PAGE, HELP_PAGE, pageBefore, REPORTS_PAGE } from '$lib/help';
	import { t, textParts } from '$lib/i18n';
	import { pictureProps, ReportPictures } from '$lib/report-pictures.svelte';
	import { sendReport } from '$lib/reports';
	import { SUPPORT_EMAIL } from '$lib/site-url';
	import { randomUuid } from '$lib/uuid';

	// Help and feedback (api-v1 v1.115, docs/spec-support-agent.md, step 1; pictures v1.119, docs/spec-report-pictures.md, and their small copies v1.136, docs/spec-report-picture-copies.md). The form is the kit's; My reports has a page of its own.
	let { data } = $props();

	const EMPTY: ReportDraft = { kind: 'defect', title: '', details: '' };

	/** The page the person was on goes with the report; the API keeps only its pattern. */
	let from = HELP_PAGE;
	afterNavigate((visit) => {
		if (pageBefore(visit.from) !== HELP_PAGE) from = pageBefore(visit.from);
	});

	let form = $state.raw({ id: randomUuid(), draft: EMPTY, pictures: new ReportPictures() });
	let status = $state<ReportStatus>('draft');
	let formBox = $state<HTMLElement>();

	async function send(report: ReportDraft) {
		status = 'sending';
		const { id, pictures } = form;
		status = await sendReport(id, report, from, await pictures.toSend(!!data.reportPictures));
	}

	async function startForm() {
		form = { id: randomUuid(), draft: EMPTY, pictures: new ReportPictures() };
		status = 'draft';
		await tick();
		const field = formBox?.querySelector<HTMLElement>('[name="report-title"]');
		field?.scrollIntoView({ block: 'center' });
		field?.focus();
	}
</script>

<svelte:head>
	<title>{t('help_title')} · Deploybot</title>
</svelte:head>

{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('help_title') })} />{/snippet}
<HelpPage
	{before}
	title={t('help_title')}
	subtitle={t('help_about')}
	reports={data.reports ? { href: REPORTS_PAGE, label: t('help_mine') } : undefined}
	chats={data.assistant ? { href: CHATS_PAGE, label: t('assist_chats') } : undefined}
	form={reportForm}
/>

{#snippet reportForm()}
	{#if data.reports}
		<div bind:this={formBox}>
			{#key form.id}
				<ReportCard
					title={t('help_form')}
					level={2}
					report={form.draft}
					{status}
					kindLabel={t('help_kind')}
					defectLabel={t('help_problem')}
					requirementLabel={t('help_idea')}
					titleLabel={t('help_field_title')}
					detailsLabel={t('help_field_details')}
					hint={t('help_hint') + (data.reportPictures ? t('help_hint_copies') : '')}
					sendLabel={t('help_send')}
					sendingLabel={t('help_sending')}
					cancelLabel={t('help_clear')}
					sentText={t('help_sent')}
					failedText={t('help_failed', { email: SUPPORT_EMAIL })}
					limitedText={t('help_limited')}
					dictation
					addMore={{ label: t('help_another'), onclick: () => void startForm() }}
					{...pictureProps(form.pictures)}
					onsend={(report) => void send(report)}
					oncancel={() => void startForm()}
				/>
			{/key}
			{#if form.pictures.refused}<Notice tone="error" class="mt-3" text={t('help_picture_refused')} />{/if}
		</div>
	{:else}
		<Notice tone="info">
			{#each textParts('help_off') as part, index (index)}{#if part.name === 'email'}<a class="underline underline-offset-4" href="mailto:{SUPPORT_EMAIL}">{SUPPORT_EMAIL}</a>{:else}{part.text}{/if}{/each}
		</Notice>
	{/if}
{/snippet}
