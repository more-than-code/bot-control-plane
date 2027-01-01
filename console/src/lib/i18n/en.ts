import alerts from './en/alerts';
import approval from './en/approval';
import approvals from './en/approvals';
import auth from './en/auth';
import builtin from './en/builtin';
import catalog from './en/catalog';
import checks from './en/checks';
import common from './en/common';
import databases from './en/databases';
import deploy from './en/deploy';
import editor from './en/editor';
import enroll from './en/enroll';
import envsets from './en/envsets';
import help from './en/help';
import hostcheck from './en/hostcheck';
import hostpage from './en/hostpage';
import hosts from './en/hosts';
import loglimit from './en/loglimit';
import orgpage from './en/orgpage';
import project from './en/project';
import protection from './en/protection';
import readiness from './en/readiness';
import relayguide from './en/relayguide';
import rules from './en/rules';
import saves from './en/saves';
import smallpages from './en/smallpages';
import shell from './en/shell';
import sql from './en/sql';
import ssh from './en/ssh';
import toasts from './en/toasts';
import users from './en/users';
import visitors from './en/visitors';
import volumecopy from './en/volumecopy';

/** The English texts, by area (docs/design.md, "Languages"). A key starts with its area. */
export default { ...common, ...smallpages, ...shell, ...sql, ...ssh, ...approval,
	...approvals, ...auth, ...enroll, ...help, ...hosts, ...hostpage, ...hostcheck, ...catalog, ...builtin, ...databases, ...deploy, ...readiness, ...relayguide, ...editor, ...envsets, ...loglimit, ...orgpage, ...project, ...protection, ...rules, ...saves, ...checks, ...alerts, ...toasts, ...users, ...visitors, ...volumecopy };
