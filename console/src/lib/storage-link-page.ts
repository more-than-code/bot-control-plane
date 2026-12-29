import { fail, type Action, type RequestEvent } from '@sveltejs/kit';
import { parseBackupStorage, type BackupStorage } from './database-shape';
import { formText } from './form';
import { t } from './i18n';
import { putBackupStorage } from './org-page';
import { actionFailure, apiFetch, loadFailure, requireUser } from './request-api';
import { isOrgAdmin } from './roles';
import { parseStoragePlace, placeKey, samePlace, type StoragePlace } from './storage-link';
import { isUuid } from './validate';

/** `/backup-storage/[id]`, `[id]` an organization: opening it only reads, and Save is the settings form's own write. */
export type StorageLinkView = 'form' | 'set' | 'invalid' | 'missing' | 'refused' | 'error';

type Loaded = { view: StorageLinkView; org: { id: string; name: string } | null; place: StoragePlace | null; storage: BackupStorage | null; message: string | null };

export const load = async (event: RequestEvent): Promise<Loaded> => {
	requireUser(event);
	const none: Loaded = { view: 'invalid', org: null, place: null, storage: null, message: null };
	const id = event.params.id ?? '';
	if (!isUuid(id)) return none;
	const found = event.locals.orgs.find((item) => item.id === id);
	if (!found) return { ...none, view: 'missing' };
	const org = { id: found.id, name: found.name };
	if (!isOrgAdmin(event.locals.orgs, id)) return { ...none, view: 'refused', org };
	const place = parseStoragePlace(event.url.searchParams);
	if (!place) return { ...none, org };
	try {
		const storage = parseBackupStorage(await apiFetch(event, `/v1/orgs/${id}/backup-storage`));
		// In English: a load must not call `t()`, and the page translates it where it shows.
		if (storage === undefined) return { ...none, view: 'error', org, place, message: 'The API returned an unexpected response.' };
		return { view: samePlace(place, storage) ? 'set' : 'form', org, place, storage, message: null };
	} catch (err) {
		return { ...none, view: 'error', org, place, message: loadFailure(err).message };
	}
};

export const actions: Record<string, Action> = {
	/** The key is always typed here: with it left out, the API would use the saved one for a bucket that a link named. */
	save: async (event: RequestEvent) => {
		requireUser(event);
		const form = await event.request.formData();
		if (!formText(form, 'key_id').trim() || !formText(form, 'secret').trim()) return fail(400, { message: t('blink_key_missing') });
		// Someone may have set another storage since the page opened: the person agreed to replace what they saw.
		try {
			const now = parseBackupStorage(await apiFetch(event, `/v1/orgs/${event.params.id}/backup-storage`));
			if (now === undefined || placeKey(now) !== formText(form, 'seen')) return fail(409, { message: t('blink_changed') });
		} catch (err) {
			return actionFailure(event, err);
		}
		return (await putBackupStorage(event, form)) ?? { saved: true as const };
	}
};
