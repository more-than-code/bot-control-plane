<script lang="ts">
	import InfoIcon from '@lucide/svelte/icons/info';
	import type { Snippet } from 'svelte';
	import { t, textParts } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { secretOverrideNote, setConflictNotes, setOrderLine, type EnvOverrides } from '$lib/env-precedence';
	import { isOwnPrivateRow, type KnownSet } from '$lib/image-spec';

	/**
	 * The Env sets checkboxes and Secret env rows of a catalog entry form (image or program).
	 * Posts `env_set` (in draft order), `secret_key`, `secret_set` and `secret_name`. Names and key names only.
	 */
	let {
		fieldId,
		envSets = $bindable(),
		secrets = $bindable(),
		sets,
		setsStatus,
		setsMessage = null,
		retrySets,
		overrides,
		invalid = () => false,
		describedBy = () => undefined,
		notice,
		entryName = null
	}: {
		fieldId: string;
		/**
		 * The entry being edited. Its rows that refer to its own private set `@<entry>` (api-v1 v1.33 item 6) are
		 * read-only: posted back unchanged, with no set picker. Removing one drops that key from the entry.
		 */
		entryName?: string | null;
		envSets: string[];
		secrets: Array<{ key: string; set: string; name: string }>;
		sets: readonly KnownSet[];
		setsStatus: 'loading' | 'ready' | 'error';
		setsMessage?: string | null;
		retrySets?: () => void;
		/** `envOverrides` of the whole form, so these notes match the inline env rows' notes. */
		overrides: EnvOverrides;
		/** The form's field error state for `env_sets` and `secret_env`. */
		invalid?: (name: string) => boolean;
		describedBy?: (name: string) => string | undefined;
		/** The form's error notice for `env_sets` or `secret_env`. */
		notice?: Snippet<[string]>;
	} = $props();

	const setOptions = $derived.by(() => {
		const names = new Set(sets.map((set) => set.name));
		for (const name of envSets) names.add(name);
		return [...names].sort();
	});
	const setNotes = $derived(setConflictNotes(overrides));
	const orderLine = $derived(setOrderLine(envSets));

	/** Ids of the order line (for a selected set) and the set notes that name this set, for its checkbox. */
	function setNoteIds(name: string): string | undefined {
		const order = orderLine && envSets.includes(name) ? [`${fieldId}-set-order`] : [];
		const ids = [...order, ...setNotes.flatMap((note, index) => (note.sets.includes(name) ? [`${fieldId}-set-note-${index}`] : []))];
		return ids.length > 0 ? ids.join(' ') : undefined;
	}

	function withNote(noteId: string | null, name: string): string | undefined {
		const ids = [noteId, describedBy(name) ?? null].filter((id) => id != null);
		return ids.length > 0 ? ids.join(' ') : undefined;
	}

	function keysFor(setName: string, current: string): string[] {
		const keys = sets.find((set) => set.name === setName)?.keys ?? [];
		if (current !== '' && !keys.includes(current)) return [current, ...keys];
		return [...keys];
	}

	function toggleSet(name: string, checked: boolean) {
		if (checked) {
			if (!envSets.includes(name)) envSets = [...envSets, name];
			return;
		}
		envSets = envSets.filter((item) => item !== name);
	}
</script>

{#snippet overrideNote(id: string, text: string)}
	<p {id} class="text-muted-foreground flex min-w-0 items-start gap-1.5 text-sm break-words">
		<InfoIcon class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
		<span class="min-w-0">{text}</span>
	</p>
{/snippet}

<div class="grid gap-1.5">
	<p class="text-sm font-medium">{t('env_sets')}</p>
	<!-- Posted in draft order, not the alphabetical list order: a later set wins (api-v1 rule 12). -->
	{#each envSets as name (name)}
		<Input type="hidden" name="env_set" value={name} />
	{/each}
	{#if setsStatus === 'loading'}
		<p class="text-muted-foreground text-sm">{t('env_sets_loading')}</p>
	{:else if setsStatus === 'error'}
		<Notice tone="error"><MessageText text={setsMessage ?? t('env_sets_failed')} /></Notice>
		{#if retrySets}
			<Button type="button" variant="outline" onclick={retrySets}>{t('deploy_retry')}</Button>
		{/if}
	{:else if setOptions.length === 0}
		<p class="text-muted-foreground text-sm">{t('env_sets_none')}</p>
	{:else}
		{#each setOptions as name (name)}
			<Label class="flex min-w-0 items-start gap-2">
				<Checkbox checked={envSets.includes(name)} aria-describedby={setNoteIds(name)} onCheckedChange={(value) => toggleSet(name, value === true)} />
				<span class="min-w-0 break-all">{name}</span>
			</Label>
		{/each}
		{#if orderLine}
			<p id="{fieldId}-set-order" class="text-muted-foreground text-sm break-words">{orderLine}</p>
		{/if}
		{#each setNotes as note, index (note.key)}
			{@render overrideNote(`${fieldId}-set-note-${index}`, note.text)}
		{/each}
	{/if}
	{@render notice?.('env_sets')}
</div>
<div class="grid gap-1.5">
	<p class="text-sm font-medium">{t('env_secret')}</p>
	{#each secrets as row, index (index)}
		{@const note = secretOverrideNote(overrides, row.key)}
		{#if isOwnPrivateRow(row, entryName)}
			<div class="flex min-w-0 flex-wrap items-center justify-between gap-2" data-private-secret={row.key}>
				<Input type="hidden" name="secret_key" value={row.key} />
				<Input type="hidden" name="secret_set" value={row.set} />
				<Input type="hidden" name="secret_name" value={row.name} />
				<p class="min-w-0 text-sm break-words">
					<span class="font-mono break-all">{row.key}</span>{#if row.name !== row.key}<span class="text-muted-foreground">{' '}{#each textParts('env_secret_from') as part, partIndex (partIndex)}{#if part.name}<span class="font-mono break-all">{row.name}</span>{:else}{part.text}{/if}{/each}</span>{/if}
					<span class="text-muted-foreground">{` — ${t('env_secret_private')}`}</span>
				</p>
				<Button type="button" variant="outline" aria-label={t('env_secret_remove_private', { key: row.key })} onclick={() => (secrets = secrets.filter((_, item) => item !== index))}>{t('common_remove')}</Button>
			</div>
		{:else}
		<div class="grid gap-2">
			<div class="flex flex-wrap items-center gap-2">
				<Label class="sr-only" for="{fieldId}-secret-key-{index}">{t('env_secret_key', { n: index + 1 })}</Label>
				<Input
					id="{fieldId}-secret-key-{index}"
					name="secret_key"
					bind:value={secrets[index].key}
					maxlength={64}
					placeholder="KEY"
					spellcheck="false"
					aria-invalid={invalid('secret_env')}
					aria-describedby={withNote(note ? `${fieldId}-secret-note-${index}` : null, 'secret_env')}
				/>
				<Button type="button" variant="outline" aria-label={t('env_secret_remove', { n: index + 1 })} onclick={() => (secrets = secrets.filter((_, item) => item !== index))}>{t('common_remove')}</Button>
			</div>
			{#if note}
				{@render overrideNote(`${fieldId}-secret-note-${index}`, note)}
			{/if}
			<Input type="hidden" name="secret_set" value={row.set} />
			<div role="radiogroup" aria-label={t('env_secret_set', { n: index + 1 })} class="grid min-w-0 gap-1">
				{#each setOptions as name (name)}
					<Button
						type="button"
						role="radio"
						variant={row.set === name ? 'secondary' : 'outline'}
						aria-checked={row.set === name}
						class="h-auto w-full min-w-0 justify-start text-left whitespace-normal break-all"
						onclick={() => (secrets[index].set = name)}>{name}</Button>
				{/each}
			</div>
			<Input type="hidden" name="secret_name" value={row.name} />
			<div role="radiogroup" aria-label={t('env_secret_name', { n: index + 1 })} class="grid min-w-0 gap-1">
				{#each keysFor(row.set, row.name) as key (key)}
					<Button
						type="button"
						role="radio"
						variant={row.name === key ? 'secondary' : 'outline'}
						aria-checked={row.name === key}
						class="h-auto w-full min-w-0 justify-start text-left whitespace-normal break-all"
						onclick={() => (secrets[index].name = key)}>{key}</Button>
				{/each}
			</div>
		</div>
		{/if}
	{/each}
	<Button type="button" variant="outline" disabled={secrets.length >= 64} onclick={() => (secrets = [...secrets, { key: '', set: '', name: '' }])}>{t('env_secret_add')}</Button>
	{@render notice?.('secret_env')}
</div>
