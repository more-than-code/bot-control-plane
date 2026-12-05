<script lang="ts">
	import { untrack } from 'svelte';
	import { page } from '$app/state';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import { approveEnrolCommand, enrolCommand, sshEnrolCommand } from '$lib/add-host';
	import * as Card from '$lib/components/ui/card';

	const RELEASES = 'https://github.com/more-than-code/bot-agent/releases/latest';
	const GUIDE = 'https://github.com/more-than-code/bot-agent/blob/main/docs/install.md';

	/** `slug` null: the org page, where the token may not name a project yet. */
	let { slug, open }: { slug: string | null; open: boolean } = $props();
	// Initial state only: a later host count change (the token card polls) must not collapse or expand it.
	const startOpen = untrack(() => open);
	// Policy flags need bundle v0.2.7+; <pattern> stays for the admin to fill in.
	// The enrol server URL from /v1/me (api-v1 v1.71); null on an older API, which keeps the placeholder.
	const server = $derived((page.data.agentServerUrl as string | null | undefined) ?? null);
	const policyFlags = $derived(`--runner --project ${slug ?? "'<project slug>'"} --image '<pattern>' --enable`);
</script>

<Card.Root class="mb-4">
	<details class="grid gap-3 px-(--card-spacing)" open={startOpen}>
		<summary class="cursor-pointer text-base leading-snug font-medium">Add a host</summary>
		<p>Create a join token to get instructions for your AI agent. It stops for your agreement before installing, and you run the enrol command yourself.</p>
		{#if slug}
			<p>The host joins your organization, and this project gets deploy access to it. Already enrolled? Grant this project access on the host's page instead of enrolling it again.</p>
		{:else}
			<p>The host joins this organization. Give a project access with the token, or later on the host's page. Already enrolled? Don't enrol it again.</p>
		{/if}
		<p>Run the commands below on the host you are adding (for example over ssh -t).</p>
		<ol class="list-decimal pl-5 [&_li+li]:mt-3">
			<li>
				Download the
				<a class="text-primary underline-offset-4 hover:underline" href={RELEASES} rel="noopener noreferrer" target="_blank">latest bot-agent release<span class="sr-only">{' (opens in a new tab)'}</span></a>
				and verify it (sha256sum -c …).
			</li>
			<li>
				<p>Replace &lt;pattern&gt; with the image registries this host may run, for example docker.io/library/*. Repeat --image for more. Add --project for each other project that will deploy here. Needs bot-agent v0.2.7 or later.</p>
				<CommandBlock command={`sudo ./install.sh check ${policyFlags}`} label="Copy check command" ariaLabel="Check command" />
			</li>
			<li>
				<CommandBlock command={`sudo ./install.sh install ${policyFlags}`} label="Copy runner install command" ariaLabel="Runner install command" />
			</li>
			<li>For programs, or a policy the flags can't express, install with --runner only and edit /etc/bot-agent/runner.toml by hand (see the full guide).</li>
			<li>
				<p>Create a join token with the button below, then run the enrol command from the bundle folder (the install output's <code>next:</code> line has its full path). The token is typed at the prompt.</p>
				<CommandBlock command={enrolCommand(server)} label="Copy enrol command" ariaLabel="Enrol command" />
				<p class="text-muted-foreground mt-2 text-sm">From another machine (replace &lt;host&gt; and &lt;bundle dir&gt;):</p>
				<CommandBlock command={sshEnrolCommand(server)} label="Copy ssh enrol command" ariaLabel="Enrol command over ssh" />
			</li>
			<li>The host appears in the list below as online.</li>
		</ol>
		<p>No token needed with bot-agent v0.2.22 or later: in step 5, run this instead. It prints a link; open it, on your phone or here, to approve the host and choose its project.</p>
		<CommandBlock command={approveEnrolCommand(server)} label="Copy approval enrol command" ariaLabel="Enrol command without a token" />
		<p>
			<a class="text-primary underline-offset-4 hover:underline" href={GUIDE} rel="noopener noreferrer" target="_blank">Full guide, including troubleshooting<span class="sr-only">{' (opens in a new tab)'}</span></a>
		</p>
	</details>
</Card.Root>
