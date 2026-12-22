import auth from './zh-TW/auth';
import catalog from './zh-TW/catalog';
import common from './zh-TW/common';
import deploy from './zh-TW/deploy';
import enroll from './zh-TW/enroll';
import hosts from './zh-TW/hosts';
import readiness from './zh-TW/readiness';
import shell from './zh-TW/shell';
import toasts from './zh-TW/toasts';

/** The Traditional Chinese texts, in the words used in Taiwan; the words are in docs/i18n-terms.md. */
export default { ...common, ...shell, ...auth, ...enroll, ...hosts, ...catalog, ...deploy, ...readiness, ...toasts };
