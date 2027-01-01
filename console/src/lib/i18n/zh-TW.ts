import alerts from './zh-TW/alerts';
import approval from './zh-TW/approval';
import approvals from './zh-TW/approvals';
import auth from './zh-TW/auth';
import builtin from './zh-TW/builtin';
import catalog from './zh-TW/catalog';
import checks from './zh-TW/checks';
import common from './zh-TW/common';
import databases from './zh-TW/databases';
import deploy from './zh-TW/deploy';
import editor from './zh-TW/editor';
import enroll from './zh-TW/enroll';
import envsets from './zh-TW/envsets';
import help from './zh-TW/help';
import hostcheck from './zh-TW/hostcheck';
import hostpage from './zh-TW/hostpage';
import hosts from './zh-TW/hosts';
import loglimit from './zh-TW/loglimit';
import orgpage from './zh-TW/orgpage';
import project from './zh-TW/project';
import protection from './zh-TW/protection';
import readiness from './zh-TW/readiness';
import relayguide from './zh-TW/relayguide';
import rules from './zh-TW/rules';
import saves from './zh-TW/saves';
import smallpages from './zh-TW/smallpages';
import shell from './zh-TW/shell';
import sql from './zh-TW/sql';
import ssh from './zh-TW/ssh';
import toasts from './zh-TW/toasts';
import users from './zh-TW/users';
import visitors from './zh-TW/visitors';
import volumecopy from './zh-TW/volumecopy';

/** The Traditional Chinese texts, in the words used in Taiwan; the words are in docs/i18n-terms.md. */
export default { ...common, ...smallpages, ...shell, ...sql, ...ssh, ...approval,
	...approvals, ...auth, ...enroll, ...help, ...hosts, ...hostpage, ...hostcheck, ...catalog, ...builtin, ...databases, ...deploy, ...readiness, ...relayguide, ...editor, ...envsets, ...loglimit, ...orgpage, ...project, ...protection, ...rules, ...saves, ...checks, ...alerts, ...toasts, ...users, ...visitors, ...volumecopy };
