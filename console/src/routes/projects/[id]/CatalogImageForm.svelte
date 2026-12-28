<script lang="ts">
	import { browser } from '$app/environment';
	import { enhance, postAction } from '$lib/forms';
	import { t } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import { page } from '$app/state';
	import { tick, untrack, type Snippet } from 'svelte';
	import InfoIcon from '@lucide/svelte/icons/info';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import * as Combobox from '$lib/components/ui/combobox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import * as Select from '@more-than-code/product-kit-web/select';
	import * as Sheet from '@more-than-code/product-kit-web/sheet';
	import { Textarea } from '@more-than-code/product-kit-web/textarea';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import type { Host, ImageEntry } from '$lib/api-types';
	import { addNetworkByName, networkChoices, networksLimitText, openSharedNetworks, toggleNetwork } from '$lib/catalog';
	import {
		DEFAULT_LOG_FILES,
		DEFAULT_LOG_SIZE_MB,
		HEALTH_POLICY_DEFAULTS,
		SHARED_NETWORKS_MAX,
		SUGGESTED_MEMORY_MB,
		applyDockerPaste,
		blankImageDraft,
		dockerRunPreview,
		imageSpecFromDraft,
		isSharedNetworkName,
		loggingForPreview,
		parseDockerRun,
		resolveHealthPolicy,
		portAccess,
		PORT_ACCESS,
		portAccessLabel,
		setPortAccess,
		sharedNetworkNames,
		storedHealthKeys,
		type ImageDraft,
		type KnownSet
	} from '$lib/image-spec';
	import {
		filterTags,
		imageDescribedBy,
		imageRepository,
		moreLabel,
		tagLookupMessage,
		tagQuery,
		tagAnnouncement,
		tagsCut,
		taggedRef,
		type ImageDigestResult,
		type ImageTagsResult
	} from '$lib/image-tags';
	import { ImageTagLookup } from '$lib/image-tag-lookup';
	import { settleImageForm, type DialogOutcome } from '$lib/dialog-open';
	import { envOverrideNote, envOverrides } from '$lib/env-precedence';
	import { envRefHints } from '$lib/env-references';
	import type { ImageEditorState } from '$lib/project-action';
	import ImageLookupPost from './ImageLookupPost.svelte';
	import type { AccessLineState, ImageAccessResult } from '$lib/settings-auto';
	import ImageAccessLine from './ImageAccessLine.svelte';
	import { actionUrlFrom } from '$lib/url';
	import { connectGitHubInNewTab } from '$lib/github-connect-tab';
	import EnvSourceFields from './EnvSourceFields.svelte';
	import ImageTagNotes from './ImageTagNotes.svelte';

	let {
		mode,
		entry = null,
		hosts = [],
		hostsIncomplete = false,
		projectSlug = null,
		saveAction,
		sets,
		setsMessage = null,
		setsStatus = 'loading',
		retrySets,
		files = [],
		filesMessage = null,
		filesStatus = 'loading',
		retryFiles,
		editor = null,
		tagsAction = null,
		digestAction = null,
		linkedKey = null,
		onSettled,
		cancel
	}: {
		mode: 'create' | 'edit';
		entry?: ImageEntry | null;
		/** The project's hosts: the Shared networks hint lists the networks open to this project. */
		hosts?: Host[];
		/** The host list was truncated or could not be read: a host left out may open more networks. */
		hostsIncomplete?: boolean;
		/** Names the container in the Shared networks help, and filters an org admin's member lists. */
		projectSlug?: string | null;
		saveAction: string;
		sets: KnownSet[];
		setsMessage?: string | null;
		setsStatus?: 'loading' | 'ready' | 'error';
		retrySets?: () => void;
		files?: Array<{ name: string }>;
		filesMessage?: string | null;
		filesStatus?: 'loading' | 'ready' | 'error';
		retryFiles?: () => void;
		editor?: ImageEditorState | null;
		/** `?/catalogImageTags`. Without it the Image field never lists tags. */
		tagsAction?: string | null;
		/** `?/catalogImageDigest`. Without it a picked tag is not pinned. */
		digestAction?: string | null;
		/** A `catalog.key` link's key in the entry's own `env`: its row says so and takes focus once. */
		linkedKey?: string | null;
		onSettled?: (outcome: DialogOutcome, name: string) => void | Promise<void>;
		cancel?: Snippet;
	} = $props();

	function fromEntry(item: ImageEntry): ImageDraft {
		const spec = item.spec;
		const health = spec.healthcheck;
		const policy = resolveHealthPolicy(spec.health_policy);
		const stored = spec.health_policy ?? {};
		const storedAfter = stored.unhealthy_after_sec == null ? '' : String(stored.unhealthy_after_sec);
		const storedMax = stored.max_actions_per_hour == null ? '' : String(stored.max_actions_per_hour);
		return {
			name: item.name,
			workload: spec.kind,
			image: spec.image,
			command: spec.command && spec.command.length > 0 ? [...spec.command] : [''],
			entrypoint: spec.entrypoint && spec.entrypoint.length > 0 ? [...spec.entrypoint] : [''],
			ports: spec.ports.map((port) => ({ host: String(port.host), container: String(port.container), public: port.public, private: port.private })),
			env: Object.entries(spec.env).map(([key, value]) => ({ key, value })),
			envSets: [...spec.env_sets],
			secrets: Object.entries(spec.secret_env).map(([key, reference]) => {
				const dot = reference.indexOf('.');
				return { key, set: reference.slice(0, dot), name: reference.slice(dot + 1) };
			}),
			volumes: spec.volumes.map((volume) => ({ name: volume.name, target: volume.target, readOnly: volume.read_only })),
			files: spec.files.map((file) => ({ file: file.file, target: file.target })),
			restart: spec.kind === 'job' ? 'no' : spec.restart,
			user: spec.user,
			healthyAfter: spec.kind === 'service' ? String(spec.healthy_after_sec) : '',
			timeoutSec: spec.kind === 'job' ? String(spec.timeout_sec) : '',
			memoryMb: spec.memory_mb == null ? '' : String(spec.memory_mb),
			healthTest: health ? health.test.join('\n') : '',
			healthInterval: health ? String(health.interval_sec) : '',
			healthTimeout: health ? String(health.timeout_sec) : '',
			healthRetries: health ? String(health.retries) : '',
			healthStart: health ? String(health.start_period_sec) : '',
			logMaxSizeMb: spec.logging ? String(spec.logging.max_size_mb) : '',
			logMaxFiles: spec.logging ? String(spec.logging.max_files) : '',
			networks: (spec.networks ?? []).join(', '),
			...(spec.network === 'host' ? { network: 'host' as const } : {}),
			healthOnDeployFailure: policy.on_deploy_failure,
			healthOnUnhealthy: policy.on_unhealthy,
			healthUnhealthyAfter: storedAfter,
			healthMaxActions: storedMax,
			healthKeepKeys: storedHealthKeys(spec.health_policy),
			healthStored: { unhealthyAfter: storedAfter, maxActions: storedMax }
		};
	}

	/** Docker's own names for the restart policies. */
	const RESTARTS = ['unless-stopped', 'on-failure', 'no'] as const;
	const DEPLOY_FAILURE_LABELS = { rollback: 'editor_roll_back', stop: 'editor_stop', keep: 'editor_keep' } as const;
	const UNHEALTHY_LABELS = { none: 'editor_nothing', restart: 'editor_do_restart', rollback: 'editor_roll_back' } as const;

	let draft = $state<ImageDraft>(untrack(() => (editor ? editor.draft : entry ? fromEntry(entry) : blankImageDraft())));
	let clientMessage = $state<string | null>(null);
	let clientField = $state<string | null>(null);
	let paste = $state('');
	let pasteNote = $state<string | null>(null);
	let unsupported = $state<string[]>([]);
	let seenMessage = $state<string | null>(untrack(() => editor?.message ?? null));
	let focusedError = $state<string | null>(null);

	function focusError() {
		if (!browser) return;
		document.getElementById(`${fieldId}-error`)?.focus();
	}

	const fieldId = $derived(mode === 'edit' && entry ? `catalog-image-${entry.name}` : 'catalog-image-new');
	const message = $derived(clientMessage ?? editor?.message ?? null);
	const field = $derived(clientField ?? editor?.field ?? null);
	const fileOptions = $derived.by(() => {
		const names = new Set(files.map((file) => file.name));
		for (const row of draft.files) {
			if (row.file !== '') names.add(row.file);
		}
		return [...names].sort();
	});
	const previewLine = $derived.by(() => {
		const setKeys = draft.envSets.flatMap((name) => sets.find((set) => set.name === name)?.keys ?? []);
		const memory = /^[0-9]+$/.test(draft.memoryMb.trim()) ? Number(draft.memoryMb.trim()) : null;
		return dockerRunPreview({
			name: mode === 'edit' && entry ? entry.name : draft.name,
			image: draft.image,
			command: draft.command.map((item) => item.trim()).filter((item) => item !== ''),
			entrypoint: draft.entrypoint.map((item) => item.trim()).filter((item) => item !== ''),
			ports: draft.ports.flatMap((port) => {
				if (!/^[0-9]+$/.test(port.host) || !/^[0-9]+$/.test(port.container)) return [];
				return [{ host: Number(port.host), container: Number(port.container), public: port.public, private: port.private }];
			}),
			envKeys: [...draft.env.map((row) => row.key.trim()), ...draft.secrets.map((row) => row.key.trim()), ...setKeys],
			volumes: draft.volumes
				.filter((volume) => volume.name.trim() !== '' && volume.target.trim() !== '')
				.map((volume) => ({ name: volume.name.trim(), target: volume.target.trim(), readOnly: volume.readOnly })),
			files: draft.files
				.filter((file) => file.file.trim() !== '' && file.target.trim() !== '')
				.map((file) => ({ file: file.file.trim(), target: file.target.trim() })),
			restart: draft.workload === 'job' ? 'no' : draft.restart,
			user: draft.user.trim(),
			memoryMb: memory,
			logging: loggingForPreview(draft.logMaxSizeMb, draft.logMaxFiles),
			networks: sharedNetworkNames(draft.networks).filter(isSharedNetworkName)
		});
	});

	const selectedSets = $derived(draft.envSets.map((name) => ({ name, keys: sets.find((set) => set.name === name)?.keys ?? [] })));
	// Shared networks (api-v1 v1.25): the container name others use, and which networks the project's hosts open to it.
	const containerName = $derived.by(() => {
		const name = mode === 'edit' && entry ? entry.name : draft.name.trim();
		return `${projectSlug ?? '<project>'}-${name === '' ? '<entry>' : name}`;
	});
	const openNetworks = $derived(openSharedNetworks(hosts, projectSlug ?? null));
	// H1: a multi-select of the networks open to this project; a saved name none opens still shows, marked.
	const chosenNetworks = $derived(sharedNetworkNames(draft.networks));
	const networkOptions = $derived(networkChoices(openNetworks, chosenNetworks));
	const networksFull = $derived(chosenNetworks.length >= SHARED_NETWORKS_MAX);
	// With hosts left unread a network may be open on one of them: it can be added by name (same rule and limit).
	let networkByName = $state('');
	let networkByNameError = $state<string | null>(null);
	function addNetwork() {
		const added = addNetworkByName(draft.networks, networkByName, SHARED_NETWORKS_MAX);
		if (!added.ok) {
			networkByNameError = added.message;
			return;
		}
		draft.networks = added.text;
		networkByName = '';
		networkByNameError = null;
	}
	function networksDescribedBy(): string {
		return [`${fieldId}-networks-hint`, describedBy('networks')].filter((id) => id != null).join(' ');
	}

	// api-v1 rule 12: env_sets in order < secret_env < env. Informational only; saving is still allowed.
	const overrides = $derived(envOverrides(draft.env.map((row) => row.key), draft.secrets, selectedSets));
	// api-v1 v1.27 item 7: where each ${NAME} in an inline value comes from. Key names only; the API decides.
	// "Not set" is only said once the sets' keys are known.
	function refHints(value: string) {
		if (!value.includes('${')) return [];
		const hints = envRefHints(value, draft.env.map((row) => row.key), draft.secrets.map((row) => row.key), selectedSets);
		return setsStatus === 'ready' ? hints : hints.filter((hint) => hint.kind !== 'unknown');
	}
	/** A row input is described by its override note (when shown) and then its error. */
	function withNote(noteId: string | null, name: string): string | undefined {
		const ids = [noteId, describedBy(name) ?? null].filter((id) => id != null);
		return ids.length > 0 ? ids.join(' ') : undefined;
	}

	$effect(() => {
		const next = editor?.message ?? null;
		if (next === untrack(() => seenMessage) || !editor) return;
		seenMessage = next;
		draft = editor.draft;
	});

	$effect(() => {
		if (!browser || !message) return;
		const token = `${field ?? ''}\0${message}`;
		if (token === untrack(() => focusedError)) return;
		focusedError = token;
		void tick().then(() => focusError());
	});

	// As in PrivateKeys: the note is fixed when the link is followed, and focus goes to it, never to a field or a button.
	let linkNote = $state<string | null>(null);
	$effect(() => {
		if (!browser || linkedKey == null || linkedKey === untrack(() => linkNote)) return;
		linkNote = linkedKey;
		void tick().then(() =>
			requestAnimationFrame(() => {
				const note = document.getElementById(`${fieldId}-env-link`);
				note?.scrollIntoView({ block: 'center' });
				note?.focus();
			})
		);
	});

	function optionsFor(current: string): string[] {
		const names = new Set(files.map((file) => file.name));
		if (current !== '' && !names.has(current)) names.add(current);
		return [...names].sort();
	}

	function applyPaste() {
		const parsed = parseDockerRun(paste, draft.workload);
		if (!parsed.ok) {
			pasteNote = parsed.message;
			unsupported = [];
			return;
		}
		paste = '';
		pasteNote = null;
		unsupported = parsed.unsupported;
		draft = applyDockerPaste(draft, parsed);
	}

	// Registry tags (api-v1 v1.16). The rules live in ImageTagLookup; the form re-reads it on each change.
	let imageFocused = $state(false);
	let tagListOpen = $state(false);
	let tagVersion = $state(0);
	let tagsPost = $state<ImageLookupPost | null>(null);
	let digestPost = $state<ImageLookupPost | null>(null);
	const lookup = new ImageTagLookup({
		schedule: (run, ms) => setTimeout(run, ms),
		cancel: (handle) => clearTimeout(handle as ReturnType<typeof setTimeout>),
		requestTags: (repo) => tagsPost?.send(repo),
		requestDigest: (ref) => digestPost?.send(ref),
		onChange: () => (tagVersion += 1)
	});

	const imageRepo = $derived(imageRepository(draft.image));
	const tagLookup = $derived.by(() => {
		void tagVersion;
		return lookup.lookup(draft.image);
	});
	const pinLine = $derived.by(() => {
		void tagVersion;
		return lookup.pinLine(draft.image);
	});
	const tagFilter = $derived(tagQuery(draft.image));
	const tagOptions = $derived(tagLookup?.state === 'ready' ? filterTags(tagLookup.tags, tagFilter) : { shown: [], more: 0 });
	const tagsMessage = $derived(tagLookupMessage(tagLookup));
	const tagStatus = $derived(
		tagAnnouncement(tagLookup, pinLine, tagOptions.more > 0 ? tagOptions.shown.length : undefined, tagFilter === '' ? undefined : tagOptions.shown.length + tagOptions.more)
	);
	const hasTagList = $derived(tagOptions.shown.length > 0);
	const settingsHref = $derived(`${page.url.pathname}?tab=settings#registries`);

	$effect(() => {
		if (!browser || !tagsAction) return;
		lookup.update(draft.image, imageFocused);
	});

	$effect(() => () => lookup.dispose());

	// Image access (api-v1 v1.29 item 6): one line under the field, looked up a moment after typing stops.
	const accessAction = $derived(actionUrlFrom(page.url, 'imageAccess'));
	let accessPost = $state<ImageLookupPost | null>(null);
	let access = $state<{ image: string; line: AccessLineState; githubConnect: boolean } | null>(null);
	const accessShown = $derived(access != null && access.image === draft.image.trim() ? access : null);
	const accessId = $derived(`${fieldId}-image-access`);
	const connectAction = $derived(actionUrlFrom(page.url, 'connectGitHub'));
	let connectError = $state<string | null>(null);
	let connecting = false;
	async function connectGitHub() {
		if (connecting) return;
		connecting = true;
		try {
			connectError = await connectGitHubInNewTab(connectAction, postAction);
		} finally {
			connecting = false;
		}
	}
	$effect(() => {
		const image = draft.image.trim();
		if (!browser || image === '' || image.length > 512 || /\s/.test(image) || access?.image === image) return;
		const timer = setTimeout(() => accessPost?.send(image), 600);
		return () => clearTimeout(timer);
	});

	function takeAccess(image: string, data: Record<string, unknown>) {
		const result = (data.imageAccess as ImageAccessResult | null | undefined) ?? null;
		// A failed lookup (including 429) says so instead of leaving the line out.
		access = { image, line: result ? { result } : { failed: true }, githubConnect: data.imageAccessGitHub === true };
	}

	function pickTag(tag: string) {
		const next = lookup.pick(draft.image, tag);
		if (next == null) return;
		draft.image = next;
		tagListOpen = false;
	}

	function takeDigest(requested: string, data: Record<string, unknown>) {
		const next = lookup.takeDigest(draft.image, requested, (data.catalogImageDigest as ImageDigestResult | undefined) ?? null);
		if (next != null) draft.image = next;
	}

	function invalid(name: string): boolean {
		return field === name;
	}

	function describedBy(name: string): string | undefined {
		if (message && field === name) return `${fieldId}-error`;
		return undefined;
	}

	/** The unhealthy select is described by its hint (when an action is chosen) and then its error. */
	function unhealthyDescribedBy(): string | undefined {
		const ids = [draft.healthOnUnhealthy !== 'none' ? `${fieldId}-unhealthy-hint` : null, describedBy('health_policy.on_unhealthy') ?? null].filter((id) => id != null);
		return ids.length > 0 ? ids.join(' ') : undefined;
	}

	/** The health check command is described by its hint and then its error. */
	function healthTestDescribedBy(): string {
		return [`${fieldId}-health-test-hint`, describedBy('healthcheck')].filter((id) => id != null).join(' ');
	}
</script>

<form
	method="POST"
	action={saveAction}
	class="flex min-h-0 flex-1 flex-col"
	use:enhance={({ cancel }) => {
		const known = sets.length > 0 ? sets : undefined;
		const knownFiles = filesStatus === 'ready' ? files.map((file) => file.name) : undefined;
		const check = imageSpecFromDraft(draft, known, mode === 'create', knownFiles, mode === 'edit' && entry ? entry.name : null);
		if (!check.ok) {
			clientField = check.field;
			clientMessage = check.message;
			cancel();
			void tick().then(() => focusError());
			return;
		}
		clientField = null;
		clientMessage = null;
		return async ({ result, update }) => {
			// Close and announce before applyAction. A redirect may not return, and the drawer must not stay open.
			await settleImageForm(result, mode, entry, draft, onSettled, update);
		};
	}}
>
	<div class="grid min-h-0 flex-1 content-start gap-3 overflow-y-auto scroll-py-4 px-4 pb-4" data-slot="form-body">
		<Input type="hidden" name="entry_kind" value="image" />
		<Input type="hidden" name="editor_mode" value={mode === 'edit' ? 'edit' : 'create'} />
		<Input type="hidden" name="workload" value={draft.workload} />
		{#if mode === 'edit' && entry}
			<Input type="hidden" name="entry_name" value={entry.name} />
			<p class="text-sm font-medium">{entry.name}</p>
		{:else}
			<Label class="grid gap-1.5" for="{fieldId}-name">
				{t('common_name')}
				<Input id="{fieldId}-name" name="name" bind:value={draft.name} required maxlength={48} autocomplete="off" aria-invalid={invalid('name')} aria-describedby={describedBy('name')} />
			</Label>
		{/if}
		{#snippet overrideNote(id: string, text: string)}
			<p {id} class="text-muted-foreground flex min-w-0 items-start gap-1.5 text-sm break-words">
				<InfoIcon class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
				<span class="min-w-0">{text}</span>
			</p>
		{/snippet}
		{#snippet fieldNotice(name: string)}
			{#if message && field === name}
				<div id="{fieldId}-error" tabindex="-1" class="max-w-full min-w-0 break-words focus-visible:ring-3 focus-visible:ring-ring">
					<Notice tone="error"><MessageText text={message} /></Notice>
				</div>
			{/if}
		{/snippet}
		{@render fieldNotice('name')}
		<div class="flex flex-wrap gap-2" role="group" aria-label={t('editor_workload')}>
			<Button type="button" variant={draft.workload === 'service' ? 'default' : 'outline'} aria-pressed={draft.workload === 'service'} onclick={() => (draft.workload = 'service')}>{t('catalog_kind_service')}</Button>
			<Button type="button" variant={draft.workload === 'job' ? 'default' : 'outline'} aria-pressed={draft.workload === 'job'} onclick={() => (draft.workload = 'job')}>{t('catalog_kind_job')}</Button>
		</div>
		<Label class="grid gap-1.5" for="{fieldId}-image">
			{t('editor_image')}
			<Combobox.Root bind:open={() => tagListOpen && hasTagList, (next) => (tagListOpen = next)} onPick={pickTag}>
				<Combobox.Input
					id="{fieldId}-image"
					name="image"
					bind:value={draft.image}
					required
					maxlength={255}
					autocomplete="off"
					spellcheck="false"
					aria-invalid={invalid('image')}
					aria-describedby={[imageDescribedBy(fieldId, { error: describedBy('image') != null, tags: tagsMessage != null, pin: pinLine != null }), accessShown ? accessId : null].filter((id) => id != null).join(' ') || undefined}
					onfocus={() => {
						imageFocused = true;
						tagListOpen = true;
					}}
					onblur={() => (imageFocused = false)}
				/>
				{#if hasTagList}
					<Combobox.Content aria-label={t('editor_image_tags')} footer={tagOptions.more > 0 ? moreFooter : undefined}>
						{#each tagOptions.shown as tag (tag)}
							<Combobox.Item value={tag} label={imageRepo == null ? tag : taggedRef(imageRepo, tag)}>{tag}</Combobox.Item>
						{/each}
					</Combobox.Content>
				{/if}
			</Combobox.Root>
		</Label>
		{#snippet moreFooter()}
			{moreLabel(tagOptions.more)}
		{/snippet}
		{#if tagLookup?.state === 'loading'}
			<!-- The live region below announces this; the line is for sighted users. -->
			<p class="text-muted-foreground text-sm" aria-hidden="true">{t('tag_loading')}</p>
		{/if}
		<div class="sr-only" role="status" aria-live="polite">{tagStatus}</div>
		<ImageTagNotes {fieldId} message={tagsMessage} cut={tagsCut(tagLookup)} authFailed={tagLookup?.state === 'auth_failed'} {settingsHref} {pinLine} />
		{#if accessShown}
			<ImageAccessLine
				id={accessId}
				state={accessShown.line}
				{settingsHref}
				canConnect={accessShown.githubConnect && page.data.canAdmin === true}
				onConnect={connectGitHub}
			/>
			{#if connectError}
				<Notice tone="error"><MessageText text={connectError} /></Notice>
			{/if}
		{/if}
		{@render fieldNotice('image')}
		<div class="grid gap-1.5">
			<p class="text-sm font-medium">{t('editor_paste')}</p>
			<Textarea bind:value={paste} rows={3} class="field-sizing-fixed" spellcheck="false" aria-label={t('editor_paste_label')} />
			<div>
				<Button type="button" variant="outline" onclick={applyPaste}>{t('editor_paste_apply')}</Button>
			</div>
			{#if pasteNote}
				<div class="max-w-full min-w-0 break-words">
					<Notice tone="error">{pasteNote}</Notice>
				</div>
			{/if}
			{#if unsupported.length > 0}
				<p class="text-muted-foreground text-sm">{t('editor_paste_ignored', { flags: unsupported.join(', ') })}</p>
			{/if}
		</div>
		<div class="grid gap-1.5">
			<p class="text-sm font-medium">{t('editor_command')}</p>
			{#each draft.command as row, index (index)}
				<div class="flex items-center gap-2">
					<Label class="sr-only" for="{fieldId}-command-{index}">{t('editor_command_argument', { n: index + 1 })}</Label>
					<Input id="{fieldId}-command-{index}" name="command" bind:value={draft.command[index]} maxlength={4096} spellcheck="false" aria-invalid={invalid('command')} aria-describedby={describedBy('command')} />
					<Button type="button" variant="outline" aria-label={t('editor_remove_command_argument', { n: index + 1 })} onclick={() => (draft.command = draft.command.filter((_, item) => item !== index))}>{t('common_remove')}</Button>
				</div>
			{/each}
			<Button type="button" variant="outline" disabled={draft.command.length >= 32} onclick={() => (draft.command = [...draft.command, ''])}>{t('editor_add_argument')}</Button>
			{@render fieldNotice('command')}
		</div>
		<div class="grid gap-1.5">
			<p class="text-sm font-medium">{t('editor_entrypoint')}</p>
			{#each draft.entrypoint as row, index (index)}
				<div class="flex items-center gap-2">
					<Label class="sr-only" for="{fieldId}-entry-{index}">{t('editor_entrypoint_argument', { n: index + 1 })}</Label>
					<Input id="{fieldId}-entry-{index}" name="entrypoint" bind:value={draft.entrypoint[index]} maxlength={4096} spellcheck="false" aria-invalid={invalid('entrypoint')} aria-describedby={describedBy('entrypoint')} />
					<Button type="button" variant="outline" aria-label={t('editor_remove_entrypoint_argument', { n: index + 1 })} onclick={() => (draft.entrypoint = draft.entrypoint.filter((_, item) => item !== index))}>{t('common_remove')}</Button>
				</div>
			{/each}
			<Button type="button" variant="outline" disabled={draft.entrypoint.length >= 32} onclick={() => (draft.entrypoint = [...draft.entrypoint, ''])}>{t('editor_add_argument')}</Button>
			{@render fieldNotice('entrypoint')}
		</div>
		<div class="grid gap-1.5">
			<p class="text-sm font-medium">{t('editor_ports')}</p>
			<ul class="text-muted-foreground grid gap-0.5 text-sm">
				{#each PORT_ACCESS as access (access)}
					<li>{t(`editor_port_${access}_help`, { access: portAccessLabel(access) })}</li>
				{/each}
			</ul>
			{#each draft.ports as row, index (index)}
				<div class="flex flex-wrap items-center gap-2">
					<Input type="hidden" name="port_access" value={portAccess(row)} />
					<Label class="sr-only" for="{fieldId}-port-host-{index}">{t('editor_host_port', { n: index + 1 })}</Label>
					<Input id="{fieldId}-port-host-{index}" name="port_host" bind:value={draft.ports[index].host} inputmode="numeric" maxlength={5} placeholder={t('catalog_host')} aria-invalid={invalid('ports')} aria-describedby={describedBy('ports')} />
					<Label class="sr-only" for="{fieldId}-port-container-{index}">{t('editor_container_port', { n: index + 1 })}</Label>
					<Input id="{fieldId}-port-container-{index}" name="port_container" bind:value={draft.ports[index].container} inputmode="numeric" maxlength={5} placeholder={t('common_panel_container')} aria-invalid={invalid('ports')} aria-describedby={describedBy('ports')} />
					<Label class="sr-only" for="{fieldId}-port-access-{index}">{t('editor_port_access', { n: index + 1 })}</Label>
					<Select.Root type="single" bind:value={() => portAccess(row), (value) => setPortAccess(draft.ports[index], value)}>
						<Select.Trigger id="{fieldId}-port-access-{index}" class="min-w-0" aria-invalid={invalid('ports') ? true : undefined} aria-describedby={describedBy('ports')}>
							<Select.Value>{portAccessLabel(portAccess(row))}</Select.Value>
						</Select.Trigger>
						<Select.Content>
							{#each PORT_ACCESS as value (value)}
								<Select.Item {value} label={portAccessLabel(value)}>{portAccessLabel(value)}</Select.Item>
							{/each}
						</Select.Content>
					</Select.Root>
					<Button type="button" variant="outline" aria-label={t('editor_remove_port', { n: index + 1 })} onclick={() => (draft.ports = draft.ports.filter((_, item) => item !== index))}>{t('common_remove')}</Button>
				</div>
			{/each}
			<Button type="button" variant="outline" disabled={draft.ports.length >= 16} onclick={() => (draft.ports = [...draft.ports, { host: '', container: '', public: false }])}>{t('editor_add_port')}</Button>
			{@render fieldNotice('ports')}
		</div>
		<div class="grid gap-1.5">
			<p class="text-sm font-medium">{t('editor_environment')}</p>
			{#each draft.env as row, index (index)}
				{@const note = envOverrideNote(overrides, row.key)}
				{@const hints = refHints(row.value)}
				<div class="flex flex-wrap items-center gap-2">
					<Label class="sr-only" for="{fieldId}-env-key-{index}">{t('editor_env_key', { n: index + 1 })}</Label>
					<Input
						id="{fieldId}-env-key-{index}"
						name="env_key"
						bind:value={draft.env[index].key}
						maxlength={64}
						placeholder="KEY"
						spellcheck="false"
						aria-invalid={invalid('env')}
						aria-describedby={withNote(note ? `${fieldId}-env-note-${index}` : null, 'env')}
					/>
					<Label class="sr-only" for="{fieldId}-env-value-{index}">{t('editor_env_value', { n: index + 1 })}</Label>
					<Input id="{fieldId}-env-value-{index}" name="env_value" bind:value={draft.env[index].value} maxlength={4096} placeholder={t('editor_value')} spellcheck="false" aria-invalid={invalid('env')} aria-describedby={withNote(hints.length > 0 ? `${fieldId}-env-refs-${index}` : null, 'env')} />
					<Button type="button" variant="outline" aria-label={t('editor_remove_env', { n: index + 1 })} onclick={() => (draft.env = draft.env.filter((_, item) => item !== index))}>{t('common_remove')}</Button>
				</div>
				{#if linkNote != null && row.key === linkNote}
					<div id="{fieldId}-env-link" tabindex="-1" class="min-w-0 rounded-md break-words outline-none focus-visible:ring-3 focus-visible:ring-ring" data-key-link>
						<Notice tone="info">{t('envset_link_here', { key: linkNote })}</Notice>
					</div>
				{/if}
				{#if note}
					{@render overrideNote(`${fieldId}-env-note-${index}`, note)}
				{/if}
				{#if hints.length > 0}
					<ul id="{fieldId}-env-refs-{index}" class="text-muted-foreground grid gap-1 text-sm break-words">
						{#each hints as hint, hintIndex (hintIndex)}
							<li class="flex min-w-0 items-start gap-1.5">
								{#if hint.kind === 'source'}
									<InfoIcon class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
								{:else}
									<TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
								{/if}
								<span class="min-w-0">{hint.text}</span>
							</li>
						{/each}
					</ul>
				{/if}
			{/each}
			<Button type="button" variant="outline" disabled={draft.env.length >= 64} onclick={() => (draft.env = [...draft.env, { key: '', value: '' }])}>{t('editor_add_variable')}</Button>
			{@render fieldNotice('env')}
		</div>
		<EnvSourceFields
			{fieldId}
			entryName={mode === 'edit' && entry ? entry.name : null}
			bind:envSets={draft.envSets}
			bind:secrets={draft.secrets}
			{sets}
			{setsStatus}
			{setsMessage}
			{retrySets}
			{overrides}
			{invalid}
			{describedBy}
			notice={fieldNotice}
		/>
		<div class="grid gap-1.5">
			<p class="text-sm font-medium">{t('editor_volumes')}</p>
			{#each draft.volumes as row, index (index)}
				<div class="flex flex-wrap items-center gap-2">
					<Input type="hidden" name="volume_ro" value={row.readOnly ? '1' : '0'} />
					<Label class="sr-only" for="{fieldId}-volume-name-{index}">{t('editor_volume_name', { n: index + 1 })}</Label>
					<Input id="{fieldId}-volume-name-{index}" name="volume_name" bind:value={draft.volumes[index].name} maxlength={48} placeholder={t('common_name')} spellcheck="false" aria-invalid={invalid('volumes')} aria-describedby={describedBy('volumes')} />
					<Label class="sr-only" for="{fieldId}-volume-target-{index}">{t('editor_volume_target', { n: index + 1 })}</Label>
					<Input id="{fieldId}-volume-target-{index}" name="volume_target" bind:value={draft.volumes[index].target} maxlength={255} placeholder="/target" spellcheck="false" aria-invalid={invalid('volumes')} aria-describedby={describedBy('volumes')} />
					<Label class="flex items-center gap-2">
						<Checkbox checked={row.readOnly} aria-label={t('editor_volume_read_only', { n: index + 1 })} onCheckedChange={(value) => (draft.volumes[index].readOnly = value === true)} />
						{t('editor_read_only')}
					</Label>
					<Button type="button" variant="outline" aria-label={t('editor_remove_volume', { n: index + 1 })} onclick={() => (draft.volumes = draft.volumes.filter((_, item) => item !== index))}>{t('common_remove')}</Button>
				</div>
			{/each}
			<Button type="button" variant="outline" disabled={draft.volumes.length >= 8} onclick={() => (draft.volumes = [...draft.volumes, { name: '', target: '', readOnly: false }])}>{t('editor_add_volume')}</Button>
			{@render fieldNotice('volumes')}
		</div>
		<div class="grid gap-1.5">
			<p class="text-sm font-medium">{t('editor_files')}</p>
			{#if filesStatus === 'loading'}
				<p class="text-muted-foreground text-sm">{t('editor_loading_files')}</p>
			{:else if filesStatus === 'error'}
				<Notice tone="error"><MessageText text={filesMessage ?? t('editor_files_failed')} /></Notice>
				{#if retryFiles}
					<Button type="button" variant="outline" onclick={retryFiles}>{t('deploy_retry')}</Button>
				{/if}
			{:else if fileOptions.length === 0 && draft.files.length === 0}
				<p class="text-muted-foreground text-sm">{t('editor_no_files')}</p>
			{/if}
			{#each draft.files as row, index (index)}
				<div class="flex flex-wrap items-center gap-2">
					<Input type="hidden" name="file_name" value={row.file} />
					<Label class="sr-only" for="{fieldId}-file-{index}">{t('editor_file', { n: index + 1 })}</Label>
					<Select.Root type="single" bind:value={draft.files[index].file}>
						<Select.Trigger id="{fieldId}-file-{index}" class="w-full min-w-0" aria-invalid={invalid('files') ? true : undefined} aria-describedby={describedBy('files')}>
							<Select.Value placeholder={t('editor_choose_file')}>{row.file === '' ? t('editor_choose_file') : row.file}</Select.Value>
						</Select.Trigger>
						<Select.Content class="max-w-[calc(100vw-2rem)]">
							{#each optionsFor(row.file) as name (name)}
								<Select.Item
									value={name}
									label={name}
									class="h-auto max-w-full min-w-0 whitespace-normal [&>span:last-of-type]:min-w-0 [&>span:last-of-type]:shrink [&>span:last-of-type]:whitespace-normal [&>span:last-of-type]:break-all"
								>
									<span class="min-w-0 break-all whitespace-normal">{name}</span>
								</Select.Item>
							{/each}
						</Select.Content>
					</Select.Root>
					<Label class="sr-only" for="{fieldId}-file-target-{index}">{t('editor_file_target', { n: index + 1 })}</Label>
					<Input id="{fieldId}-file-target-{index}" name="file_target" bind:value={draft.files[index].target} maxlength={255} placeholder="/target" spellcheck="false" aria-invalid={invalid('files')} aria-describedby={describedBy('files')} />
					<Button type="button" variant="outline" aria-label={t('editor_remove_file', { n: index + 1 })} onclick={() => (draft.files = draft.files.filter((_, item) => item !== index))}>{t('common_remove')}</Button>
				</div>
			{/each}
			<Button type="button" variant="outline" disabled={draft.files.length >= 16} onclick={() => (draft.files = [...draft.files, { file: '', target: '' }])}>{t('editor_add_file')}</Button>
			{@render fieldNotice('files')}
		</div>
		{#if draft.workload === 'service'}
			<Label class="grid gap-1.5" for="{fieldId}-restart">
				{t('editor_restart')}
				<Select.Root type="single" name="restart" bind:value={draft.restart}>
					<Select.Trigger id="{fieldId}-restart" class="w-full min-w-0" aria-invalid={invalid('restart') ? true : undefined} aria-describedby={describedBy('restart')}>
						<Select.Value>{draft.restart}</Select.Value>
					</Select.Trigger>
					<Select.Content>
						{#each RESTARTS as value (value)}
							<Select.Item {value} label={value}>{value}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</Label>
			{@render fieldNotice('restart')}
			<Label class="grid gap-1.5" for="{fieldId}-healthy">
				{t('editor_healthy_after')}
				<Input id="{fieldId}-healthy" name="healthy_after_sec" bind:value={draft.healthyAfter} inputmode="numeric" maxlength={3} placeholder="30" aria-invalid={invalid('healthy_after_sec')} aria-describedby={describedBy('healthy_after_sec')} />
			</Label>
			{@render fieldNotice('healthy_after_sec')}
			<div class="grid gap-3" role="group" aria-label={t('editor_docker_check')}>
				<p class="text-sm font-medium">{t('editor_docker_check')}</p>
				<p id="{fieldId}-health-test-hint" class="text-muted-foreground text-sm">{t('editor_docker_check_help')}</p>
				<Label class="grid gap-1.5" for="{fieldId}-health-test">
					{t('editor_command')}
					<Textarea
						id="{fieldId}-health-test"
						name="health_test"
						bind:value={draft.healthTest}
						rows={4}
						class="field-sizing-fixed"
						spellcheck="false"
						autocomplete="off"
						aria-invalid={invalid('healthcheck') ? true : undefined}
						aria-describedby={healthTestDescribedBy()}
					/>
				</Label>
				{@render fieldNotice('healthcheck')}
				<Label class="grid gap-1.5" for="{fieldId}-health-interval">
					{t('editor_interval')}
					<Input
						id="{fieldId}-health-interval"
						name="health_interval"
						type="number"
						min={5}
						max={300}
						bind:value={
							() => (draft.healthInterval === '' ? null : Number(draft.healthInterval)),
							(next) => (draft.healthInterval = next == null || Number.isNaN(next) ? '' : String(next))
						}
						placeholder="30"
						aria-invalid={invalid('healthcheck.interval_sec')}
						aria-describedby={describedBy('healthcheck.interval_sec')}
					/>
				</Label>
				{@render fieldNotice('healthcheck.interval_sec')}
				<Label class="grid gap-1.5" for="{fieldId}-health-timeout">
					{t('editor_timeout')}
					<Input
						id="{fieldId}-health-timeout"
						name="health_timeout"
						type="number"
						min={1}
						max={60}
						bind:value={
							() => (draft.healthTimeout === '' ? null : Number(draft.healthTimeout)),
							(next) => (draft.healthTimeout = next == null || Number.isNaN(next) ? '' : String(next))
						}
						placeholder="5"
						aria-invalid={invalid('healthcheck.timeout_sec')}
						aria-describedby={describedBy('healthcheck.timeout_sec')}
					/>
				</Label>
				{@render fieldNotice('healthcheck.timeout_sec')}
				<Label class="grid gap-1.5" for="{fieldId}-health-retries">
					{t('editor_retries')}
					<Input
						id="{fieldId}-health-retries"
						name="health_retries"
						type="number"
						min={1}
						max={10}
						bind:value={
							() => (draft.healthRetries === '' ? null : Number(draft.healthRetries)),
							(next) => (draft.healthRetries = next == null || Number.isNaN(next) ? '' : String(next))
						}
						placeholder="3"
						aria-invalid={invalid('healthcheck.retries')}
						aria-describedby={describedBy('healthcheck.retries')}
					/>
				</Label>
				{@render fieldNotice('healthcheck.retries')}
				<Label class="grid gap-1.5" for="{fieldId}-health-start">
					{t('editor_start_period')}
					<Input
						id="{fieldId}-health-start"
						name="health_start"
						type="number"
						min={0}
						max={600}
						bind:value={
							() => (draft.healthStart === '' ? null : Number(draft.healthStart)),
							(next) => (draft.healthStart = next == null || Number.isNaN(next) ? '' : String(next))
						}
						placeholder="0"
						aria-invalid={invalid('healthcheck.start_period_sec')}
						aria-describedby={describedBy('healthcheck.start_period_sec')}
					/>
				</Label>
				{@render fieldNotice('healthcheck.start_period_sec')}
			</div>
			<div class="grid gap-3" role="group" aria-label={t('editor_when_fails')}>
				<p class="text-sm font-medium">{t('editor_when_fails')}</p>
				<Label class="grid gap-1.5" for="{fieldId}-on-deploy-failure">
					{t('editor_if_deploy_fails')}
					<Select.Root type="single" name="health_on_deploy_failure" bind:value={draft.healthOnDeployFailure}>
						<Select.Trigger
							id="{fieldId}-on-deploy-failure"
							class="w-full min-w-0"
							aria-invalid={invalid('health_policy.on_deploy_failure') ? true : undefined}
							aria-describedby={describedBy('health_policy.on_deploy_failure')}
						>
							<Select.Value>{t(DEPLOY_FAILURE_LABELS[draft.healthOnDeployFailure])}</Select.Value>
						</Select.Trigger>
						<Select.Content>
							<Select.Item value="rollback" label={t('editor_roll_back')}>{t('editor_roll_back')}</Select.Item>
							<Select.Item value="stop" label={t('editor_stop')}>{t('editor_stop')}</Select.Item>
							<Select.Item value="keep" label={t('editor_keep')}>{t('editor_keep')}</Select.Item>
						</Select.Content>
					</Select.Root>
				</Label>
				{@render fieldNotice('health_policy.on_deploy_failure')}
				<Label class="grid gap-1.5" for="{fieldId}-on-unhealthy">
					{t('editor_if_unhealthy')}
					<Select.Root type="single" name="health_on_unhealthy" bind:value={draft.healthOnUnhealthy}>
						<Select.Trigger
							id="{fieldId}-on-unhealthy"
							class="w-full min-w-0"
							aria-invalid={invalid('health_policy.on_unhealthy') ? true : undefined}
							aria-describedby={unhealthyDescribedBy()}
						>
							<Select.Value>{t(UNHEALTHY_LABELS[draft.healthOnUnhealthy])}</Select.Value>
						</Select.Trigger>
						<Select.Content>
							<Select.Item value="none" label={t('editor_nothing')}>{t('editor_nothing')}</Select.Item>
							<Select.Item value="restart" label={t('editor_do_restart')}>{t('editor_do_restart')}</Select.Item>
							<Select.Item value="rollback" label={t('editor_roll_back')}>{t('editor_roll_back')}</Select.Item>
						</Select.Content>
					</Select.Root>
				</Label>
				{#if draft.healthOnUnhealthy !== 'none'}
					<p id="{fieldId}-unhealthy-hint" class="text-muted-foreground text-sm">
						{draft.healthTest.split('\n').every((line) => line === '')
							? t('editor_uses_image_check')
							: t('editor_uses_command_check')}
					</p>
				{/if}
				{@render fieldNotice('health_policy.on_unhealthy')}
				{#each draft.healthKeepKeys as key (key)}
					<Input type="hidden" name="health_keep_key" value={key} />
				{/each}
				<!-- Posted with any action so a refused save keeps them; read only under Do nothing. -->
				{#if draft.healthKeepKeys.includes('unhealthy_after_sec')}
					<Input type="hidden" name="health_stored_unhealthy_after_sec" value={draft.healthStored.unhealthyAfter} />
				{/if}
				{#if draft.healthKeepKeys.includes('max_actions_per_hour')}
					<Input type="hidden" name="health_stored_max_actions_per_hour" value={draft.healthStored.maxActions} />
				{/if}
				{#if draft.healthOnUnhealthy !== 'none'}
					<Label class="grid gap-1.5" for="{fieldId}-unhealthy-after">
						{t('editor_unhealthy_for')}
						<Input
							id="{fieldId}-unhealthy-after"
							name="health_unhealthy_after_sec"
							type="number"
							min={15}
							max={600}
							bind:value={
								() => (draft.healthUnhealthyAfter === '' ? null : Number(draft.healthUnhealthyAfter)),
								(next) => (draft.healthUnhealthyAfter = next == null || Number.isNaN(next) ? '' : String(next))
							}
							placeholder={String(HEALTH_POLICY_DEFAULTS.unhealthy_after_sec)}
							aria-invalid={invalid('health_policy.unhealthy_after_sec')}
							aria-describedby={describedBy('health_policy.unhealthy_after_sec')}
						/>
					</Label>
					{@render fieldNotice('health_policy.unhealthy_after_sec')}
					<Label class="grid gap-1.5" for="{fieldId}-max-actions">
						{t('editor_max_actions')}
						<Input
							id="{fieldId}-max-actions"
							name="health_max_actions_per_hour"
							type="number"
							min={1}
							max={10}
							bind:value={
								() => (draft.healthMaxActions === '' ? null : Number(draft.healthMaxActions)),
								(next) => (draft.healthMaxActions = next == null || Number.isNaN(next) ? '' : String(next))
							}
							placeholder={String(HEALTH_POLICY_DEFAULTS.max_actions_per_hour)}
							aria-invalid={invalid('health_policy.max_actions_per_hour')}
							aria-describedby={describedBy('health_policy.max_actions_per_hour')}
						/>
					</Label>
					{@render fieldNotice('health_policy.max_actions_per_hour')}
				{/if}
			</div>
		{:else}
			<Input type="hidden" name="restart" value="no" />
			<Label class="grid gap-1.5" for="{fieldId}-timeout">
				{t('editor_timeout')}
				<Input id="{fieldId}-timeout" name="timeout_sec" bind:value={draft.timeoutSec} inputmode="numeric" maxlength={4} placeholder="600" aria-invalid={invalid('timeout_sec')} aria-describedby={describedBy('timeout_sec')} />
			</Label>
			{@render fieldNotice('timeout_sec')}
		{/if}
		<div class="grid gap-3" role="group" aria-label={t('editor_logs')}>
			<p class="text-sm font-medium">{t('editor_logs')}</p>
			<p class="text-muted-foreground text-sm">{t('editor_logs_help', { size: DEFAULT_LOG_SIZE_MB, files: DEFAULT_LOG_FILES })}</p>
			<Label class="grid gap-1.5" for="{fieldId}-log-size">
				{t('editor_log_size')}
				<Input
					id="{fieldId}-log-size"
					name="log_max_size_mb"
					type="number"
					min={1}
					max={100}
					bind:value={
						() => (draft.logMaxSizeMb === '' ? null : Number(draft.logMaxSizeMb)),
						(next) => (draft.logMaxSizeMb = next == null || Number.isNaN(next) ? '' : String(next))
					}
					placeholder={String(DEFAULT_LOG_SIZE_MB)}
					aria-invalid={invalid('logging.max_size_mb')}
					aria-describedby={describedBy('logging.max_size_mb')}
				/>
			</Label>
			{@render fieldNotice('logging.max_size_mb')}
			<Label class="grid gap-1.5" for="{fieldId}-log-files">
				{t('editor_log_files')}
				<Input
					id="{fieldId}-log-files"
					name="log_max_files"
					type="number"
					min={1}
					max={10}
					bind:value={
						() => (draft.logMaxFiles === '' ? null : Number(draft.logMaxFiles)),
						(next) => (draft.logMaxFiles = next == null || Number.isNaN(next) ? '' : String(next))
					}
					placeholder={String(DEFAULT_LOG_FILES)}
					aria-invalid={invalid('logging.max_files')}
					aria-describedby={describedBy('logging.max_files')}
				/>
			</Label>
			{@render fieldNotice('logging.max_files')}
		</div>
		<Label class="grid gap-1.5" for="{fieldId}-user">
			{t('editor_user')}
			<Input id="{fieldId}-user" name="user" bind:value={draft.user} maxlength={64} autocomplete="off" spellcheck="false" aria-invalid={invalid('user')} aria-describedby={describedBy('user')} />
		</Label>
		{@render fieldNotice('user')}
		<Label class="grid gap-1.5" for="{fieldId}-memory">
			{t('editor_memory')}
			<Input id="{fieldId}-memory" name="memory_mb" bind:value={draft.memoryMb} inputmode="numeric" maxlength={5} placeholder={t('editor_suggested', { value: SUGGESTED_MEMORY_MB })} aria-invalid={invalid('memory_mb')} aria-describedby={describedBy('memory_mb')} />
		</Label>
		{@render fieldNotice('memory_mb')}
		{#if draft.network === 'host'}
			<!-- api-v1 v1.50: set over MCP or the API; posted back unchanged so an edit keeps it. -->
			<Input type="hidden" name="network" value="host" />
			<p class="text-sm" data-image-network="host">
				<span class="font-medium">{t('editor_network')}</span> {t('editor_network_host')}
			</p>
		{/if}
		<div class="grid gap-1.5" role="group" aria-labelledby="{fieldId}-networks-label" aria-describedby={networksDescribedBy()}>
			<p id="{fieldId}-networks-label" class="text-sm font-medium">{t('editor_networks')}</p>
			<!-- The chosen names, posted as the comma-separated field the server reads. -->
			<Input type="hidden" name="networks" value={draft.networks} />
			{#each networkOptions as choice (choice.name)}
				{@const checked = chosenNetworks.includes(choice.name)}
				{@const off = !checked && networksFull}
				<Label class="flex min-w-0 items-start gap-2 font-normal {off ? 'text-muted-foreground opacity-60' : ''}" data-network-choice={choice.name}>
					<Checkbox
						id="{fieldId}-network-{choice.name}"
						{checked}
						disabled={off}
						aria-invalid={invalid('networks')}
						onCheckedChange={(value) => (draft.networks = toggleNetwork(draft.networks, choice.name, value === true))}
					/>
					<span class="grid min-w-0 gap-0.5">
						<span class="font-mono break-all">{choice.name}</span>
						<span class="text-muted-foreground text-xs break-words">{choice.open ? t('editor_network_open_on', { hosts: choice.where.join(t('common_list_separator')) }) : t('editor_network_not_open')}</span>
					</span>
				</Label>
			{/each}
			<!-- Always present, so the limit line is announced when it appears. -->
			<p class="text-muted-foreground text-sm" aria-live="polite" data-networks-limit>{networksFull ? networksLimitText(SHARED_NETWORKS_MAX) : ''}</p>
			{#if hostsIncomplete}
				<div class="grid gap-1.5">
					<Label for="{fieldId}-network-by-name">{t('editor_add_by_name')}</Label>
					<div class="flex min-w-0 flex-wrap items-center gap-2">
						<Input
							id="{fieldId}-network-by-name"
							class="w-48"
							bind:value={networkByName}
							maxlength={32}
							autocomplete="off"
							spellcheck="false"
							placeholder="shared-net"
							aria-invalid={networkByNameError ? true : undefined}
							aria-describedby={networkByNameError ? `${fieldId}-network-by-name-error` : undefined}
							oninput={() => (networkByNameError = null)}
							onkeydown={(event) => {
								if (event.key === 'Enter') {
									event.preventDefault();
									addNetwork();
								}
							}}
						/>
						<Button type="button" variant="outline" size="sm" onclick={addNetwork}>{t('editor_add')}</Button>
					</div>
					{#if networkByNameError}
						<p id="{fieldId}-network-by-name-error" class="text-destructive text-sm break-words">{networkByNameError}</p>
					{/if}
				</div>
			{/if}
		</div>
		<div id="{fieldId}-networks-hint" class="text-muted-foreground grid gap-1 text-sm">
			<p class="break-words">{t('editor_networks_help', { max: SHARED_NETWORKS_MAX })}</p>
			<p class="break-words">{t('editor_networks_name', { container: containerName })}</p>
			{#if openNetworks.length === 0}
				<p class="break-words">{hostsIncomplete ? t('editor_networks_none_read') : t('editor_networks_none')}</p>
			{/if}
			{#if hostsIncomplete}
				<p class="break-words">{t('editor_networks_partial')}</p>
			{/if}
		</div>
		{@render fieldNotice('networks')}
		<div class="grid gap-1.5">
			<p class="text-sm font-medium">docker run</p>
			<pre class="bg-muted max-h-40 overflow-auto rounded-lg p-2 font-mono text-xs whitespace-pre-wrap" aria-label={t('editor_run_preview')}>{previewLine}</pre>
		</div>
		{#if message && field == null}
			<div id="{fieldId}-error" tabindex="-1" class="max-w-full min-w-0 break-words focus-visible:ring-3 focus-visible:ring-ring">
				<Notice tone="error"><MessageText text={message} /></Notice>
			</div>
		{/if}
	</div>
	<!-- Pinned below the scrolling fields, so Save is reachable without scrolling to the end. -->
	<Sheet.Footer class="bg-popover flex-row flex-wrap items-center border-t">
		<Button type="submit">{mode === 'create' ? t('common_create') : t('common_save')}</Button>
		{#if cancel}
			{@render cancel()}
		{/if}
	</Sheet.Footer>
</form>
{#if tagsAction}
	<ImageLookupPost bind:this={tagsPost} action={tagsAction} onResult={(repo, data) => lookup.takeTags(repo, (data.catalogImageTags as ImageTagsResult | undefined) ?? null)} />
{/if}
{#if digestAction}
	<ImageLookupPost bind:this={digestPost} action={digestAction} onResult={takeDigest} />
{/if}
<ImageLookupPost bind:this={accessPost} action={accessAction} onResult={takeAccess} />
