import auth from './zh-CN/auth';
import common from './zh-CN/common';
import enroll from './zh-CN/enroll';
import hosts from './zh-CN/hosts';
import shell from './zh-CN/shell';
import toasts from './zh-CN/toasts';

/** The Simplified Chinese texts; the words are in docs/i18n-terms.md. */
export default { ...common, ...shell, ...auth, ...enroll, ...hosts, ...toasts };
