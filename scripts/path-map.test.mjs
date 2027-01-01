// Proves the path map (.github/path-gates.json) against this repo's code: a file a check reads never
// skips that check. The classifier is product-kit's, downloaded at the commit checks.yml pins, so
// this repo keeps no copy of it. Run from the repository root: node --test scripts/path-map.test.mjs
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { pathToFileURL } from 'node:url';

const workflow = fs.readFileSync('.github/workflows/checks.yml', 'utf8');
const pin = workflow.match(/actions\/path-gates@([0-9a-f]{40})/)[1];
const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'path-map-'));
const kit = path.join(dir, 'path-gates.mjs');
execFileSync('curl', ['-fsSL', '--retry', '3', '--max-time', '60', '-o', kit,
  `https://raw.githubusercontent.com/more-than-code/product-kit/${pin}/actions/path-gates/index.mjs`]);
const { classify } = await import(pathToFileURL(kit));
fs.rmSync(dir, { recursive: true });

const map = JSON.parse(fs.readFileSync('.github/path-gates.json', 'utf8'));
const wronglySkips = (check, files) => files.filter((file) => classify(map, [file]).skip.includes(check));

// The Go and embedded files of this repo's packages that pkg and its tests are built from.
function goFiles(pkg, atLeast = 50) {
  const each = ['GoFiles', 'TestGoFiles', 'XTestGoFiles', 'EmbedFiles'].map((list) => `{{range .${list}}}{{$d}}/{{.}}{{"\\n"}}{{end}}`).join('');
  const format = `{{if .Module}}{{if .Module.Main}}{{$d := .Dir}}${each}{{end}}{{end}}`;
  const out = execFileSync('go', ['list', '-deps', '-test', '-f', format, pkg], { encoding: 'utf8', maxBuffer: 1 << 28 });
  const root = fs.realpathSync('.');
  // The generated test main lives in Go's cache, outside the repo.
  const files = out.split('\n').filter(Boolean).map((file) => path.relative(root, file)).filter((file) => !file.startsWith('..'));
  assert.ok(files.length > atLeast, `go list ${pkg} found ${files.length} files`);
  return [...new Set(files)];
}

test('no file the db tests are built from skips db', () => {
  assert.deepEqual(wronglySkips('db', goFiles('./api/internal/db/')), []);
});

test('no file the console tests read outside console/src skips console', () => {
  assert.deepEqual(wronglySkips('console', ['CHANGELOG.md', 'api/internal/api/problems.go', 'api/internal/store/setup_requests.go', 'api/internal/limits/limits.go', 'mcp/internal/tools/save_links.go', 'console/package.json']), []);
});

test('no file the demo app is built from skips go, and no file its page is built from skips console', () => {
  assert.deepEqual(wronglySkips('go', [...goFiles('./demo/', 20), ...goFiles('./cmd/deploybot-server/')]), []);
  // The page's parity test compares these with the console's copies.
  const page = execFileSync('git', ['ls-files', 'demo/web', 'console/src/app.css', 'console/static', 'console/pnpm-lock.yaml', 'console/tsconfig.json'], { encoding: 'utf8' })
    .split('\n').filter(Boolean);
  assert.ok(page.length > 25, `git lists ${page.length} files of the page`);
  assert.deepEqual(wronglySkips('console', page), []);
});

test('a migration that touches the readings runs charts', () => {
  const files = fs.readdirSync('api/migrations').map((file) => `api/migrations/${file}`)
    .filter((file) => file.endsWith('.sql') && /\bmetrics\.host_/.test(fs.readFileSync(file, 'utf8')));
  assert.ok(files.length > 0);
  assert.deepEqual(wronglySkips('charts', files), [], 'add it to the group charts-api, and to the exceptions of api');
});

test('a release that leaves the chart code alone skips charts', () => {
  assert.deepEqual(classify(map, ['CHANGELOG.md', 'console/package.json', 'go.mod', 'api/internal/api/orgs.go', 'console/src/lib/shape.ts']).skip, ['charts']);
});
