import { formatAgo, formatBytes, formatDecimalBytes, formatPercent, formatUptime, formatUtcDay } from './format';
import { t } from './i18n';

/**
 * The host check (api-v1 v1.87, connections v1.88, deleting images v1.89, docs/spec-host-check.md): the answer of `POST /v1/hosts/{id}/check`, read field by
 * field, and the words for a row. The words state facts; a missing fact is written as not known, never guessed.
 */

export type HostCheckSection = 'outside_catalog' | 'programs' | 'docker';
export type HostCheckKind = 'container' | 'image' | 'program' | 'port';

/** Where the other end of a connection was, nearest first. */
export type HostCheckOrigin = 'local' | 'private' | 'public';

export type HostCheckConnections =
	| { measured: true; watched_since: string; days_watched: number; last_seen_on: string | null; from: HostCheckOrigin[] }
	| { measured: false; reason: string };

/** An image the host can be asked to delete, by its full id. */
export type HostCheckImage = {
	id: string;
	refs: string[];
	created: string | null;
	/** Docker shows that it came from a registry. */
	pullable: boolean;
};

export type HostCheckItem = {
	/** The row's place in the answer: names may repeat. */
	key: string;
	section: HostCheckSection;
	kind: HostCheckKind;
	name: string;
	ports: number[];
	user: string | null;
	state: 'running' | 'stopped' | null;
	first_seen_at: string | null;
	started_at: string | null;
	cpu_usage: number | null;
	memory_rss: number | null;
	size: number | null;
	notes: string[];
	worth_a_look: boolean;
	entry: string | null;
	/** The entry's project. */
	project: string | null;
	listens_on: 'loopback' | 'all' | null;
	/** Null for a row without a port, and from an API before v1.88. */
	connections: HostCheckConnections | null;
	/** Null for a row that is not an image, and for an image the host did not list with its id. */
	image: HostCheckImage | null;
};

export type HostCheckDocker = { images_unused: number; reclaimable: number; containers_stopped: number } | { error: string };

/** Whether images can be deleted on this host. `listed`: the report has every image no container uses, unless `more`. */
export type HostCheckCleanup = { state: 'on' | 'off' | 'agent_too_old'; listed: boolean; more: boolean };

export type HostCheck = { at: string; items: HostCheckItem[]; docker: HostCheckDocker; cleanup: HostCheckCleanup };

export type ImageResult = { id: string; result: string };

/** The console waits this long for the action: the API's 50 s Docker wait plus a margin. */
export const HOST_CHECK_WAIT_MS = 55_000;

/** The API waits 50 s for the host's list and 65 s for the delete. */
export const IMAGE_CLEANUP_WAIT_MS = 120_000;

/** The API's limit for one delete. */
export const IMAGE_CLEANUP_MAX = 50;

const ITEM_CAP = 500;
const REF_CAP = 5;
const IMAGE_ID = /^sha256:[0-9a-f]{64}$/;
const STRING_CAP = 200;
const CONTROL = /[\u0000-\u001F\u007F]/g;
const SECTIONS: readonly string[] = ['outside_catalog', 'programs', 'docker'] satisfies HostCheckSection[];
const KINDS: readonly string[] = ['container', 'image', 'program', 'port'] satisfies HostCheckKind[];

const ORIGINS: readonly HostCheckOrigin[] = ['local', 'private', 'public'];

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function text(value: unknown): string | null {
	return typeof value === 'string' && value !== '' ? value.replace(CONTROL, '�').slice(0, STRING_CAP) : null;
}

function amount(value: unknown): number | null {
	return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null;
}

function time(value: unknown): string | null {
	return typeof value === 'string' && !Number.isNaN(Date.parse(value)) ? value : null;
}

function day(value: unknown): string | null {
	return typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value) ? time(value) : null;
}

function parseConnections(raw: unknown): HostCheckConnections | null {
	if (!isRecord(raw)) return null;
	if (raw.measured !== true) return { measured: false, reason: text(raw.reason) ?? '' };
	const watched_since = day(raw.watched_since);
	const days_watched = amount(raw.days_watched);
	if (watched_since == null || days_watched == null || !Array.isArray(raw.from)) return { measured: false, reason: '' };
	const from = raw.from;
	return { measured: true, watched_since, days_watched, last_seen_on: day(raw.last_seen_on), from: ORIGINS.filter((origin) => from.includes(origin)) };
}

function parseImage(raw: unknown): HostCheckImage | null {
	if (!isRecord(raw) || typeof raw.id !== 'string' || !IMAGE_ID.test(raw.id)) return null;
	const refs = Array.isArray(raw.refs) ? raw.refs.map(text).filter((ref) => ref != null).slice(0, REF_CAP) : [];
	return { id: raw.id, refs, created: time(raw.created), pullable: raw.pullable === true };
}

function parseCleanup(raw: unknown): HostCheckCleanup {
	if (!isRecord(raw) || (raw.state !== 'on' && raw.state !== 'off')) return { state: 'agent_too_old', listed: false, more: false };
	return { state: raw.state, listed: raw.error == null, more: raw.more === true };
}

function parseItem(raw: unknown, index: number): HostCheckItem | null {
	if (!isRecord(raw)) return null;
	const name = text(raw.name);
	if (name == null || !SECTIONS.includes(raw.section as string) || !KINDS.includes(raw.kind as string)) return null;
	const isPort = (port: unknown): port is number => Number.isInteger(port) && (port as number) >= 1 && (port as number) <= 65_535;
	return {
		key: String(index),
		section: raw.section as HostCheckSection,
		kind: raw.kind as HostCheckKind,
		name,
		ports: Array.isArray(raw.ports) ? raw.ports.filter(isPort) : [],
		user: text(raw.user),
		state: raw.state === 'running' || raw.state === 'stopped' ? raw.state : null,
		first_seen_at: time(raw.first_seen_at),
		started_at: time(raw.started_at),
		cpu_usage: amount(raw.cpu_usage),
		memory_rss: amount(raw.memory_rss),
		size: amount(raw.size),
		notes: Array.isArray(raw.notes) ? raw.notes.filter((note) => typeof note === 'string') : [],
		worth_a_look: raw.worth_a_look === true,
		entry: isRecord(raw.entry) ? text(raw.entry.name) : null,
		project: isRecord(raw.entry) ? text(raw.entry.project_id) : null,
		listens_on: raw.listens_on === 'loopback' || raw.listens_on === 'all' ? raw.listens_on : null,
		connections: parseConnections(raw.connections),
		image: raw.kind === 'image' ? parseImage(raw.image) : null
	};
}

function parseDocker(raw: unknown): HostCheckDocker | null {
	if (!isRecord(raw)) return null;
	if (typeof raw.error === 'string') return { error: raw.error };
	const images_unused = amount(raw.images_unused);
	const reclaimable = amount(raw.reclaimable);
	const containers_stopped = amount(raw.containers_stopped);
	if (images_unused == null || reclaimable == null || containers_stopped == null) return null;
	return { images_unused, reclaimable, containers_stopped };
}

/** The check's payload, or null when it is not usable. Unknown fields and unreadable rows are dropped. */
export function parseHostCheck(payload: unknown): HostCheck | null {
	if (!isRecord(payload) || !Array.isArray(payload.items)) return null;
	const at = time(payload.at);
	const docker = parseDocker(payload.docker);
	if (!at || !docker) return null;
	return { at, items: payload.items.slice(0, ITEM_CAP).map(parseItem).filter((item) => item != null), docker, cleanup: parseCleanup(payload.image_cleanup) };
}

/** The row's title. A port whose program has no name reads as the port and its user. */
export function checkItemName(item: HostCheckItem): string {
	// A port the person named keeps that name.
	if (item.kind !== 'port' || item.ports.length === 0 || !/^port-\d/.test(item.name)) return item.name;
	const port = t('hcheck_port_name', { port: item.ports[0] });
	return item.user ? `${port} · ${item.user}` : port;
}

/** Under the title: what it is, its ports and its user. */
export function checkItemKind(item: HostCheckItem): string {
	const parts = [t(item.kind === 'port' ? 'hcheck_port_unnamed' : `hcheck_${item.kind}`)];
	if (item.kind !== 'port' && item.ports.length > 0) parts.push(t('hcheck_ports', { count: item.ports.length, ports: item.ports.join(', ') }));
	if (item.kind !== 'port' && item.user) parts.push(item.user);
	const names = item.image?.refs.slice(1) ?? [];
	if (names.length > 0) parts.push(t('hcheck_also_named', { names: names.join(', ') }));
	if (item.listens_on === 'loopback') parts.push(t('hcheck_loopback'));
	return parts.join(' · ');
}

/** What is known of the row at the time of the check. */
export function checkItemFacts(item: HostCheckItem, at: string): string {
	const now = Date.parse(at);
	const parts: string[] = [];
	if (item.kind === 'container') {
		parts.push(t(item.state ? `hcheck_state_${item.state}` : 'hcheck_state_unknown'));
	} else if (item.section === 'programs') {
		const known = item.cpu_usage != null || item.memory_rss != null;
		if (item.started_at) parts.push(t('hcheck_running_for', { time: formatUptime(Math.max((now - Date.parse(item.started_at)) / 1000, 0)) }));
		else parts.push(t(known ? 'hcheck_age_unknown' : 'hcheck_usage_unknown'));
		if (known) parts.push(t('hcheck_usage', { cpu: formatPercent(item.cpu_usage), memory: formatBytes(item.memory_rss) }));
	}
	if (item.section === 'docker') parts.push(item.size == null ? t('hcheck_size_unknown') : formatDecimalBytes(item.size));
	if (item.image?.created) parts.push(t('hcheck_image_created', { ago: formatAgo(item.image.created, now) }));
	if (item.first_seen_at) parts.push(t('hcheck_first_seen', { ago: formatAgo(item.first_seen_at, now) }));
	return parts.join(' · ');
}

/** The API counts connections in this many days, and needs this many watched ones before "none seen" says anything. */
const WATCH_DAYS = 30;
const WATCH_ENOUGH = 14;

/** What was seen of the row's connections, or why nothing was looked at. Null for a row without a port. */
export function checkItemConnections(item: HostCheckItem, at: string): string | null {
	const seen = item.connections;
	if (seen == null) return null;
	if (!seen.measured) {
		if (seen.reason === 'container_network') return t('hcheck_conn_container');
		return t(seen.reason === 'agent_too_old' ? 'hcheck_conn_agent' : 'hcheck_conn_unmeasured');
	}
	if (seen.days_watched < WATCH_ENOUGH) return t('hcheck_conn_early', { date: formatUtcDay(seen.watched_since) });
	const widest = seen.from.at(-1);
	if (!widest) {
		// One seen before the days that count is no reason to say "since" that far back.
		const first = new Date(Date.parse(at) - WATCH_DAYS * 86_400_000).toISOString().slice(0, 10);
		return t('hcheck_conn_none', { count: seen.days_watched, date: formatUtcDay(seen.watched_since > first ? seen.watched_since : first) });
	}
	const parts = [t(`hcheck_conn_${widest}`)];
	const others = seen.from.slice(0, -1).reverse();
	if (others.length > 0) parts.push(t('hcheck_conn_also', { from: others.map((origin) => t(origin === 'local' ? 'hcheck_from_local' : 'hcheck_from_private')).join(t('hcheck_conn_join')) }));
	if (seen.last_seen_on) parts.push(t('hcheck_conn_last', { date: formatUtcDay(seen.last_seen_on) }));
	return parts.join(' · ');
}

/** The row's label is empty for a plain sentence. */
export type HostCheckNote = { label: string; text: string; look: boolean };

/** The row's notes: a short label and its sentence. A note this console does not know is left out. */
export function checkItemNotes(item: HostCheckItem): HostCheckNote[] {
	const entry = item.entry ?? item.name;
	return item.notes.flatMap((note): HostCheckNote[] => {
		switch (note) {
			case 'entry_not_in_catalog':
				return [{ label: t('hcheck_left_over'), text: t(item.name.endsWith(`-${entry}-prev`) ? 'hcheck_left_over_prev' : 'hcheck_left_over_text', { entry }), look: true }];
			case 'new_listener':
				return [{ label: t('hcheck_new'), text: t('hcheck_new_text'), look: true }];
			case 'outside_catalog_stopped':
				return [{ label: t('hcheck_outside_stopped'), text: t('hcheck_outside_stopped_text'), look: true }];
			case 'no_connection_seen':
				return [{ label: t('hcheck_no_connection'), text: t('hcheck_no_connection_text'), look: true }];
			case 'public_listener_outside_catalog':
				return [{ label: t('hcheck_from_internet'), text: t('hcheck_from_internet_text'), look: true }];
			case 'not_created_by_deploybot':
				return [{ label: '', text: t('hcheck_not_ours'), look: false }];
			case 'kept_for_rollback':
				return [{ label: t('hcheck_kept'), text: t('hcheck_kept_text', { entry }), look: false }];
			case 'job':
				return [{ label: t('hcheck_job'), text: t('hcheck_job_text', { entry }), look: false }];
		}
		return [];
	});
}

const DOCKER_ERRORS = ['agent_too_old', 'busy', 'docker_usage_disabled', 'docker_unavailable', 'timeout', 'host_offline'] as const;

/** Why Docker's part is missing, for the API's code. */
export function checkDockerMissing(code: string): string {
	const known = DOCKER_ERRORS.find((name) => name === code);
	return t('hcheck_docker_missing', { why: t(known ? `hcheck_docker_${known}` : 'hcheck_docker_other') });
}

/**
 * Whether "Remove" may be offered for the row: a stopped previous copy that a deleted entry left behind, and no other
 * container of that entry in the report, because the same route would remove that one too.
 */
export function canRemoveCopy(item: HostCheckItem, items: readonly HostCheckItem[]): boolean {
	const { entry, project } = item;
	if (!entry || !project || item.kind !== 'container' || item.state !== 'stopped') return false;
	if (!item.notes.includes('entry_not_in_catalog') || !item.name.endsWith(`-${entry}-prev`)) return false;
	return !items.some((other) => other !== item && other.kind === 'container' && other.entry === entry && other.project === project);
}

export type ImageChoice = { size: string; pulled: HostCheckItem[]; doubtful: HostCheckItem[] };

/** What the confirmation says of the ticked images: their size together, and those that may exist only on this host. */
export function imageChoice(items: readonly HostCheckItem[]): ImageChoice {
	return {
		size: formatDecimalBytes(items.reduce((sum, item) => sum + (item.size ?? 0), 0)),
		pulled: items.filter((item) => item.image?.pullable),
		doubtful: items.filter((item) => !item.image?.pullable)
	};
}

/** The answer of a delete, or null when it is not usable. */
export function parseImageResults(payload: unknown): ImageResult[] | null {
	if (!isRecord(payload) || !Array.isArray(payload.results)) return null;
	const results = payload.results.flatMap((raw) => (isRecord(raw) && typeof raw.id === 'string' && typeof raw.result === 'string' ? [{ id: raw.id, result: raw.result }] : []));
	return results.length === payload.results.length ? results : null;
}

/** The images of a delete that are no longer on the host. */
export function goneImages(results: readonly ImageResult[]): string[] {
	return results.filter(({ result }) => result === 'removed' || result === 'missing').map(({ id }) => id);
}

/** What happened: how many were deleted, then a line for each image that was not. */
export function imageResultLines(results: readonly ImageResult[], items: readonly HostCheckItem[]): string[] {
	const names = new Map(items.flatMap((item) => (item.image ? [[item.image.id, item.name] as const] : [])));
	const lines = [t('hcheck_del_done', { count: results.filter(({ result }) => result === 'removed').length })];
	for (const { id, result } of results) {
		if (result === 'removed') continue;
		const known = (['in_use', 'refused', 'missing'] as const).find((name) => name === result);
		lines.push(t(`hcheck_del_${known ?? 'failed'}`, { name: names.get(id) ?? id.slice(7, 19) }));
	}
	return lines;
}
