import auth from './en/auth';
import common from './en/common';
import enroll from './en/enroll';
import hosts from './en/hosts';
import shell from './en/shell';
import toasts from './en/toasts';

/** The English texts, by area (docs/design.md, "Languages"). A key starts with its area. */
export default { ...common, ...shell, ...auth, ...enroll, ...hosts, ...toasts };
