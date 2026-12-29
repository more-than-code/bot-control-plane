import { databaseApproval, fieldTexts } from '$lib/database-approval';
import { parseVolumeCopyRequest, VOLUME_COPY_TEXT } from '$lib/volume-copy';

/** The page of a copy of a volume (api-v1 v1.141), `/copy-volume/[id]`. Approve sends the apps that the page showed. */
export const { load, actions } = databaseApproval(parseVolumeCopyRequest, VOLUME_COPY_TEXT, '/v1/volume-copy-requests', (form) => ({ stops: fieldTexts(form, 'stop') }));
