<script lang="ts">
	import { browser } from '$app/environment';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { untrack } from 'svelte';
	import { CATALOG_DEPLOY_PARAM, deployLogRequest, withoutDeployLog } from '$lib/deploy-log';
	import { CATALOG_KEY_PARAM, savedKeyRequest, withoutSavedKey } from '$lib/saved-value-link';
	import { DataTable, searchRows, type Column } from '@more-than-code/product-kit-web/data-table';
	import { FilterBar } from '@more-than-code/product-kit-web/filter-bar';
	import { t } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Label } from '@more-than-code/product-kit-web/label';
	import * as Select from '@more-than-code/product-kit-web/select';
	import type { CatalogEntry, Host, Member, ProbeView, ProjectServiceRow, ServiceRuntime } from '$lib/api-types';
	import {
		catalogKindInfo,
		catalogKindOptions,
		LAST_DEPLOYED_SORT,
		lastDeployedValue,
		programRunBlockReason
	} from '$lib/catalog';
	import {
		CATALOG_CELL,
		catalogEmptyText,
		catalogRows,
		chosenHost,
		copySearchText,
		copyState,
		copySummary,
		hostChoices,
		type CopyState,
		rowsOnHost,
		STATUS_READ_LIMIT,
		type CatalogRow
	} from '$lib/catalog-copies';
	import { formatLatency, notAvailable } from '$lib/format';
	import type { Job } from '$lib/jobs';
	import { serviceDomId } from '$lib/host-view';
	import {
		canOpen,
		forcedNames,
		isEntryOpen,
		NO_CHOICES,
		openReducer,
		readOpen,
		visitStorage,
		writeOpen,
		type OpenAction,
		type OpenState
	} from '$lib/catalog-open';
	import { catalogEntryMenuId } from '$lib/row-menu';
	import { BUILT_IN_KIND, BUILT_INS, builtInColumns, builtInInsideFound, builtInName, isBuiltIn, isJobs, projectJobsRows, webServerRow, type BuiltInRow } from '$lib/built-in';
	import type {
		CatalogEditorState,
		CatalogRunState,
		ImageDeployState,
		ImageEditorState
	} from '$lib/project-action';
	import {
		entryRef,
		ownerEntry,
		serviceControls,
		UNKNOWN_RUNTIME,
		type NotRunningPair,
		type ServiceControls
	} from '$lib/service-actions';
	import { serviceLabel } from '$lib/service-label';
	import {
		CATALOG_LOGS_PARAM,
		dropServiceLogs,
		serviceFilterKey,
		serviceLogsEntry,
		serviceLogsMissingNote,
		serviceLogsRow,
		serviceLogsStep
	} from '$lib/service-view';
	import { CATALOG_PAGE_SIZE, catalogDefaultSort, catalogKindFilter, catalogShownRows, catalogView, rowPageOf } from '$lib/catalog-table';
	import { CATALOG_TABLE_ID, readSearch } from '$lib/table';
	import { tableUrl } from '$lib/table-url';
	import { timeZoneSource } from '$lib/time-zone';
	import { actionUrlFrom } from '$lib/url';
	import BuiltInEntryCell from './BuiltInEntryCell.svelte';
	import BuiltInJobs from './BuiltInJobs.svelte';
	import BuiltInLines from './BuiltInLines.svelte';
	import type { SwitchProject } from '$lib/components/BuiltInSwitch.svelte';
	import ServicesTable from './ServicesTable.svelte';
	import CatalogEntryActions from './CatalogEntryActions.svelte';
	import CatalogEntryCell from './CatalogEntryCell.svelte';
	import CatalogPermissions from './CatalogPermissions.svelte';
	import { toastCloned } from '$lib/success-toast';

	let {
		canOwner,
		canAdmin = false,
		entries,
		omitted,
		truncated,
		message,
		hosts,
		builtInHosts = null,
		jobs = null,
		project = null,
		canOrgAdmin = false,
		members,
		editor = null,
		imageEditor = null,
		imageDeploy = null,
		onImageSaved,
		projectId = '',
		projectSlug = null,
		hostsIncomplete = false,
		copies = {},
		copiesComplete = true,
		copiesOmitted = 0,
		copiesMessage = null,
		copiesCapped = false,
		statusCapped = false,
		initialOpen = [],
		notRunning = [],
		notRunningKnown = true,
		serviceStates = null,
		runResult = null,
		probe = null,
		probeServiceId = null,
		editorProbe = false,
		renameServiceId = null,
		typedName = null,
		healthServiceId = null,
		healthField = null,
		healthIndex = null,
		healthMessage = null,
		probeIndex = null,
		probeMessage = null,
		onHealthSaved
	}: {
		canOwner: boolean;
		canAdmin?: boolean;
		entries: CatalogEntry[];
		omitted: number;
		truncated: boolean;
		message: string | null;
		hosts: Host[];
		/** The hosts as last read, for Deploybot's own services. Null: the page lists none (the public demo). */
		builtInHosts?: Host[] | null;
		/** Deploybot's own jobs in this project. Null: they could not be read. */
		jobs?: Job[] | null;
		/** The project with its switches of the built-in services. Without it the page offers none. */
		project?: SwitchProject | null;
		/** May deploy a built-in service: an owner or admin of the organization. */
		canOrgAdmin?: boolean;
		members: Member[];
		editor?: CatalogEditorState | null;
		imageEditor?: ImageEditorState | null;
		imageDeploy?: ImageDeployState | null;
		onImageSaved?: (name: string) => void;
		/** Copies of other projects never match it; also the Deploy drawer's "View logs" link. */
		projectId?: string;
		/** For the shared-network hints and block reasons. */
		projectSlug?: string | null;
		/** The host list was truncated or could not be read (the shared networks hint says so). */
		hostsIncomplete?: boolean;
		/** Running copies by entry name, in host-name order. */
		copies?: Record<string, ProjectServiceRow[]>;
		/** False when the copies could not be read: no entry then says it is not deployed. */
		copiesComplete?: boolean;
		copiesOmitted?: number;
		copiesMessage?: string | null;
		/** More running copies than the page reads. */
		copiesCapped?: boolean;
		/** More container copies than the status read cap: the rest show an unknown state. */
		statusCapped?: boolean;
		/**
		 * Entries open on the first render, before the browser's stored choices are read (the server has no
		 * per-tab storage). The page passes none; tests use it to render open entries.
		 */
		initialOpen?: string[];
		/** Programs that never ran on a host that can run them. */
		notRunning?: NotRunningPair[];
		notRunningKnown?: boolean;
		/** Streamed container states by service id (see the load). Copies without one show "checking…". */
		serviceStates?: Promise<Record<string, ServiceRuntime>> | Record<string, ServiceRuntime> | null;
		/** The last start, stop, restart or logs action posted from this tab. */
		runResult?: CatalogRunState | null;
		probe?: ProbeView | null;
		probeServiceId?: string | null;
		editorProbe?: boolean;
		renameServiceId?: string | null;
		typedName?: string | null;
		healthServiceId?: string | null;
		healthField?: string | null;
		healthIndex?: number | null;
		healthMessage?: string | null;
		probeIndex?: number | null;
		probeMessage?: string | null;
		onHealthSaved?: (serviceId: string) => void;
	} = $props();

	// Search, sort, page and the Kind and Host filters in the URL: `catalog.q`, `.sort`, `.dir`, `.page`, `.kind`, `.host`.
	const table = tableUrl(CATALOG_TABLE_ID, { kind: '', host: '' });

	// Below sm only Name and the actions show; the kit table keeps its table layout (`stack={false}`).
	const columns = $derived<Column<CatalogRow>[]>([
		{
			key: 'name',
			label: t('catalog_name_column'),
			sortable: true,
			value: (row) => row.entry.name,
			// A copy's host or label finds its entry, which is then shown with all its copies.
			searchValue: (row) => `${row.entry.name}\n${copySearchText(row)}`,
			class: CATALOG_CELL.name
		},
		{
			key: 'kind',
			label: t('catalog_kind'),
			sortable: true,
			// Program, Service, Job, then by name.
			value: (row) => `${catalogKindInfo(row.entry).order}:${row.entry.name}`,
			searchValue: (row) => catalogKindInfo(row.entry).label,
			hideBelowSm: true,
			class: CATALOG_CELL.kind
		},
		{ key: 'command', label: t('catalog_command'), sortable: true, hideBelowSm: true, value: (row) => row.entry.command_display, class: CATALOG_CELL.command },
		// The copies' summary: not sortable (it changes as the states stream in).
		{ key: 'services', label: t('catalog_services'), hideBelowSm: true, class: CATALOG_CELL.services },
		{
			key: LAST_DEPLOYED_SORT,
			label: t('catalog_last_deployed'),
			sortable: true,
			searchable: false,
			hideBelowSm: true,
			firstDir: 'desc',
			value: (row) => lastDeployedValue(row.entry),
			class: CATALOG_CELL.lastDeployed
		},
		{ key: 'actions', label: t('common_actions'), srLabel: true, class: CATALOG_CELL.actions }
	]);

	const defaultSort = $derived(catalogDefaultSort(entries));

	const zones = timeZoneSource();
	/** One clock for every row, read again whenever the entries reload. */
	const now = $derived.by(() => {
		void entries;
		return Date.now();
	});

	// The entry whose Permissions drawer is open. Opening reads its grants on demand; nothing navigates.
	let permissionsName = $state<string | null>(null);
	// Each opening gets its own drawer. A drawer that finishes closing after a newer opening leaves that one alone.
	let permissionsOpening = $state(0);

	function openPermissions(name: string) {
		permissionsName = name;
		permissionsOpening += 1;
	}

	function permissionsClosed(opening: number) {
		if (opening === permissionsOpening) permissionsName = null;
	}
	// After a clone (api-v1 v1.66) the new entry's Edit dialog opens, so its ports and the rest can change before
	// the first deploy. The reload that shows the new entry ran before the clone dialog closed.
	let cloneEdit = $state<{ name: string; request: number }>({ name: '', request: 0 });
	const cloneTaken = $derived(entries.map((item) => item.name));

	function cloned(source: string, name: string) {
		toastCloned(source, name);
		cloneEdit = { name, request: cloneEdit.request + 1 };
	}

	/** The new entry's row opened its Edit dialog: forget the request, so a later remount of that row does not reopen it. */
	function cloneEditUsed() {
		cloneEdit = { name: '', request: cloneEdit.request };
	}
	const permissionEntry = $derived(permissionsName ? (entries.find((item) => item.name === permissionsName) ?? null) : null);

	// Host filter (`catalog.host`): hosts with deploy access. Anything else is ignored with a notice.
	const serviceHosts = $derived(hostChoices(hosts));
	const hostFilter = $derived(chosenHost(table.values.host || null, serviceHosts));
	const selectedHost = $derived(hostFilter.hostId);
	const hostChosen = $derived(selectedHost != null);
	const hostNotice = $derived(hostFilter.notice);
	const hostValue = $derived(hostChosen && selectedHost ? selectedHost : 'all');
	const hostLabel = $derived(
		serviceHosts.find((host) => host.id === hostValue)?.name ?? t('catalog_all_hosts')
	);

	// Kind filter (`catalog.kind`): Programs, Services or Jobs. Anything else is ignored.
	const kindValue = $derived(catalogKindFilter(table.values.kind) ?? 'all');
	const kindOptions = $derived([...catalogKindOptions(), ...(builtInHosts ? [{ value: BUILT_IN_KIND, label: t('builtin_kind') }] : [])]);
	const kindLabel = $derived(kindOptions.find((option) => option.value === kindValue)?.label ?? t('catalog_all_kinds'));
	const searchText = $derived(readSearch(table.values.q));

	const refs = $derived(entries.map(entryRef).filter((entry) => entry.my_actions.length > 0));
	const rows = $derived(rowsOnHost(catalogRows(entries, copies, notRunning), selectedHost));
	/** The rows the search and the Kind filter leave, which the table sorts and pages. */
	const shownRows = $derived(catalogShownRows(rows, columns, searchText, kindValue === 'all' ? null : kindValue));
	/** Deploybot's own services: the hosts this project may use, or the chosen one. A project without hosts still sees them. */
	const builtInRows = $derived.by<BuiltInRow[]>(() => {
		if (!builtInHosts) return [];
		const usable = hostChoices(builtInHosts);
		const row = webServerRow(selectedHost ? usable.filter((host) => host.id === selectedHost) : usable);
		return [...(selectedHost && row.lines.length === 0 ? [] : [row]), ...projectJobsRows(projectId, jobs, selectedHost)];
	});
	/** A built-in row's value in a sortable column. It has no Last deployed, so the default order puts it last. */
	const tableColumns = $derived(
		builtInColumns(columns, (key, row) => (key === 'name' ? builtInName(row.builtIn) : key === 'kind' ? `9:${t('builtin_kind')}` : null))
	);
	const switchOf = (row: BuiltInRow) => project?.built_in?.[BUILT_INS[row.builtIn].switch] ?? null;
	const shownBuiltIns = $derived(kindValue === 'all' || kindValue === BUILT_IN_KIND ? searchRows(builtInRows, tableColumns, searchText) : []);
	const tableRows = $derived<(CatalogRow | BuiltInRow)[]>([...shownRows, ...shownBuiltIns]);
	/** Sorted as the table sorts them, and the page on view. */
	const view = $derived(catalogView(tableRows, tableColumns, table.sort, defaultSort, table.page));

	const allCopies = $derived(Object.values(copies).flat());

	/**
	 * Last resolved states and the load they came from. A reload keeps them until the new read answers, so
	 * open dialogs stay put; a copy missing from them while the new read is pending shows a spinner.
	 */
	let states = $state<Record<string, ServiceRuntime> | null>(null);
	let statesFrom = $state.raw<unknown>(undefined);
	const statesPending = $derived(statesFrom !== serviceStates);
	/** One polite line for screen readers when the states have been read. */
	let statesRead = $state(false);

	$effect(() => {
		const source = serviceStates;
		let live = true;
		const settle = (value: Record<string, ServiceRuntime>) => {
			if (!live) return;
			states = value;
			statesFrom = source;
			if (Object.keys(value).length > 0) statesRead = true;
		};
		Promise.resolve(source ?? {}).then(settle, () => settle({}));
		return () => {
			live = false;
		};
	});

	/** The copy's state: from the row, or the streamed read once it answers. Null while still reading. */
	function runtimeOf(copy: ProjectServiceRow): ServiceRuntime | null {
		const known = copy.runtime ?? states?.[copy.id];
		if (known) return known;
		return statesPending ? null : UNKNOWN_RUNTIME;
	}

	/** Null: no actions (no grant on the entry). 'checking': its container state is still being read. */
	function controlsFor(copy: ProjectServiceRow): ServiceControls | 'checking' | null {
		const entry = ownerEntry(copy, projectId, refs);
		if (entry == null) return null;
		const runtime = runtimeOf(copy);
		if (runtime == null) return 'checking';
		const host = entry.kind === 'program' ? hosts.find((item) => item.id === copy.host_id) : undefined;
		return serviceControls(entry, copy.host_status, runtime, host ? programRunBlockReason(host, entry.secrets) : null);
	}

	/** The copy's badge word. A copy of an entry without a grant has no state read (`undefined`). */
	function copyStateOf(copy: ProjectServiceRow): CopyState {
		const read = ownerEntry(copy, projectId, refs) != null;
		return copyState(copy, read ? runtimeOf(copy) : (copy.runtime ?? undefined));
	}

	// Which entries are open (collapsed by default). The user's own choices are kept for the visit (per-tab
	// storage, per project); entries a filter or the "View logs" link opens are derived, never stored.
	let choices = $state.raw<OpenState>(untrack(() => openReducer(NO_CHOICES, { type: 'expand', names: initialOpen })));
	let storageRead = false;
	let choiceFilters = untrack(() => serviceFilterKey(page.url.searchParams));
	const entryNames = $derived(new Set([...entries.map((entry) => entry.name), ...builtInRows.map((row) => row.id)]));

	function dispatch(action: OpenAction) {
		choices = openReducer(choices, action);
		writeOpen(visitStorage(), projectId, choices.open, entryNames);
	}

	$effect(() => {
		if (!browser || storageRead) return;
		storageRead = true;
		untrack(() => (choices = openReducer(choices, { type: 'restore', stored: readOpen(visitStorage(), projectId) })));
	});

	// A new search, host or Kind filter forgets which filter-opened entries the user closed.
	$effect(() => {
		const key = filterKey;
		if (key === choiceFilters) return;
		choiceFilters = key;
		untrack(() => (choices = openReducer(choices, { type: 'filters-changed' })));
	});

	// A `catalog.deploy` link (the bell, api-v1 v1.67): open that entry's Deploy drawer on the deploy's log. The
	// param stays while the drawer is open, so a reload opens it again; closing the drawer drops it.
	const deployLink = $derived(deployLogRequest(page.url.searchParams));

	function deployLogClosed() {
		if (!browser || page.url.searchParams.get(CATALOG_DEPLOY_PARAM) == null) return;
		void goto(withoutDeployLog(page.url), { replaceState: true, keepFocus: true, noScroll: true });
	}

	// A `catalog.key` link (the fill page after a save, DD 8vxp): open that entry's Edit drawer on the key, as above.
	const keyLink = $derived(savedKeyRequest(page.url.searchParams));

	function keyLinkClosed() {
		if (!browser || page.url.searchParams.get(CATALOG_KEY_PARAM) == null) return;
		void goto(withoutSavedKey(page.url), { replaceState: true, keepFocus: true, noScroll: true });
	}

	// The Deploy drawer's "View logs" link (`catalog.logs`): highlight that copy and open its Logs once.
	const logsEntry = $derived(serviceLogsEntry(page.url.searchParams.get(CATALOG_LOGS_PARAM)));
	/**
	 * The navigation whose link was used: the copy was found and its controls were read. A new navigation
	 * (even to the same link) gives a new one.
	 */
	let logsUsedOn = $state.raw<URL | null>(null);
	const logsDone = $derived(logsUsedOn === page.url);
	/** The highlighted copy and the filters it was chosen under. A new search, host, page or Kind drops it. */
	let selected = $state<{ id: string; filters: string } | null>(null);
	const filterKey = $derived(serviceFilterKey(page.url.searchParams));
	let dropTimer: ReturnType<typeof setTimeout> | null = null;
	const logsRequest = $derived(
		!logsDone && logsEntry != null && hostChosen && selectedHost ? { entry: logsEntry, hostId: selectedHost } : null
	);
	const logsTarget = $derived(logsRequest ? serviceLogsRow(allCopies, logsRequest, projectId) : null);

	const forced = $derived(
		new Set([
			...forcedNames(rows, searchText, hostChosen, logsTarget?.catalog_entry ?? null),
			...builtInRows.filter((row) => hostChosen || builtInInsideFound(row, searchText)).map((row) => row.id)
		])
	);

	function isOpenEntry(name: string): boolean {
		return isEntryOpen(choices, name, forced);
	}

	/** The name a row's open state is kept under. A built-in id has a colon, which no entry's name can have. */
	const openName = (row: CatalogRow | BuiltInRow) => (isBuiltIn(row) ? row.id : row.entry.name);
	const rowId = (row: CatalogRow | BuiltInRow) => (isBuiltIn(row) ? row.id : row.entry.id);
	const canOpenRow = (row: CatalogRow | BuiltInRow) => (isBuiltIn(row) ? isJobs(row) || row.lines.length > 0 : canOpen(row));

	/** The open entries, by row key, for the kit table. */
	const expanded = $derived(new Set([...rows, ...builtInRows].filter((row) => canOpenRow(row) && isOpenEntry(openName(row))).map(rowId)));

	// Expand all / Collapse all act on the entries on view (search, Kind filter, host filter and page).
	const shownNames = $derived(view.rows.filter(canOpenRow).map(openName));
	const allOpen = $derived(shownNames.length > 0 && shownNames.every((name) => isOpenEntry(name)));

	function toggleAll() {
		dispatch({ type: allOpen ? 'collapse' : 'expand', names: shownNames });
	}

	/** The table page that shows the target's entry (null when the Kind filter or the search hides it). */
	const logsPage = $derived(
		logsTarget
			? { page: rowPageOf(view.sorted, (row) => !isBuiltIn(row) && row.copies.some((copy) => copy.id === logsTarget.id), CATALOG_PAGE_SIZE), current: view.page }
			: null
	);
	const currentId = $derived(
		selected != null && selected.filters === filterKey ? selected.id : (logsTarget?.id ?? null)
	);
	const logsMissing = $derived(
		logsRequest != null && (logsTarget == null || logsPage?.page == null) && message == null && copiesMessage == null && !copiesCapped
			? serviceLogsMissingNote(logsRequest.entry)
			: null
	);

	// Once the copy's controls are read (its drawer is open), keep the highlight, scroll to it, and drop
	// `catalog.logs` so a reload or Back does not open it again.
	$effect(() => {
		const copy = logsTarget;
		const request = logsRequest;
		if (!browser || request == null) return;
		const where = logsPage;
		// Re-run when entries open, since the copy's row shows only once its entry is open.
		void choices;
		void forced;
		const step = serviceLogsStep({
			done: logsDone,
			rowId: copy?.id ?? null,
			controls: copy ? controlsFor(copy) : null,
			page: where?.page ?? null,
			currentPage: where?.current ?? 1,
			// Effects run after the DOM update, so the row is there (and shown) once its entry is open.
			rendered: copy != null && isShown(document.getElementById(serviceDomId(copy.id)))
		});
		// The link opens its entry first (`forcedNames`), then selects the copy once its row shows.
		if (step === 'go-to-page' && where?.page != null) {
			// Keep `catalog.logs`: the request is used once the copy's row is on screen.
			const target = where.page;
			untrack(() => (table.page = target));
			return;
		}
		if (step !== 'open-and-clear' || copy == null) return;
		untrack(() => {
			selected = { id: copy.id, filters: filterKey };
			logsUsedOn = page.url;
			document.getElementById(serviceDomId(copy.id))?.scrollIntoView({ block: 'center' });
			const pathname = page.url.pathname;
			// A macrotask, so the router has started when this runs during hydration. A navigation, not a shallow
			// `replaceState`, so `page.url` drops `catalog.logs` too: the table's URL writes start from `page.url`,
			// and one that kept the param would open the Logs drawer again. The load reads no catalog param.
			if (dropTimer != null) clearTimeout(dropTimer);
			dropTimer = setTimeout(() => {
				dropTimer = null;
				dropServiceLogs(new URL(location.href), pathname, request.entry, (href) =>
					void goto(href, { replaceState: true, keepFocus: true, noScroll: true })
				);
			}, 0);
		});
	});

	$effect(() => () => {
		if (dropTimer != null) clearTimeout(dropTimer);
	});

	/** In the page and not inside a collapsed (hidden) services row. */
	function isShown(element: HTMLElement | null): boolean {
		return element != null && element.closest('[hidden]') == null;
	}

	const probed = $derived(allCopies.find((copy) => copy.id === probeServiceId) ?? null);
	const emptyText = $derived(
		catalogEmptyText({
			hostChosen,
			searching: searchText !== '',
			kindFiltered: kindValue !== 'all',
			entries: entries.length
		})
	);
</script>

{#if message}
	<Notice tone="error"><MessageText text={message} /></Notice>
{/if}
{#if copiesMessage}
	<Notice tone="error"><MessageText text={copiesMessage} /></Notice>
{/if}
{#if copiesCapped}
	<Notice tone="info">{t('catalog_copies_capped')}</Notice>
{/if}
{#if hostNotice}
	<Notice tone="error">{hostNotice}</Notice>
{/if}
{#if statusCapped}
	<Notice tone="info">{t('catalog_states_capped', { count: STATUS_READ_LIMIT })}</Notice>
{/if}
<p class="sr-only" role="status" data-states-note>{statesRead ? t('catalog_states_updated') : ''}</p>
{#if logsMissing}
	<p class="text-muted-foreground mb-2 text-sm" role="status" data-logs-missing>{logsMissing}</p>
{/if}
{#if probe}
	<Card.Root class="mb-4" role="status">
		<Card.Header>
			<Card.Title>{t('catalog_probe')}</Card.Title>
		</Card.Header>
		<Card.Content>
			<dl class="grid gap-2 sm:grid-cols-2">
				<div><dt class="text-muted-foreground text-sm">{t('catalog_service')}</dt><dd>{probed ? serviceLabel(probed) : (probe.service ?? notAvailable())}</dd></div>
				<div><dt class="text-muted-foreground text-sm">{t('catalog_host')}</dt><dd>{probed?.host_name ?? notAvailable()}</dd></div>
				<div><dt class="text-muted-foreground text-sm">{t('catalog_check')}</dt><dd class="font-mono">{probe.protocol ?? notAvailable()} {probe.port ?? ''} {probe.path ?? ''}</dd></div>
				<div><dt class="text-muted-foreground text-sm">{t('catalog_result')}</dt><dd>{probe.result ?? notAvailable()}</dd></div>
				<div><dt class="text-muted-foreground text-sm">HTTP</dt><dd>{probe.http_status ?? notAvailable()}</dd></div>
				<div><dt class="text-muted-foreground text-sm">{t('catalog_latency')}</dt><dd>{formatLatency(probe.latency_ms)}</dd></div>
				<div><dt class="text-muted-foreground text-sm">{t('catalog_checked')}</dt><dd><LocalTime iso={probe.checked_at} /></dd></div>
			</dl>
		</Card.Content>
	</Card.Root>
{/if}
{#if omitted > 0}
	<p class="text-muted-foreground mb-2 text-sm">{t('common_rows_omitted', { count: omitted })}</p>
{/if}
{#if truncated}
	<p class="text-muted-foreground mb-2 text-sm">{t('common_more_items')}</p>
{/if}
{#if copiesOmitted > 0}
	<p class="text-muted-foreground mb-2 text-sm">{t('catalog_copies_omitted', { count: copiesOmitted })}</p>
{/if}
{#if !notRunningKnown}
	<p class="text-muted-foreground mb-2 text-sm">{t('catalog_idle_unknown')}</p>
{/if}
<h2 id="catalog-heading" class="sr-only">{t('catalog_title')}</h2>
<div class="mb-3">
	<FilterBar
		bind:query={() => table.values.q, (next) => (table.values.q = next)}
		searchLabel={t('catalog_search')}
		count={tableRows.length}
		total={rows.length + builtInRows.length}
		changed={table.changed(['kind', 'host'])}
		active={table.changed(['q', 'kind', 'host']) > 0}
		onclear={() => table.reset(['q', 'kind', 'host'])}
	>
		{#snippet fields()}
			<div class="grid min-w-0 gap-1.5 sm:w-56">
				<Label for="catalog-host">{t('catalog_host')}</Label>
				<Select.Root type="single" value={hostValue} onValueChange={(value) => (table.values.host = value === 'all' ? '' : value)}>
					<Select.Trigger id="catalog-host" class="w-full min-w-0">
						<Select.Value class="min-w-0 truncate" placeholder={t('catalog_all_hosts')}>{hostLabel}</Select.Value>
					</Select.Trigger>
					<Select.Content>
						<Select.Item value="all">{t('catalog_all_hosts')}</Select.Item>
						{#each serviceHosts as host (host.id)}
							<Select.Item value={host.id}>{host.name}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</div>
			<div class="grid min-w-0 gap-1.5 sm:w-44" data-kind-select>
				<Label for="catalog-kind">{t('catalog_kind')}</Label>
				<Select.Root type="single" value={kindValue} onValueChange={(value) => (table.values.kind = value === 'all' ? '' : value)}>
					<Select.Trigger id="catalog-kind" class="w-full min-w-0">
						<Select.Value class="min-w-0 truncate" placeholder={t('catalog_all_kinds')}>{kindLabel}</Select.Value>
					</Select.Trigger>
					<Select.Content>
						<Select.Item value="all">{t('catalog_all_kinds')}</Select.Item>
						{#each kindOptions as option (option.value)}
							<Select.Item value={option.value}>{option.label}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</div>
		{/snippet}
	</FilterBar>
	{#if shownNames.length > 0}
		<Button type="button" variant="outline" class="mt-1 max-sm:min-h-11" onclick={toggleAll} data-expand-all>
			{allOpen ? t('catalog_collapse_all') : t('catalog_expand_all')}
		</Button>
	{/if}
</div>
{#if entries.length === 0 && shownBuiltIns.length > 0 && !message}
	<p class="text-muted-foreground mb-2 text-sm" data-catalog-none>{t('catalog_none')}</p>
{/if}
<!-- Collapsed by default. The arrow, or a click on the row background, shows an entry's services under it. -->
<DataTable
	rows={tableRows}
	columns={tableColumns}
	label={t('catalog_title')}
	empty={emptyText}
	total={rows.length + builtInRows.length}
	emptyFiltered={t('catalog_no_match')}
	rowKey={rowId}
	stack={false}
	{defaultSort}
	pageSize={CATALOG_PAGE_SIZE}
	resetOn={[table.values.q, table.values.kind, table.values.host]}
	bind:sort={() => table.sort, (next) => (table.sort = next)}
	bind:page={() => table.page, (next) => (table.page = next)}
	detail={servicesOf}
	{expanded}
	ontoggle={(row) => dispatch({ type: 'toggle', name: openName(row), forced: forced.has(openName(row)) })}
	expandable={canOpenRow}
	expandLabel={(row) => t('catalog_services_of', { name: isBuiltIn(row) ? builtInName(row.builtIn) : row.entry.name })}
>
	{#snippet cell(row, column)}
		{#if isBuiltIn(row)}
			<BuiltInEntryCell column={column.key} {row} {canAdmin} {project} isOpen={canOpenRow(row) && isOpenEntry(row.id)} />
		{:else}
			{@render entryCell(row, column.key)}
		{/if}
	{/snippet}
</DataTable>
{#snippet entryCell(catalogRow: CatalogRow, column: string)}
	{@const entry = catalogRow.entry}
	{#if column === 'actions'}
		<CatalogEntryActions
			{entry}
			{canOwner}
			{canAdmin}
			{hosts}
			{projectId}
			{projectSlug}
			{hostsIncomplete}
			editor={editor?.mode === 'edit' && editor.name === entry.name ? editor : null}
			imageEditor={imageEditor?.mode === 'edit' && imageEditor.name === entry.name ? imageEditor : null}
			imageDeploy={imageDeploy?.name === entry.name ? imageDeploy : null}
			{onImageSaved}
			onPermissions={() => openPermissions(entry.name)}
			taken={cloneTaken}
			editRequest={cloneEdit.name === entry.name ? cloneEdit.request : 0}
			onEditRequestUsed={cloneEditUsed}
			onCloned={(name) => cloned(entry.name, name)}
			deployLog={deployLink?.entry === entry.name ? deployLink : null}
			onDeployLogClosed={deployLogClosed}
			linkedKey={keyLink?.entry === entry.name ? keyLink.key : null}
			onLinkedKeyClosed={keyLinkClosed}
		/>
	{:else}
		<CatalogEntryCell
			{column}
			{entry}
			summary={copySummary(catalogRow, copyStateOf)}
			isOpen={canOpen(catalogRow) && isOpenEntry(entry.name)}
			{copiesComplete}
			{now}
			timeZone={zones?.current}
		/>
	{/if}
{/snippet}
{#snippet servicesOf(row: CatalogRow | BuiltInRow)}
	{#if isBuiltIn(row) && isJobs(row)}
		<BuiltInJobs {row} off={switchOf(row)} />
	{:else if isBuiltIn(row)}
		<BuiltInLines {row} canManage={canOrgAdmin} off={switchOf(row)} />
	{:else}
		{@render copiesOf(row)}
	{/if}
{/snippet}
{#snippet copiesOf(catalogRow: CatalogRow)}
	<ServicesTable
		label={t('catalog_services_of', { name: catalogRow.entry.name })}
		entry={catalogRow.entry.name}
		entryId={catalogRow.entry.id}
		busy={catalogRow.copies.some((copy) => copyStateOf(copy) === 'loading')}
		entryRef={refs.find((item) => item.name === catalogRow.entry.name) ?? null}
		copies={catalogRow.copies}
		idle={catalogRow.idle}
		{controlsFor}
		{runtimeOf}
		stateOf={copyStateOf}
		selectedId={currentId}
		logsOpenId={logsTarget?.id ?? null}
		{now}
		shared={{
			projectId,
			canAdmin,
			message,
			renameServiceId,
			typedName,
			healthServiceId,
			healthField,
			healthIndex,
			healthMessage,
			probe,
			probeServiceId,
			editorProbe,
			probeIndex,
			probeMessage,
			onHealthSaved,
			runResult
		}}
	/>
{/snippet}
{#if permissionsName}
	{#key permissionsOpening}
		{@const opening = permissionsOpening}
		<CatalogPermissions
			action={actionUrlFrom(page.url, 'catalogPermissions')}
			readAction={actionUrlFrom(page.url, 'catalogPermissionsRead')}
			name={permissionsName}
			{members}
			returnFocusId={permissionEntry ? catalogEntryMenuId(permissionEntry.id) : null}
			includeDeploy={permissionEntry?.kind === 'image'}
			onClosed={() => permissionsClosed(opening)}
		/>
	{/key}
{/if}
