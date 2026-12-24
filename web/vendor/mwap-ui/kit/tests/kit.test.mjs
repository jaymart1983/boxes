import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const srcRoot = path.join(__dirname, '..', 'src');

function walkFiles(dir) {
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walkFiles(full));
    else out.push(full);
  }
  return out;
}

test('zero raw HTML injection sinks in @mwap/ui', () => {
  const forbidden = [/\{@html\b/, /\.innerHTML\b/, /\.outerHTML\b/, /insertAdjacentHTML\b/];
  for (const file of walkFiles(srcRoot)) {
    const content = fs.readFileSync(file, 'utf8');
    for (const re of forbidden) {
      assert.doesNotMatch(content, re, `Forbidden raw HTML sink ${re} found in ${file}`);
    }
  }
});

test('SignInCard gates Turnstile only when site key is configured and submits cf-turnstile-response', () => {
  const src = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'SignInCard.svelte'), 'utf8');
  assert.match(src, /turnstileSiteKey/);
  assert.match(src, /https:\/\/challenges\.cloudflare\.com\/turnstile\/v0\/api\.js\?render=explicit/);
  assert.match(src, /name="cf-turnstile-response"/);
  assert.match(src, /action="\/auth\/google\/start"/);
  assert.match(src, /disabled=\{!turnstileToken \|\| busy\}/);
  assert.match(src, /\/auth\/config/);
});

test('AppSwitcher routes federated apps through /auth/sso/launch and AppShell integrates it', () => {
  const switcherSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AppSwitcher.svelte'), 'utf8');
  const shellSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AppShell.svelte'), 'utf8');
  const apiSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'api.ts'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  assert.match(switcherSrc, /buildSsoLaunchHref\(app\.slug\)/);
  assert.match(switcherSrc, /role="menu"/);
  assert.match(switcherSrc, /role="menuitem"/);
  assert.match(shellSrc, /import AppSwitcher from '\.\/AppSwitcher\.svelte'/);
  assert.match(shellSrc, /ssoApps/);
  assert.match(apiSrc, /\/auth\/sso\/launch\?/);
  assert.match(indexSrc, /AppSwitcher/);
  assert.match(indexSrc, /SSOApp/);
});

test('tokens.css and SignInCard enforce box-sizing: border-box on <a> and .mwap-btn to prevent width: 100% overflow', () => {
  const tokensCss = fs.readFileSync(path.join(__dirname, '..', '..', 'tokens', 'tokens.css'), 'utf8');
  const signInSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'SignInCard.svelte'), 'utf8');

  assert.match(tokensCss, /dialog,\s*a,\s*input,\s*select,\s*textarea,\s*button\s*\{\s*box-sizing:\s*border-box;/);
  assert.match(tokensCss, /\.mwap-btn\s*\{[^}]*box-sizing:\s*border-box;/s);
  assert.match(signInSrc, /\.signin-google\s*\{[^}]*box-sizing:\s*border-box;/s);
  assert.match(signInSrc, /\.signin-dev\s*\{[^}]*box-sizing:\s*border-box;/s);
});
