import { error, fail, type RequestEvent } from '@sveltejs/kit';
import { formText } from '$lib/form';
import { t } from '$lib/i18n';
import { actionFailure, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { parseSshAccess, type SshAccess } from '$lib/ssh-access';
import { isUuid } from '$lib/validate';

/** Who can get in to the host over SSH (api-v1 v1.135), for org owners and admins. A failure stays in its tab. */
export async function loadSshAccess(event: RequestEvent, hostId: string): Promise<{ ssh: SshAccess | null; sshMessage: string | null }> {
	try {
		const ssh = parseSshAccess(await apiFetch(event, `/v1/hosts/${hostId}/ssh-access`));
		return ssh ? { ssh, sshMessage: null } : { ssh: null, sshMessage: 'The API returned an unexpected response.' };
	} catch (err) {
		return { ssh: null, sshMessage: loadFailure(err).message };
	}
}

/** End now, on the host's page and in the organization's list of hosts. */
export async function endHostSession(event: RequestEvent) {
	requireUser(event);
	const id = formText(await event.request.formData(), 'session_id');
	if (!isUuid(id)) return fail(400, { scope: 'hosts', message: t('ssh_no_session') });
	try {
		await apiFetch(event, `/v1/host-sessions/${id}/end`, { method: 'POST', body: '{}' });
	} catch (err) {
		return actionFailure(event, err, 'hosts');
	}
	return { sshEnded: true };
}

export async function sshAccessOff(event: RequestEvent) {
	requireUser(event);
	const id = event.params.id;
	if (!id || !isUuid(id)) error(404, 'Not found');
	try {
		await apiFetch(event, `/v1/hosts/${id}/ssh-access/off`, { method: 'POST', body: '{}' });
	} catch (err) {
		return actionFailure(event, err);
	}
	return { sshOff: true };
}

/** Takes the relay away (`/orgs/[id]/relay`). The hosts trust its key until the removal block has run there. */
export async function removeRelay(event: RequestEvent) {
	requireUser(event);
	const id = event.params.id;
	if (!id || !isUuid(id)) error(404, 'Not found');
	try {
		await apiFetch(event, `/v1/orgs/${id}/relay`, { method: 'DELETE' });
	} catch (err) {
		return actionFailure(event, err);
	}
	return { relayRemoved: true };
}
