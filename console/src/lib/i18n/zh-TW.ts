import auth from './zh-TW/auth';
import common from './zh-TW/common';
import enroll from './zh-TW/enroll';
import hosts from './zh-TW/hosts';
import shell from './zh-TW/shell';
import toasts from './zh-TW/toasts';

/** The Traditional Chinese texts, in the words used in Taiwan; the words are in docs/i18n-terms.md. */
export default { ...common, ...shell, ...auth, ...enroll, ...hosts, ...toasts };
