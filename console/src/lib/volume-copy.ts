/**
 * The page where a person approves a copy of an app's files to another host (api-v1 v1.141,
 * docs/spec-volume-copy.md) and then follows it. Anything unexpected in the page data fails closed (null).
 */
import { byAssistant, type Asked } from './asked-by';
import { notedOf, oneOf, parseNotes, record, RUN_STATES, time, type HeldService, type Noted } from './database-shape';
import type { DatabaseRequestState, DatabaseRequestView } from './database-request';
import { formatDecimalBytes } from './format';
import { i18n, t, type TextKey } from './i18n';
import { MOVE_MODES, type MoveMode } from './move-request';
import { boundedText, nameField, UUID } from './request-shape';

const STEPS = ['check', 'stop', 'copy'] as const;
const NEW_VOLUME = ['untouched', 'held', 'ready', 'emptied', 'left_alone', 'unknown'] as const;
const HELD = ['waiting', 'stopped', 'started', 'not_started', 'left', 'idle'] as const;
/** The catalog's names of entries and volumes. */
const NAME = /^[a-z0-9][a-z0-9-]{0,47}$/;

/** Numbers only: no name of a file ever leaves a host. */
export type VolumeCounts = { items: number; files: number; bytes: number; skipped: number; not_kept: number; changed: number };

export type VolumeCopyHost = { name: string; missing: Noted[] };

export type VolumeCopyState = {
	state: (typeof RUN_STATES)[number];
	step: (typeof STEPS)[number];
	wait: Noted | null;
	reason: Noted | null;
	created_at: string;
	finished_at: string | null;
	read: VolumeCounts;
	written: VolumeCounts;
	services: HeldService[];
	new_volume: (typeof NEW_VOLUME)[number];
	/** It ended, and something of it is still to be removed. */
	tidying: boolean;
};

export type VolumeCopyRequest = Asked & {
	state: DatabaseRequestState;
	mode: MoveMode;
	project_id: string;
	project_name: string;
	org_name: string;
	entry: string;
	volume: string;
	to_volume: string;
	/** A host's name is '' when the project may no longer deploy to it. */
	from: VolumeCopyHost;
	to: VolumeCopyHost;
	/** The host that takes the connection, '' when neither can. */
	listens: string;
	/** Why the copy can't start now, '' when it can. */
	problem: string;
	/** The apps that a final copy stops. */
	stops: string[];
	other_processor: boolean;
	rehearsal: { finished_at: string; seconds: number; counts: VolumeCounts } | null;
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	copy: VolumeCopyState | null;
	expires_at: string;
};

export const VOLUME_COPY_TEXT = {
	approved: 'vcopy_used',
	declined: 'vcopy_was_declined',
	withdrawn: 'req_withdrawn',
	expired: 'setup_expired',
	missing: 'vcopy_missing',
	invalid: 'req_invalid'
} as const satisfies Record<Exclude<DatabaseRequestView, 'form' | 'error'>, TextKey>;

function whole(value: unknown): number | null {
	return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null;
}

function countsOf(value: unknown): VolumeCounts | null {
	const rec = record(value);
	if (!rec) return null;
	const [items, files, bytes, skipped, not_kept, changed] = [rec.items, rec.files, rec.bytes, rec.skipped, rec.not_kept, rec.changed].map(whole);
	if (items == null || files == null || bytes == null || skipped == null || not_kept == null || changed == null) return null;
	return { items, files, bytes, skipped, not_kept, changed };
}

function hostOf(value: unknown): VolumeCopyHost | null {
	const rec = record(value);
	const name = rec && nameField(rec, 'name');
	const missing = rec && parseNotes(rec.missing);
	return name == null || !missing ? null : { name, missing };
}

function servicesOf(value: unknown): HeldService[] | null {
	if (!Array.isArray(value)) return null;
	const out: HeldService[] = [];
	for (const item of value) {
		const rec = record(item);
		const name = rec && boundedText(rec, 'name', 48);
		const host_name = rec && nameField(rec, 'host_name');
		const state = rec && oneOf(HELD, rec.state);
		if (!name || host_name == null || !state) return null;
		out.push({ name, host_name, state });
	}
	return out;
}

function copyOf(value: unknown): VolumeCopyState | null {
	const rec = record(value);
	const state = rec && oneOf(RUN_STATES, rec.state);
	const step = rec && oneOf(STEPS, rec.step);
	const new_volume = rec && oneOf(NEW_VOLUME, rec.new_volume);
	const created_at = rec && time(rec.created_at);
	const finished_at = rec ? time(rec.finished_at) : undefined;
	const read = rec && countsOf(rec.read);
	const written = rec && countsOf(rec.written);
	const services = rec && servicesOf(rec.services);
	if (!rec || !state || !step || !new_volume || !created_at || finished_at === undefined || !read || !written || !services || typeof rec.tidying !== 'boolean') return null;
	return { state, step, wait: notedOf(rec.wait), reason: notedOf(rec.reason), created_at, finished_at, read, written, services, new_volume, tidying: rec.tidying };
}

function rehearsalOf(value: unknown): VolumeCopyRequest['rehearsal'] {
	const rec = record(value);
	const finished_at = rec && time(rec.finished_at);
	const seconds = rec && whole(rec.seconds);
	const counts = rec && countsOf(rec.counts);
	return finished_at && seconds != null && counts ? { finished_at, seconds, counts } : null;
}

/** `GET /v1/volume-copy-requests/{id}/page`, checked. */
export function parseVolumeCopyRequest(payload: unknown): VolumeCopyRequest | null {
	const rec = record(payload);
	if (!rec || rec.needs_passkey !== true || typeof rec.other_processor !== 'boolean') return null;
	const state = oneOf(['pending', 'approved', 'declined', 'withdrawn', 'expired'], rec.state);
	const mode = oneOf(MOVE_MODES, rec.mode);
	const project_id = boundedText(rec, 'project_id', 36);
	const project_name = nameField(rec, 'project_name');
	const org_name = nameField(rec, 'org_name');
	const [entry, volume, to_volume] = ['entry', 'volume', 'to_volume'].map((key) => boundedText(rec, key, 48) ?? '');
	const from = hostOf(rec.from);
	const to = hostOf(rec.to);
	const listens = nameField(rec, 'listens');
	const problem = boundedText(rec, 'problem', 600);
	const reason = boundedText(rec, 'reason', 200);
	const expires_at = time(rec.expires_at);
	const stops = Array.isArray(rec.stops) && rec.stops.every((name) => typeof name === 'string' && NAME.test(name)) ? (rec.stops as string[]) : null;
	const copy = rec.copy === null ? null : copyOf(rec.copy);
	const rehearsal = rec.rehearsal === null ? null : rehearsalOf(rec.rehearsal);
	if (!state || !mode || !project_id || !UUID.test(project_id) || !project_name || !org_name || ![entry, volume, to_volume].every((name) => NAME.test(name))) return null;
	if (!from || !to || listens == null || problem == null || reason == null || !expires_at || !stops) return null;
	if ((rec.copy !== null && !copy) || (rec.rehearsal !== null && !rehearsal)) return null;
	return {
		assistant: byAssistant(rec), state, mode, project_id, project_name, org_name, entry, volume, to_volume, from, to, listens, problem, stops,
		other_processor: rec.other_processor, rehearsal, reason, copy, expires_at
	};
}

/** Both hosts are fit for it as far as can be told; the passkey is the person's part. */
export function canCopyVolume(request: VolumeCopyRequest): boolean {
	return request.problem === '' && [request.from, request.to].every((host) => host.name !== '' && host.missing.length === 0);
}

const number = (value: number) => new Intl.NumberFormat(i18n.locale).format(value);

/** "9 files, 5.0 kB". */
export function countsText(counts: VolumeCounts): string {
	return t('vcopy_counts', { count: counts.files, shown: number(counts.files), size: formatDecimalBytes(counts.bytes) });
}

/** "2 min 5 s", for the time that a rehearsal took. */
export function lengthText(seconds: number): string {
	const minutes = Math.floor(seconds / 60);
	return minutes > 0 ? t('vcopy_minutes', { minutes, seconds: seconds % 60 }) : t('vcopy_seconds', { seconds });
}

/** What of the volume a copy leaves out or could not hold still, each a sentence. */
export function leftOut(counts: VolumeCounts): string[] {
	return (
		[
			['vcopy_skipped', counts.skipped],
			['vcopy_not_kept', counts.not_kept],
			['vcopy_changed', counts.changed]
		] as const
	).flatMap(([key, count]) => (count > 0 ? [t(key, { count, shown: number(count) })] : []));
}
