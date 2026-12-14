<script lang="ts">
	import { fromAction } from 'svelte/attachments';
	import { enhance } from '$lib/forms';
	import { ConsentCard, ConsentUnavailable } from '@more-than-code/product-kit-web/consent';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { actionUrl } from '$lib/url';

	let { data, form } = $props();

	let busy = $state(false);
	const message = $derived(form?.message ?? data.message);
	const approveAction = $derived(data.request ? actionUrl('approve', { request: data.request.id }) : '');
	const denyAction = $derived(data.request ? actionUrl('deny', { request: data.request.id }) : '');
	// The console's enhance stops the kit card's own submit handler, so the submit callback disables the buttons
	// while the decision posts; an error answer frees them (a redirect leaves the page).
	const attach = fromAction(enhance, () => () => {
		busy = true;
		return async ({ update }) => {
			await update();
			busy = false;
		};
	});
</script>

<svelte:head>
	<title>Allow access? · Deploybot</title>
</svelte:head>

<div class="mx-auto w-full max-w-lg">
	{#if data.request}
		<ConsentCard
			title="Allow access?"
			unverified={!data.request.client.verified}
			returnsTo={data.request.redirect_host}
			actsAs={data.user?.name}
			error={message ?? undefined}
			bind:busy
			allowAction={approveAction}
			denyAction={denyAction}
			{attach}
		>
			{#snippet lead()}<strong class="text-foreground">{data.request?.client.name}</strong> wants to use Deploybot as you.{/snippet}
			<Input type="hidden" name="request" value={data.request.id} />
			<p class="text-sm">
				It acts as you, with your role in each of your {data.request.projects_count} projects (as an organization admin, that includes your
				organization's projects). It cannot change organizations, members or host access, or approve a new host.
			</p>
		</ConsentCard>
	{:else}
		<ConsentUnavailable title="This request can't be used" message={message ?? ''} homeHref="/projects" homeLabel="Back to projects" />
	{/if}
</div>
