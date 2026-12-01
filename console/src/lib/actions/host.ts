import { fromEventActions } from '../browser-event';
import { actions } from '../host-page';

/** The `/hosts/[id]` actions in the browser (spec-console-embedded §12 A7). */
export const hostActions = fromEventActions(actions);
