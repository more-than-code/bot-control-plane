<script lang="ts">
	import type { Host } from '$lib/api-types';
	import { policyAddProjectHref } from '$lib/catalog';
	import { t } from '$lib/i18n';
	import { missingRules, quotedNames, type KnownProject } from '$lib/project-grants';

	/** After a host has joined: the projects its own rules do not list yet, with the Policy tab where they are added. Nothing when all are listed. */
	let { host, projects }: { host: Host; projects: readonly KnownProject[] } = $props();
	const missing = $derived(missingRules(host, projects));
</script>

{#if missing.length > 0}
	<div class="text-foreground text-sm">
		<p class="wrap-anywhere">{t('enroll_rules_missing', { count: missing.length, projects: quotedNames(missing.map(({ name }) => name)) })}</p>
		<a class="text-primary inline-flex min-h-11 items-center underline-offset-4 hover:underline" href={policyAddProjectHref(host.id, ...missing.map(({ slug }) => slug))}>{t('block_open_policy', { host: host.name })}</a>
	</div>
{/if}
