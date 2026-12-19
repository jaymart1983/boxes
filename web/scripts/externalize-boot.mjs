// Move SvelteKit's inline boot script out of build/index.html into /_app/boot.<hash>.js
// so our strict "script-src 'self'" CSP never blocks app startup.
import { createHash } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const buildDir = fileURLToPath(new URL('../build/', import.meta.url));
const pagePath = buildDir + 'index.html';
const html = readFileSync(pagePath, 'utf8');

const inline = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)];
if (inline.length !== 1) {
	console.error(`externalize-boot: expected 1 inline script in build/index.html, found ${inline.length}.`);
	process.exit(1);
}

const body = inline[0][1].trim() + '\n';
const hash = createHash('sha256').update(body).digest('hex').slice(0, 12);
const name = `_app/boot.${hash}.js`;
writeFileSync(buildDir + name, body);
writeFileSync(pagePath, html.replace(inline[0][0], `<script src="/${name}"></script>`));

if (/<script>/.test(readFileSync(pagePath, 'utf8'))) {
	console.error('externalize-boot: build/index.html still contains an inline script.');
	process.exit(1);
}
console.log(`externalize-boot: moved boot script to /${name}.`);
