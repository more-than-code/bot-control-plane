import { fromEventActions } from '../browser-event';
import { actions } from '../org-page';

/** The `/orgs/[id]` actions in the browser (spec-console-embedded §12 A7). */
export const orgActions = fromEventActions(actions);
