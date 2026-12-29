import { fromEventActions } from '../browser-event';
import { actions } from '../org-page';
import { removeRelay } from './ssh-actions';

/** The `/orgs/[id]` actions in the browser (spec-console-embedded §12 A7). */
export const orgActions = fromEventActions(actions);

/** The `/orgs/[id]/relay` action. */
export const relayActions = fromEventActions({ removeRelay });
