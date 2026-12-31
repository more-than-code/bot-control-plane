<script lang="ts">
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Textarea } from '@more-than-code/product-kit-web/textarea';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import { t } from '$lib/i18n';
	import { fingerprintOf, ownServerBlock, passkeysOf, relayFile, scriptSource, settingsFilesOf, startScript, type Relay, type RelaySetup } from '$lib/relay-setup';

	/** The start script with the relay's file in it, put together here. What is typed here is never sent to Deploybot. */
	let { relay, setup }: { relay: Relay; setup: RelaySetup } = $props();

	const uid = $props.id();
	let entries = $state('');
	let version = $state('');
	let sha256 = $state('');
	let paths = $state('');
	const passkeys = $derived(passkeysOf(entries));
	const files = $derived(settingsFilesOf(paths));
	const own = $derived(ownServerBlock(setup, passkeys, files, version, sha256));
	const source = $derived(scriptSource(version));
	const script = $derived(passkeys && passkeys.length > 0 && relay.hosts.length > 0 ? startScript(setup.scripts.server_start, version, sha256, relayFile(relay, passkeys, setup)) : null);
</script>

<section id="relay-file" class="grid min-w-0 gap-4" aria-labelledby="{uid}-title">
	<div class="grid gap-1">
		<h3 id="{uid}-title" class="text-lg font-semibold tracking-tight">{t('relay_file')}</h3>
		<p class="text-muted-foreground text-sm">{t('relay_file_about')}</p>
	</div>
	<div class="grid gap-1.5">
		<Label for="{uid}-entries">{t('relay_passkeys')}</Label>
		<Textarea id="{uid}-entries" class="field-sizing-fixed font-mono" rows={3} bind:value={entries} autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={passkeys ? undefined : true} aria-describedby="{uid}-entries-help" />
		<p id="{uid}-entries-help" class="text-sm {passkeys ? 'text-muted-foreground' : 'text-destructive'}" aria-live="polite">
			{#if passkeys}{t('relay_passkeys_help')} <a class="underline underline-offset-3" href="{setup.approve_at}/passkey" target="_blank" rel="noreferrer">{t('relay_passkeys_link')}</a>{:else}{t('relay_passkeys_bad')}{/if}
		</p>
	</div>
	<div class="grid gap-3 sm:grid-cols-[9rem_minmax(0,1fr)]">
		<div class="grid content-start gap-1.5">
			<Label for="{uid}-version">{t('relay_version')}</Label>
			<Input id="{uid}-version" class="font-mono" bind:value={version} placeholder="v0.0.0" autocomplete="off" autocapitalize="none" spellcheck="false" />
		</div>
		<div class="grid content-start gap-1.5">
			<Label for="{uid}-sha">{t('relay_sha')}</Label>
			<Input id="{uid}-sha" class="font-mono" bind:value={sha256} autocomplete="off" autocapitalize="none" spellcheck="false" aria-describedby="{uid}-sha-help" />
			<p id="{uid}-sha-help" class="text-muted-foreground text-sm">{t('relay_sha_help')}</p>
		</div>
	</div>
	<div class="grid gap-2">
		<h4 class="font-semibold">{t('relay_compare')}</h4>
		<p class="text-muted-foreground text-sm">{t('relay_compare_about')}</p>
		<dl class="grid gap-x-4 gap-y-0.5 text-sm max-sm:[&>dd:not(:last-child)]:mb-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-2">
			<dt class="text-muted-foreground">{t('relay_ca_key')}</dt>
			<dd class="font-mono break-all" translate="no">{relay.fingerprint}</dd>
			<dt class="text-muted-foreground">{t('relay_approve_at')}</dt>
			<dd class="font-mono break-all" translate="no">{setup.approve_at}</dd>
			{#each passkeys ?? [] as passkey (passkey.id)}
				<dt class="text-muted-foreground">{t('relay_passkey')}</dt>
				<dd class="font-mono break-all" translate="no">{#await fingerprintOf(passkey.key) then name}{name}{:catch}{t('relay_passkeys_bad')}{/await}</dd>
			{/each}
			{#each relay.hosts as host (host.host_id)}
				<dt class="text-muted-foreground wrap-anywhere">{host.name}{#if host.off_at}{' · '}{t('ssh_access_off')}{/if}</dt>
				<dd class="font-mono break-all" translate="no">{#await fingerprintOf(host.host_key.split(' ')[1]) then name}{name}{/await}</dd>
			{/each}
			<dt class="text-muted-foreground">{t('relay_scripts')}</dt>
			<dd>{#if source}<a class="break-all underline underline-offset-3" href={source} target="_blank" rel="noreferrer">{t('relay_scripts_link', { version: version.trim() })}</a>{:else}{t('relay_scripts_wait')}{/if}</dd>
		</dl>
	</div>
	{#if script}
		<CommandBlock command={script} label={t('relay_script_copy')} ariaLabel={t('relay_script')} />
		<p class="text-sm">{t('relay_restart')}</p>
	{:else}
		<p class="text-muted-foreground text-sm">{t('relay_script_wait')}</p>
	{/if}
	{#if setup.server_host_id}
		<div class="grid min-w-0 gap-3">
			<div class="grid gap-1">
				<h4 class="font-semibold">{t('relay_own')}</h4>
				<p class="text-muted-foreground text-sm">{t('relay_own_lead')}</p>
			</div>
			<div class="grid gap-1.5">
				<Label for="{uid}-paths">{t('relay_own_files')}</Label>
				<Textarea id="{uid}-paths" class="field-sizing-fixed font-mono" rows={3} bind:value={paths} autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={files ? undefined : true} aria-describedby="{uid}-paths-help" />
				<p id="{uid}-paths-help" class="text-sm {files ? 'text-muted-foreground' : 'text-destructive'}" aria-live="polite">{t(files ? 'relay_own_files_help' : 'relay_own_files_bad')}</p>
			</div>
			{#if own}
				<CommandBlock command={own} label={t('ssh_removal_copy')} ariaLabel={t('relay_own_block')} />
			{:else}
				<p class="text-muted-foreground text-sm">{t('relay_own_wait')}</p>
			{/if}
		</div>
	{/if}
</section>
