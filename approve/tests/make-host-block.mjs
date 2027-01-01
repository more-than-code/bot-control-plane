// Writes site/host-block.js from relay/scripts/host-setup.sh: the setup page
// has no build, so the script is a file of the site. Run it after a change to
// the script: node approve/tests/make-host-block.mjs
import { readFileSync, writeFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

export function hostBlockFile(script) {
	const lines = script.split('\n').map((line) => `\t${JSON.stringify(line)},\n`);
	return `// relay/scripts/host-setup.sh, line by line. Written by approve/tests/make-host-block.mjs.\nexport const HOST_SETUP = [\n${lines.join('')}].join('\\n');\n`;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
	const script = readFileSync(new URL('../../relay/scripts/host-setup.sh', import.meta.url), 'utf8');
	writeFileSync(new URL('../site/host-block.js', import.meta.url), hostBlockFile(script));
}
