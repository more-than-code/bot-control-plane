import { fromEventActions } from '../browser-event';
import { actions as connect } from '../connect-page';
import { actions as consent } from '../consent-page';
import { actions as device } from '../device-page';
import { actions as fillFile } from '../fill-file-page';
import { actions as fill } from '../fill-page';
import { actions as invite } from '../invite-page';

/** The request pages' actions in the browser (spec-console-embedded §9 PR 6, §12 A7). Connect's Continue stays a server action. */
export const consentActions = fromEventActions(consent);
export const deviceActions = fromEventActions(device);
export const inviteActions = fromEventActions(invite);
export const connectActions = fromEventActions({ decline: connect.decline });
export const fillActions = fromEventActions(fill);
export const fillFileActions = fromEventActions(fillFile);
