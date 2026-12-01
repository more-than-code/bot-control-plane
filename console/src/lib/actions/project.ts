import { fromEventActions } from '../browser-event';
import { actions } from '../project-page';

/** The `/projects/[id]` actions in the browser (spec-console-embedded §12 A7), Connect GitHub too since A2 (PR 6c). */
export const projectActions = fromEventActions(actions);
