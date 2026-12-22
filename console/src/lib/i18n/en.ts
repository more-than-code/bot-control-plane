import auth from './en/auth';
import common from './en/common';
import hosts from './en/hosts';
import shell from './en/shell';
import toasts from './en/toasts';

/** The English texts, by area (docs/design.md, "Languages"). A key starts with its area. */
export default { ...common, ...shell, ...auth, ...hosts, ...toasts };
