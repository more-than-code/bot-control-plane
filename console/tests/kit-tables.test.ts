// Product-kit phase 3 (DD 0t9w): the console's tables are the kit's DataTable, with search, sort and page in the URL
// under the table's id through `tableUrl` (the kit's urlFilters), batch by batch (guide 02-deploybot.md).
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import { stackKinds } from '@more-than-code/product-kit-web/data-table';
import { processColumns } from '../src/lib/host-view.ts';
import { tableUrl } from '../src/lib/table-url.ts';
import ProjectsPage from '../src/routes/projects/+page.svelte';
import HostAccessEditor from '../src/lib/components/HostAccessEditor.svelte';
import OrgMembersSection from '../src/routes/orgs/[id]/OrgMembersSection.svelte';
import MembersSection from '../src/routes/projects/[id]/MembersSection.svelte';
import { parseMember, parseOrgMember } from '../src/lib/shape.ts';
import OrgProjectsSection from '../src/routes/orgs/[id]/OrgProjectsSection.svelte';
import type { OrgMember } from '../src/lib/api-types';
import { setPageUrl } from './stubs/app-state.ts';

const read = (path: string) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');

/** The files each batch moves to the kit table, and the URL id each keeps. */
const CONVERTED: Array<[string, string]> = [
	['src/routes/projects/+page.svelte', 'projects'],
	['src/routes/requests/+page.svelte', 'requests'],
	['src/routes/account/apps/+page.svelte', 'apps'],
	['src/lib/components/HostAccessEditor.svelte', 'tableId'],
	['src/routes/projects/[id]/HostsSection.svelte', 'hosts'],
	['src/routes/projects/[id]/MembersSection.svelte', 'members'],
	['src/routes/projects/[id]/MembersSection.svelte', 'invites'],
	['src/routes/projects/[id]/NetworksCard.svelte', 'networks'],
	['src/routes/hosts/[id]/CheckTab.svelte', 'check-look'],
	['src/routes/hosts/[id]/ConfigFilesTab.svelte', 'files'],
	['src/routes/hosts/[id]/ConfigFilesTab.svelte', 'fileversions'],
	['src/routes/hosts/[id]/DiskUsageCard.svelte', 'disk-usage-mounts'],
	['src/routes/hosts/[id]/DiskUsageCard.svelte', 'docker-usage-totals'],
	['src/routes/hosts/[id]/DiskUsageCard.svelte', 'docker-usage-images'],
	['src/routes/hosts/[id]/DiskUsageCard.svelte', 'docker-usage-volumes'],
	['src/routes/hosts/[id]/DiskUsageCard.svelte', 'docker-usage-containers'],
	['src/routes/hosts/[id]/OverviewTab.svelte', 'snapshot-disks'],
	['src/routes/hosts/[id]/OverviewTab.svelte', 'snapshot-top'],
	['src/routes/hosts/[id]/ProcessesTab.svelte', 'processes'],
	['src/routes/hosts/[id]/SecretFileEditor.svelte', 'filekeys'],
	['src/routes/orgs/[id]/OrgProjectsSection.svelte', 'projects'],
	['src/routes/orgs/[id]/OrgHostsSection.svelte', 'hosts'],
	['src/routes/orgs/[id]/OrgMembersSection.svelte', 'members']
];

/** The tables with a search box: a kit FilterBar bound to `<id>.q`, the rows matched with the kit's searchRows. */
const SEARCHED = [
	'src/routes/hosts/[id]/ConfigFilesTab.svelte',
	'src/routes/hosts/[id]/ProcessesTab.svelte',
	'src/routes/hosts/[id]/SecretFileEditor.svelte',
	'src/routes/orgs/[id]/OrgProjectsSection.svelte',
	'src/routes/orgs/[id]/OrgHostsSection.svelte',
	'src/routes/orgs/[id]/OrgMembersSection.svelte'
];

describe('tableUrl', () => {
	test('reads <id>.sort, <id>.dir and <id>.page, and ignores other tables', () => {
		setPageUrl('http://console.example/x?access.sort=level&access.dir=desc&access.page=3&other.page=9');
		const table = tableUrl('access');
		assert.deepEqual(table.sort, { key: 'level', dir: 'desc' });
		assert.equal(table.page, 3);
		assert.equal(table.values.q, '');
	});

	test('no sort is null, a sort without a direction is ascending, a bad page is page 1', () => {
		setPageUrl('http://console.example/x');
		assert.equal(tableUrl('access').sort, null);
		for (const page of ['0', '-2', 'abc', '1.5', '99999999999']) {
			setPageUrl(`http://console.example/x?access.sort=project&access.page=${page}`);
			const table = tableUrl('access');
			assert.deepEqual(table.sort, { key: 'project', dir: 'asc' });
			assert.equal(table.page, 1, page);
		}
	});

	test('setting sort and page writes the values the URL keeps', () => {
		setPageUrl('http://console.example/x');
		const table = tableUrl('access');
		table.sort = { key: 'level', dir: 'desc' };
		table.page = 2;
		assert.deepEqual({ ...table.values }, { q: '', sort: 'level', dir: 'desc', page: '2' });
		table.sort = null;
		assert.equal(table.values.sort, '');
		assert.equal(table.values.dir, '');
	});
});

describe('the kit table', () => {
	test('each converted file uses the kit DataTable with a cell snippet and its URL id, not the local one', () => {
		for (const [file, id] of CONVERTED) {
			const source = read(file);
			assert.match(source, /import \{ DataTable[\w, ]*\} from '@more-than-code\/product-kit-web\/data-table';/, file);
			assert.doesNotMatch(source, /components\/DataTable\.svelte|\$lib\/table'|labelledBy|\{#snippet row\(/, file);
			assert.match(source, /\{#snippet cell\(\w+, column\)\}/, file);
			assert.match(source, id === 'tableId' ? /tableUrl\(tableId\)/ : new RegExp(`tableUrl\\('${id}'\\)`), file);
			assert.match(source, /pageSize=\{25\}/, file);
			assert.match(source, /bind:page=\{\(\) => ([\w.]+)\.page, \(next\) => \(\1\.page = next\)\}/, file);
		}
	});

	test('a table with a search box has a FilterBar on <id>.q and starts again at page 1 on a new search', () => {
		for (const file of SEARCHED) {
			const source = read(file);
			assert.match(source, /<FilterBar\s+bind:query=\{\(\) => (\w+)\.values\.q, \(next\) => \(\1\.values\.q = next\)\}/, file);
			assert.match(source, /searchRows\(/, file);
			assert.match(source, /resetOn=\{\[\w+\.values\.q\]\}/, file);
			assert.match(source, /bind:sort=\{\(\) => (\w+)\.sort, \(next\) => \(\1\.sort = next\)\}/, file);
		}
	});

	test('tables without a visible heading keep their sr-only heading (DD azqe)', () => {
		for (const [file, heading] of [
			['src/routes/requests/+page.svelte', '<h2 class="sr-only">{t(\'shell_open_requests\')}</h2>'],
			['src/routes/account/apps/+page.svelte', '<h2 class="sr-only">{t(\'shell_connected_apps\')}</h2>'],
			['src/lib/components/HostAccessEditor.svelte', '<h3 class="sr-only">{t(\'access_table\', { host: hostName })}</h3>'],
			['src/routes/projects/[id]/HostsSection.svelte', '<h2 class="sr-only">{t(\'host_list\')}</h2>']
		])
			assert.ok(read(file).includes(heading), file);
	});

	test('the projects table pages at 25 from projects.page and links each name and organization', () => {
		const projects = Array.from({ length: 30 }, (_, index) => ({
			id: `00000000-0000-4000-8000-${String(index).padStart(12, '0')}`,
			name: `Project ${String(index).padStart(2, '0')}`,
			slug: `p${index}`,
			org_id: 'org-1',
			role: 'owner',
			via: index === 0 ? 'org' : undefined,
			created_at: '2026-12-01T00:00:00Z'
		}));
		const data = { projects, projectOrgs: [], orgNames: { 'org-1': 'Acme' }, omitted: 0, truncated: false, message: null, askOrgAdmin: false };
		setPageUrl('http://console.example/projects');
		const first = render(ProjectsPage, { props: { data, form: null } as never }).body;
		assert.match(first, /aria-label="Projects"/);
		assert.match(first, /href="\/projects\/00000000-0000-4000-8000-000000000000">Project 00<\/a>/);
		assert.match(first, /href="\/orgs\/org-1">Acme<\/a>/);
		assert.match(first, /owner \(org\)/);
		assert.match(first, /1–25 of 30/);
		// Links stay 44 px tall to tap when the rows stack: the kit's stacked cell gives its links min-h-11 (DD 4rj6).
		assert.match(first, /max-sm:\[&(?:amp;)?_a:not\(\[data-slot=badge\]\)\]:min-h-11/);
		setPageUrl('http://console.example/projects?projects.page=2');
		const second = render(ProjectsPage, { props: { data, form: null } as never }).body;
		assert.match(second, /26–30 of 30/);
		assert.match(second, />Project 29<\/a>/);
		assert.doesNotMatch(second, />Project 00<\/a>/);
	});

	test('host access sorts from <tableId>.sort and keeps its level form and remove action in the cells', () => {
		const rows = [
			{ project_id: 'p-a', project_name: 'Alpha', level: 'deploy' as const },
			{ project_id: 'p-b', project_name: 'Beta', level: 'metrics' as const }
		];
		const props = {
			hostId: 'h1',
			hostName: 'pi4',
			rows,
			projects: [],
			setAction: '/hosts/h1?/setAccess',
			removeAction: '/hosts/h1?/removeAccess',
			tableId: 'hostaccess'
		};
		setPageUrl('http://console.example/orgs/o1?hostaccess.sort=project&hostaccess.dir=desc');
		const body = render(HostAccessEditor, { props }).body;
		assert.match(body, /aria-label="Project access to pi4"/);
		assert.ok(body.indexOf('Beta') < body.indexOf('Alpha'), 'descending by project');
		assert.match(body, /aria-sort="descending"/);
		assert.match(body, /id="access-level-h1-p-a"/);
		assert.match(body, /Remove access Alpha/);
	});

	test('org members sort by role from members.sort, even where the role cell is blank for the select', () => {
		const at = '2026-12-01T00:00:00Z';
		const members: OrgMember[] = [
			{ user_id: 'u1', email: 'm@example.com', name: 'Mia', role: 'member', added_at: at },
			{ user_id: 'u2', email: 'o@example.com', name: 'Olu', role: 'owner', added_at: at },
			{ user_id: 'u3', email: 'a@example.com', name: 'Ada', role: 'admin', added_at: at }
		];
		const props = { members, omitted: 0, truncated: false, canAdmin: true, canOwner: false, currentUserId: 'u2', message: null };
		setPageUrl('http://console.example/orgs/o1?tab=members&members.sort=role');
		const body = render(OrgMembersSection, { props }).body;
		assert.match(body, /aria-label="Members"/);
		assert.ok(body.indexOf('Ada') < body.indexOf('Mia') && body.indexOf('Mia') < body.indexOf('Olu'), 'admin, member, owner');
		assert.match(body, /id="org-member-role-u1"/);
	});

	test('both member lists show a picture or a letter before each name, and the email address beside it', () => {
		const id = '00000000-0000-4000-8000-000000000002';
		const picture = `/v1/users/${id}/avatar?v=0123456789abcdef`;
		const row = { user_id: id, email: 'mia@example.com', name: 'Mia', role: 'viewer', created_at: '2026-12-01T00:00:00Z' };
		const project = parseMember({ ...row, avatar_url: picture })!;
		const org = parseOrgMember({ ...row, role: 'member', added_at: row.created_at, avatar_url: picture })!;
		const lists = (own: string | null | undefined) => [
			render(MembersSection as never, { props: { members: [{ ...project, avatar_url: own }], omitted: 0, truncated: false, canAdmin: false, canOwner: false, currentUserId: null, message: null } as never }).body,
			render(OrgMembersSection, { props: { members: [{ ...org, avatar_url: own }], omitted: 0, truncated: false, canAdmin: false, canOwner: false, currentUserId: null, message: null } }).body
		];
		setPageUrl('http://console.example/orgs/o1?tab=members');
		assert.deepEqual([project.avatar_url, org.avatar_url], [picture, picture]);
		for (const body of lists(picture)) {
			assert.match(body, new RegExp(`<img src="${picture.replace('?', '\\?')}" alt=""`));
			assert.match(body, /Mia[\s\S]*mia@example\.com/);
		}
		// No picture, one of an older API, or another site's address without https: the letter.
		for (const none of [null, undefined, '//evil.example/a.png']) for (const body of lists(none)) assert.match(body, /<span aria-hidden="true" data-slot="avatar"[^>]*>M<\/span>/);
		// An odd value loses the picture, not the member.
		assert.equal(parseMember({ ...row, avatar_url: 7 })?.avatar_url, null);
	});

	test('org projects match a search in projects.q on name or slug', () => {
		const projects = ['alpha', 'beta'].map((name, index) => ({
			id: `p${index}`,
			name,
			slug: `${name}-slug`,
			org_id: 'o1',
			role: 'owner',
			created_at: '2026-12-01T00:00:00Z'
		}));
		setPageUrl('http://console.example/orgs/o1?projects.q=beta');
		const body = render(OrgProjectsSection, { props: { projects, omitted: 0, truncated: false, message: null } as never }).body;
		assert.match(body, />beta<\/a>/);
		assert.doesNotMatch(body, />alpha<\/a>/);
	});
});

// Moved from tests/phone-stack.test.ts when the last local table went (phase 3, DD 0t9w): the kit stacks every table now.
describe('stacked rows on the kit table', () => {
	test('a network with no entries says None in a stacked row too, not a missing field (DD 9xq5)', () => {
		assert.match(read('src/routes/projects/[id]/NetworksCard.svelte'), /key: 'entries', label: t\('net_entries'\), value: \(row\) => row\.entries\.join\(t\('common_list_separator'\)\) \|\| t\('net_no_entries'\)/);
	});

	test('a member row leaves the Role field out where the role select already shows it', () => {
		for (const file of ['src/routes/projects/[id]/MembersSection.svelte', 'src/routes/orgs/[id]/OrgMembersSection.svelte'])
			assert.match(read(file), /value: \(member\) => \(canAdmin && member\.role !== 'owner' \? '' : (member\.role|roleName\(member\.role\))\)/, file);
	});

	test('Processes rows are titled by the process name, not the PID', () => {
		const kinds = stackKinds(processColumns());
		assert.equal(processColumns()[kinds.indexOf('title')]?.label, 'Process');
		assert.equal(kinds[0], 'field');
		assert.match(read('src/routes/hosts/[id]/OverviewTab.svelte'), /\{ key: 'process', label: t\('proc_process'\), phoneTitle: true\s*[,}]/);
	});

	test('env set keys are a stacked kit table with a Sort button: Key the title, Actions last, Key and Kind sortable', () => {
		const env = read('src/routes/projects/[id]/EnvSetTable.svelte');
		assert.match(env, /<DataTable rows=\{set\.keys\} \{columns\} label=\{t\('envset_table', \{ set: set\.name \}\)\} empty=\{t\('envset_empty'\)\} rowKey=\{\(item\) => item\.key\} activeKey=\{linkRow\} bind:sort>/);
		// The default stack: no `stack={false}`, so rows stack below 640 px and the Sort sheet shows.
		assert.doesNotMatch(env, /stack=\{false\}/);
		assert.match(env, /\{ key: 'key', label: t\('editor_key'\), value: \(item\) => item\.key, sortable: true/);
		assert.match(env, /\{ key: 'kind', label: t\('value_kind'\), value: kindText, sortable: true \}/);
		assert.match(env, /\{ key: 'actions', label: t\('common_actions'\), srLabel: true/);
		// The disclosure button still controls the wrapper the table hides in.
		assert.match(env, /<div id=\{tableId\} class="grid gap-3" hidden=\{!panel\.open\}>/);
	});

	test('no local table code is left', () => {
		for (const gone of ['src/lib/phone-stack.ts', 'src/lib/components/DataTable.svelte']) assert.equal(existsSync(new URL(`../${gone}`, import.meta.url)), false, gone);
		const css = read('src/app.css');
		assert.doesNotMatch(css, /data-phone-stack|data-stack/);
		// A breadcrumb link stays a 44 px target.
		assert.match(css, /\[data-slot='breadcrumb-link'\] \{\s*display: inline-flex;\s*min-height: 2\.75rem;/);
		assert.equal((css.match(/@media \(max-width/g) ?? []).length, 1);
	});
});
