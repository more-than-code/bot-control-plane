import { fromEventActions } from '../browser-event';
import { actions } from '../project-page';

// The `/projects/[id]` actions in the browser (spec-console-embedded §12 A7). Connect GitHub stays a server action
// until the GitHub callback is a console page (§12 A2).
const { connectGitHub: _serverOnly, ...shared } = actions;

export const projectActions = fromEventActions(shared);
