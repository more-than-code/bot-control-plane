import alerts from './zh-CN/alerts';
import approval from './zh-CN/approval';
import approvals from './zh-CN/approvals';
import auth from './zh-CN/auth';
import builtin from './zh-CN/builtin';
import catalog from './zh-CN/catalog';
import checks from './zh-CN/checks';
import common from './zh-CN/common';
import databases from './zh-CN/databases';
import deploy from './zh-CN/deploy';
import editor from './zh-CN/editor';
import enroll from './zh-CN/enroll';
import envsets from './zh-CN/envsets';
import help from './zh-CN/help';
import hostcheck from './zh-CN/hostcheck';
import hostpage from './zh-CN/hostpage';
import hosts from './zh-CN/hosts';
import loglimit from './zh-CN/loglimit';
import orgpage from './zh-CN/orgpage';
import project from './zh-CN/project';
import protection from './zh-CN/protection';
import readiness from './zh-CN/readiness';
import relayguide from './zh-CN/relayguide';
import rules from './zh-CN/rules';
import saves from './zh-CN/saves';
import smallpages from './zh-CN/smallpages';
import shell from './zh-CN/shell';
import sql from './zh-CN/sql';
import ssh from './zh-CN/ssh';
import toasts from './zh-CN/toasts';
import users from './zh-CN/users';
import visitors from './zh-CN/visitors';
import volumecopy from './zh-CN/volumecopy';

/** The Simplified Chinese texts; the words are in docs/i18n-terms.md. */
export default { ...common, ...smallpages, ...shell, ...sql, ...ssh, ...approval,
	...approvals, ...auth, ...enroll, ...help, ...hosts, ...hostpage, ...hostcheck, ...catalog, ...builtin, ...databases, ...deploy, ...readiness, ...relayguide, ...editor, ...envsets, ...loglimit, ...orgpage, ...project, ...protection, ...rules, ...saves, ...checks, ...alerts, ...toasts, ...users, ...visitors, ...volumecopy };
