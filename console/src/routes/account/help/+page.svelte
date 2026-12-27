<script lang="ts">
	import { afterNavigate } from '$app/navigation';
	import { tick } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { ReportAdditionCard, ReportCard, type ReportAdditionStatus, type ReportDraft, type ReportPicture, type ReportStatus } from '@more-than-code/product-kit-web/report-card';
	import { ReportList, type SentReport } from '@more-than-code/product-kit-web/report-panel';
	import AssistantChats from '$lib/components/AssistantChats.svelte';
	import { formatDay } from '$lib/format';
	import { HELP_PAGE, pageBefore } from '$lib/help';
	import { t, textParts } from '$lib/i18n';
	import { ReportPictures } from '$lib/report-pictures.svelte';
	import { addToReport, deleteReport, reportPages, sendReport } from '$lib/reports';
	import { SUPPORT_EMAIL } from '$lib/site-url';
	import { timeZoneSource } from '$lib/time-zone';
	import { randomUuid } from '$lib/uuid';

	// Help and feedback (api-v1 v1.115, docs/spec-support-agent.md, step 1; pictures v1.119, docs/spec-report-pictures.md). The form and the list are the kit's.
	let { data } = $props();

	const zone = timeZoneSource();
	const EMPTY: ReportDraft = { kind: 'defect', title: '', details: '' };

	/** The page the person was on goes with the report; the API keeps only its pattern. */
	let from = HELP_PAGE;
	afterNavigate((visit) => {
		if (pageBefore(visit.from) !== HELP_PAGE) from = pageBefore(visit.from);
	});

	let form = $state.raw({ id: randomUuid(), draft: EMPTY, pictures: new ReportPictures() });
	let status = $state<ReportStatus>('draft');
	let formBox = $state<HTMLElement>();
	/** The list starts again after a report was sent. */
	let sent = $state(0);

	async function send(report: ReportDraft) {
		status = 'sending';
		status = await sendReport(form.id, report, from, form.pictures.files);
		if (status === 'sent') sent += 1;
	}

	async function startForm(draft: ReportDraft, pictures = new ReportPictures()) {
		form = { id: randomUuid(), draft, pictures };
		status = 'draft';
		await tick();
		const field = formBox?.querySelector<HTMLElement>('[name="report-title"]');
		field?.scrollIntoView({ block: 'center' });
		field?.focus();
	}

	let adding = $state.raw<{ report: string; id: string; pictures: ReportPictures } | null>(null);
	let addition = $state<ReportAdditionStatus>('draft');

	function startAdding(report: SentReport) {
		adding = { report: String(report.id), id: randomUuid(), pictures: new ReportPictures() };
		addition = 'draft';
	}

	async function add(note: string) {
		const now = adding;
		if (!now) return;
		addition = 'sending';
		const result = await addToReport(now.report, now.id, note, now.pictures.files);
		if (adding === now) addition = result;
	}

	async function addAsNew(note: string) {
		const pictures = adding?.pictures;
		adding = null;
		await startForm({ ...EMPTY, details: note }, pictures);
	}

	/** The kit's words and calls for the pictures of a card. */
	const pictureProps = (pictures: ReportPictures) => ({
		pictures: pictures.shown,
		picturesLabel: t('help_pictures'),
		removePictureLabel: (picture: ReportPicture) => t('help_picture_remove', { picture: picture.label }),
		onremovepicture: pictures.remove,
		addPicturesLabel: t('help_pictures_add'),
		onaddpictures: (files: File[]) => void pictures.add(files)
	});

	let deleting = $state.raw<{ report: SentReport; reload: () => Promise<void> } | null>(null);
	let asking = $state(false);
	let deleteFailed = $state(false);

	function askDelete(report: SentReport, reload: () => Promise<void>) {
		deleting = { report, reload };
		deleteFailed = false;
		asking = true;
	}

	async function remove() {
		if (!deleting) return;
		deleteFailed = !(await deleteReport(String(deleting.report.id)));
		if (deleteFailed) return;
		asking = false;
		await deleting.reload();
	}
</script>

<svelte:head>
	<title>{t('help_title')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('help_title')} subtitle={t('help_about')} />
{#if data.assistant}<AssistantChats />{/if}
{#if data.reports}
	<div class="grid max-w-prose gap-8">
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
					hint={t('help_hint')}
					sendLabel={t('help_send')}
					sendingLabel={t('help_sending')}
					cancelLabel={t('help_clear')}
					sentText={t('help_sent')}
					failedText={t('help_failed', { email: SUPPORT_EMAIL })}
					limitedText={t('help_limited')}
					addMore={{ label: t('help_another'), onclick: () => void startForm(EMPTY) }}
					{...pictureProps(form.pictures)}
					onsend={(report) => void send(report)}
					oncancel={() => void startForm(EMPTY)}
				/>
			{/key}
			{@render refusedPicture(form.pictures)}
		</div>
		<section class="grid gap-3" aria-labelledby="my-reports">
			<h2 id="my-reports" class="text-base font-medium">{t('help_mine')}</h2>
			{#key sent}
				<ReportList
					load={reportPages(fetch)}
					formatDate={(iso) => formatDay(iso, zone?.current)}
					defectLabel={t('help_problem')}
					requirementLabel={t('help_idea')}
					loadingText={t('help_loading')}
					emptyText={t('help_empty')}
					failedText={t('help_load_failed')}
					retryLabel={t('help_retry')}
					olderLabel={t('help_older')}
					actions={reportActions}
				/>
			{/key}
		</section>
	</div>
{:else}
	<Notice tone="info">
		{#each textParts('help_off') as part, index (index)}{#if part.name === 'email'}<a class="underline underline-offset-4" href="mailto:{SUPPORT_EMAIL}">{SUPPORT_EMAIL}</a>{:else}{part.text}{/if}{/each}
	</Notice>
{/if}

{#snippet reportActions(report: SentReport, reload: () => Promise<void>)}
	{#if adding?.report === report.id}
		{@const pictures = adding.pictures}
		{#key adding.id}
			<ReportAdditionCard
				title={t('help_add')}
				subject={report.title}
				status={addition}
				noteLabel={t('help_note')}
				hint={t('help_note_hint')}
				sendLabel={t('help_send')}
				sendingLabel={t('help_sending')}
				cancelLabel={t('common_cancel')}
				sentText={t('help_note_sent')}
				failedText={t('help_failed', { email: SUPPORT_EMAIL })}
				limitedText={t('help_note_limited')}
				closedText={t('help_note_closed')}
				newReportLabel={t('help_note_new')}
				{...pictureProps(pictures)}
				onsend={(note) => void add(note)}
				onnewreport={(note) => void addAsNew(note)}
				oncancel={() => (adding = null)}
			/>
		{/key}
		{@render refusedPicture(pictures)}
	{/if}
	{#if adding?.report !== report.id || addition === 'sent'}
		<Button variant="outline" size="sm" onclick={() => startAdding(report)}>{t('help_add')}</Button>
		<Button variant="outline" size="sm" onclick={() => askDelete(report, reload)}>{t('help_delete')}</Button>
	{/if}
{/snippet}

{#snippet refusedPicture(pictures: ReportPictures)}
	{#if pictures.refused}<Notice tone="error" class="mt-3" text={t('help_picture_refused')} />{/if}
{/snippet}

<Confirm
	bind:open={asking}
	title={t('help_delete_title', { title: deleting?.report.title ?? '' })}
	message={t('help_delete_message')}
	confirmLabel={t('help_delete')}
	cancelLabel={t('common_cancel')}
	onconfirm={remove}
>
	{#snippet details()}
		{#if deleteFailed}<Notice tone="error" text={t('help_delete_failed')} />{/if}
	{/snippet}
</Confirm>
