import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { checkKitGuard, formatViolations } from '@more-than-code/product-kit-web/guard';
import en from '../src/lib/i18n/en.ts';
import zhCN from '../src/lib/i18n/zh-CN.ts';
import zhTW from '../src/lib/i18n/zh-TW.ts';
import kitZhTW from '../src/lib/i18n/zh-TW/kit.ts';

/** What is translated so far (docs/spec-console-i18n.md §5): each pull request adds its folders, the last one makes it `src`. */
const TRANSLATED = [
	'src/routes/+layout.svelte', 'src/routes/+error.svelte', 'src/routes/signin', 'src/routes/signup', 'src/routes/verify', 'src/routes/forgot', 'src/routes/reset', 'src/routes/signout', 'src/lib/components', 'src/routes/enroll', 'src/routes/device', 'src/routes/orgs/[id]/OrgHostsSection.svelte', 'src/routes/orgs/[id]/RenameHost.svelte', 'src/routes/hosts/[id]/HostAlertsSection.svelte',
	...[
		'CatalogCloneDialog',
		'CatalogCopyRow',
		'CatalogDeployDialog',
		'CatalogDeployForm',
		'CatalogEntryActions',
		'CatalogEntryCell',
		'CatalogEntryDialog',
		'CatalogEntryForm',
		'CatalogIdleRow',
		'CatalogImageDialog',
		'CatalogImageForm',
		'CatalogPermissions',
		'CatalogPermissionsForm',
		'CatalogRunDialog',
		'CatalogRunForm',
		'CatalogRunResult',
		'CatalogSection',
		'DockerHealthNote',
		'EntryRoutes',
		'EnvAddVariablesDialog',
		'EnvRegenerateDialog',
		'EnvRevealDialog',
		'EnvSetDialog',
		'EnvSetTable',
		'EnvShowValueDialog',
		'EnvSourceFields',
		'EnvValueEditor',
		'FieldsPost',
		'FlightStatus',
		'GitHubConnect',
		'HealthChecks',
		'HostPolicyDialog',
		'ImageAccessLine',
		'ImageLookupPost',
		'ImageTagNotes',
		'ImageVersionsDialog',
		'LogsDrawer',
		'PrivateKeys',
		'ReadinessList',
		'ReadinessView',
		'RenameService',
		'RuntimeBadge',
		'ServiceRowActions',
		'ServicesTable'
	].map((name) => `src/routes/projects/[id]/${name}.svelte`)
];

test('no local copies of kit components, no colour literals, no actions under a list, every text translated (kit guard)', () => {
	const violations = checkKitGuard({
		root: new URL('..', import.meta.url),
		i18n: { base: en, locales: { 'zh-CN': zhCN, 'zh-TW': zhTW }, kit: { 'zh-TW': kitZhTW }, folders: TRANSLATED, words: ['Deploybot', 'HTTP', 'TCP', 'KEY', '/target', '/evidence/', 'app.example.com', 'shared-net', 'docker run'] }
	});
	assert.deepEqual(violations, [], formatViolations(violations));
});

test('the console uses the kit textarea and has no table stand-ins left (DD 4rj6)', () => {
	assert.equal(existsSync(new URL('../src/lib/components/Textarea.svelte', import.meta.url)), false);
	const cells = readFileSync(new URL('../src/lib/table-cells.ts', import.meta.url), 'utf8');
	assert.doesNotMatch(cells, /CELL_UNCUT|max-sm:/);
});

test('every kit Textarea keeps its rows height instead of growing with its content (DD 4rj6)', async () => {
	const { readdirSync } = await import('node:fs');
	const root = new URL('../src/', import.meta.url);
	const files = (readdirSync(root, { recursive: true }) as string[]).filter((f) => f.endsWith('.svelte'));
	let seen = 0;
	for (const file of files) {
		for (const tag of readFileSync(new URL(file, root), 'utf8').match(/<Textarea\b[\s\S]*?\/>/g) ?? []) {
			seen++;
			assert.match(tag, /field-sizing-fixed/, `${file}: ${tag.slice(0, 60)}`);
		}
	}
	assert.ok(seen >= 9, `found ${seen} Textarea uses`);
});
