import { databaseApproval } from '$lib/database-approval';
import { MOVE_REQUEST_TEXT, parseMoveRequest } from '$lib/move-request';

/** The move page (api-v1 v1.93), `/move/[id]`. */
export const { load, actions } = databaseApproval(parseMoveRequest, MOVE_REQUEST_TEXT);
