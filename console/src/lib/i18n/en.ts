import auth from './en/auth';
import catalog from './en/catalog';
import common from './en/common';
import deploy from './en/deploy';
import enroll from './en/enroll';
import hosts from './en/hosts';
import readiness from './en/readiness';
import shell from './en/shell';
import toasts from './en/toasts';

/** The English texts, by area (docs/design.md, "Languages"). A key starts with its area. */
export default { ...common, ...shell, ...auth, ...enroll, ...hosts, ...catalog, ...deploy, ...readiness, ...toasts };
