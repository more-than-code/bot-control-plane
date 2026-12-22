import auth from './zh-CN/auth';
import catalog from './zh-CN/catalog';
import common from './zh-CN/common';
import deploy from './zh-CN/deploy';
import enroll from './zh-CN/enroll';
import hosts from './zh-CN/hosts';
import readiness from './zh-CN/readiness';
import shell from './zh-CN/shell';
import toasts from './zh-CN/toasts';

/** The Simplified Chinese texts; the words are in docs/i18n-terms.md. */
export default { ...common, ...shell, ...auth, ...enroll, ...hosts, ...catalog, ...deploy, ...readiness, ...toasts };
