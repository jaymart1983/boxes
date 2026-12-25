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

test('AppShell stays standalone without AppSwitcher while SSO launcher helpers remain exported', () => {
  const shellSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AppShell.svelte'), 'utf8');
  const apiSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'api.ts'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  assert.equal(fs.existsSync(path.join(srcRoot, 'lib', 'components', 'AppSwitcher.svelte')), false);
  assert.doesNotMatch(shellSrc, /AppSwitcher/);
  assert.doesNotMatch(shellSrc, /ssoApps/);
  assert.doesNotMatch(indexSrc, /AppSwitcher/);
  assert.match(apiSrc, /export function buildSsoLaunchHref/);
  assert.match(apiSrc, /\/auth\/sso\/launch\?/);
  assert.match(indexSrc, /buildSsoLaunchHref/);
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

test('ProfileMenu enforces strict user-only UX lock with Profile, Account, Notifications, and mandatory Logout', () => {
  const src = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'ProfileMenu.svelte'), 'utf8');
  const shellSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AppShell.svelte'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  // Required user menu items + defaults
  assert.match(src, /profileHref\s*=\s*'\/settings#profile'/);
  assert.match(src, /accountHref\s*=\s*'\/settings#account'/);
  assert.match(src, /notificationsHref\s*=\s*'\/settings#notifications'/);
  assert.match(src, /<span>Profile<\/span>/);
  assert.match(src, /<span>Account<\/span>/);
  assert.match(src, /<span>Notifications<\/span>/);
  assert.match(src, /unreadNotifications/);
  assert.match(src, /extraUserItems/);
  assert.match(src, /role="separator"/);
  assert.match(src, /role="menu"/);
  assert.match(src, /role="menuitem"/);
  assert.match(src, /aria-expanded=\{open\}/);
  assert.match(src, /event\.key === 'Escape'/);

  // Mandatory Logout labeled "Logout" with POST /auth/logout default fallback
  assert.match(src, /'Logout'/);
  assert.match(src, /performLogout/);

  // Strict UX lock: NO Admin controls, NO Theme toggle clutter, NO AppSwitcher
  assert.doesNotMatch(src, /themeStore|cycleScheme|AppSwitcher|Admin Console|Admin Panel/i);

  // AppShell integrates ProfileMenu top-right and drops redundant sign-out buttons
  assert.match(shellSrc, /import ProfileMenu/);
  assert.match(shellSrc, /<ProfileMenu/);
  assert.doesNotMatch(shellSrc, /mob-signout/);

  // Exported from index.ts
  assert.match(indexSrc, /ProfileMenu/);
  assert.match(indexSrc, /AvatarCropModal/);
  assert.match(indexSrc, /ProfileSettingsPanel/);
  assert.match(indexSrc, /UserProfile/);
  assert.match(indexSrc, /ProfileFields/);
});

test('AvatarCropModal and ProfileSettingsPanel implement 512x512 WebP/JPEG upload and toggleable profile settings', () => {
  const cropSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AvatarCropModal.svelte'), 'utf8');
  const panelSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'ProfileSettingsPanel.svelte'), 'utf8');
  const apiSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'api.ts'), 'utf8');

  assert.match(cropSrc, /<dialog[\s\S]*class="mwap-dlg/);
  assert.match(cropSrc, /EXPORT_SIZE\s*=\s*512/);
  assert.match(cropSrc, /'image\/webp'/);
  assert.match(cropSrc, /'image\/jpeg'/);
  assert.match(cropSrc, /\/api\/me\/avatar/);
  assert.match(cropSrc, /form\.append\('file'/);
  assert.match(cropSrc, /Rotate 90°/);
  assert.match(cropSrc, /Reset/);

  assert.match(panelSrc, /GET|\/api\/me\/profile/);
  assert.match(panelSrc, /method:\s*'PATCH'/);
  assert.match(panelSrc, /method:\s*'DELETE'/);
  assert.match(panelSrc, /\/api\/me\/avatar/);
  assert.match(panelSrc, /\/auth\/logout-all/);
  assert.match(panelSrc, /activeFields\.phone/);
  assert.match(panelSrc, /activeFields\.address/);
  assert.match(panelSrc, /activeFields\.about_me/);
  assert.match(panelSrc, /activeFields\.timezone/);
  assert.match(panelSrc, /Change Photo/);
  assert.match(panelSrc, /Remove Photo/);
  assert.match(panelSrc, /Sign out all devices/);

  assert.match(apiSrc, /export interface UserProfile/);
  assert.match(apiSrc, /export interface ProfileFields/);
  assert.match(apiSrc, /profile_fields\?:\s*ProfileFields/);
  assert.match(apiSrc, /\/auth\/logout/);
});

test('Avatar presets provide >= 24 locally bundled curated icons and two-tab AvatarCropModal picker', () => {
  const presetsSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'avatar-presets.ts'), 'utf8');
  const cropSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AvatarCropModal.svelte'), 'utf8');
  const panelSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'ProfileSettingsPanel.svelte'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  // Extract preset icon IDs inside AVATAR_PRESET_ICONS array
  const arrayStart = presetsSrc.indexOf('export const AVATAR_PRESET_ICONS');
  assert.ok(arrayStart !== -1, 'AVATAR_PRESET_ICONS export missing');
  const arraySection = presetsSrc.slice(arrayStart, presetsSrc.indexOf('function parsePoints'));
  const ids = [...arraySection.matchAll(/^\s+id:\s*'([a-z0-9-]+)'/gm)].map((m) => m[1]);
  assert.ok(ids.length >= 24, `expected at least 24 preset icons, found ${ids.length}`);
  assert.equal(new Set(ids).size, ids.length, 'preset icon IDs must be unique');

  // Zero external image URLs in preset library
  assert.doesNotMatch(presetsSrc, /https?:\/\//i);

  // Two-tab picker in AvatarCropModal + Pick an Icon trigger in ProfileSettingsPanel
  assert.match(cropSrc, /role="tablist"/);
  assert.match(cropSrc, /Upload &amp; Crop Photo/);
  assert.match(cropSrc, /Pick an Icon/);
  assert.match(cropSrc, /Save Icon/);
  assert.match(cropSrc, /renderPresetAvatarToCanvas/);
  assert.match(cropSrc, /'image\/png'/);
  assert.match(panelSrc, /Pick an Icon/);
  assert.match(indexSrc, /AVATAR_PRESET_ICONS/);
});

test('PwaInstallBanner implements Android, iOS Safari, standalone guard, 14-day cooldown, and AppShell wiring', () => {
  const pwaSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'PwaInstallBanner.svelte'), 'utf8');
  const shellSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AppShell.svelte'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  assert.match(pwaSrc, /beforeinstallprompt/);
  assert.match(pwaSrc, /event\.preventDefault\(\)/);
  assert.match(pwaSrc, /deferredPrompt\.prompt\(\)/);
  assert.match(pwaSrc, /display-mode:\s*standalone/);
  assert.match(pwaSrc, /nav\.standalone === true/);
  assert.match(pwaSrc, /dismissDays\s*=\s*14/);
  assert.match(pwaSrc, /localStorage/);
  assert.match(pwaSrc, /Add to Home Screen/);
  assert.match(pwaSrc, /Share/);

  assert.match(shellSrc, /import PwaInstallBanner/);
  assert.match(shellSrc, /showInstallPrompt\s*=\s*true/);
  assert.match(shellSrc, /<PwaInstallBanner/);
  assert.match(indexSrc, /PwaInstallBanner/);
});

test('SignInCard maps only allowlisted auth_error query codes and never reflects arbitrary query text', () => {
  const signInSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'SignInCard.svelte'), 'utf8');
  const apiSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'api.ts'), 'utf8');

  assert.match(signInSrc, /window\.location\.search/);
  assert.match(signInSrc, /get\('auth_error'\)/);
  assert.match(signInSrc, /Object\.prototype\.hasOwnProperty\.call\(AUTH_ERROR_MESSAGES/);
  for (const code of ['state_expired', 'nonce_failed', 'cancelled', 'denied', 'verify_failed']) {
    assert.match(signInSrc, new RegExp(`\\b${code}:\\s*'`));
  }
  assert.match(apiSrc, /u\.searchParams\.has\('auth_error'\)/);
});
