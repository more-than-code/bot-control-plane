// The page uses the console's look and the same pinned packages. The copies move together, in one pull request.
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { checkKitGuard, formatViolations } from '@more-than-code/product-kit-web/guard';

const here = new URL('../', import.meta.url);
const consoleDir = new URL('../../console/', here);
const read = (base: URL, path: string) => readFileSync(new URL(path, base));

test('theme, theme script, brand files and lockfile are the console copies', () => {
	const brand = (readdirSync(new URL('static/brand/', here)) as string[]).map((name) => `static/brand/${name}`);
	assert.ok(brand.length >= 6);
	for (const path of ['src/app.css', 'src/lib/server-facts.ts', 'static/theme-init.js', 'static/favicon.ico', 'pnpm-lock.yaml', 'pnpm-workspace.yaml', 'tsconfig.json', ...brand]) {
		assert.ok(read(here, path).equals(read(consoleDir, path)), `demo/web/${path} differs from console/${path}: copy it`);
	}
	const packages = (base: URL) => JSON.parse(read(base, 'package.json').toString()).devDependencies;
	assert.deepEqual(packages(here), packages(consoleDir));
});

test('no local copies of kit components, no colour literals, no actions under a list (kit guard)', () => {
	const violations = checkKitGuard({ root: here, topPages: ['/ask'] });
	assert.deepEqual(violations, [], formatViolations(violations));
});
