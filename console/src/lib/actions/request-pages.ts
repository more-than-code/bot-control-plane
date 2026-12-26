import { fromEventActions } from '../browser-event';
import { actions as connect } from '../connect-page';
import { actions as consent } from '../consent-page';
import { actions as copy } from '../copy-page';
import { actions as database } from '../database-request-page';
import { actions as device } from '../device-page';
import { actions as enroll } from '../enroll-page';
import { actions as fillFile } from '../fill-file-page';
import { actions as fill } from '../fill-page';
import { actions as invite } from '../invite-page';
import { actions as move } from '../move-request-page';
import { actions as removal } from '../removal-page';
import { actions as restore } from '../restore-request-page';
import { actions as setup } from '../setup-page';

/** The request pages' actions in the browser (spec-console-embedded §9 PR 6, §12 A7). */
export const consentActions = fromEventActions(consent);
export const deviceActions = fromEventActions(device);
export const enrollActions = fromEventActions(enroll);
export const inviteActions = fromEventActions(invite);
export const connectActions = fromEventActions(connect);
export const fillActions = fromEventActions(fill);
export const fillFileActions = fromEventActions(fillFile);
export const setupActions = fromEventActions(setup);
export const removalActions = fromEventActions(removal);
export const copyActions = fromEventActions(copy);
export const databaseActions = fromEventActions(database);
export const restoreActions = fromEventActions(restore);
export const moveActions = fromEventActions(move);
