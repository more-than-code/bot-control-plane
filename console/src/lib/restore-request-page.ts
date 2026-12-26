import { databaseApproval } from '$lib/database-approval';
import { parseRestoreRequest, RESTORE_REQUEST_TEXT } from '$lib/restore-request';

/** The restore page (api-v1 v1.92), `/restore/[id]`. */
export const { load, actions } = databaseApproval(parseRestoreRequest, RESTORE_REQUEST_TEXT);
