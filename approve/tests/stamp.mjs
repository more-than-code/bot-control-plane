// Puts one short name of all scripts and styles after each of their addresses
// (?v=…), so that a browser never runs files of two versions together: what it
// kept from an earlier publish has another address. Run it after a change to
// any of them: node approve/tests/stamp.mjs
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

const STAMP = /(from '\.\/[a-z-]+\.js|(?:src|href)="\/[a-z-]+\.(?:js|css))(?:\?v=[0-9a-f]*)?(?=['"])/g;

/** The files of the site, {name: text}, with the stamp that belongs to them. */
export function stamped(files) {
	const bare = Object.entries(files).map(([name, text]) => [name, text.replace(STAMP, '$1')]).sort(([a], [b]) => (a < b ? -1 : 1));
	const hash = createHash('sha256').update(JSON.stringify(bare.filter(([name]) => /\.(js|css)$/.test(name)))).digest('hex').slice(0, 12);
	return Object.fromEntries(bare.map(([name, text]) => [name, text.replace(STAMP, `$1?v=${hash}`)]));
}

export function siteFiles(site) {
	return Object.fromEntries(readdirSync(site).filter((name) => /\.(html|js|css)$/.test(name)).map((name) => [name, readFileSync(new URL(name, site), 'utf8')]));
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
	const site = new URL('../site/', import.meta.url);
	for (const [name, text] of Object.entries(stamped(siteFiles(site)))) writeFileSync(new URL(name, site), text);
}
