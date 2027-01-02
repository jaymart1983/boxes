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
  assert.match(panelSrc, /Change profile photo or icon/);
  assert.match(panelSrc, /Remove photo/);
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
  assert.match(panelSrc, /<AvatarCropModal/);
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

test('SignInCard adapts registration copy when public_signup_enabled is true while keeping Turnstile gating intact', () => {
  const signInSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'SignInCard.svelte'), 'utf8');
  const apiSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'api.ts'), 'utf8');

  assert.match(apiSrc, /public_signup_enabled\?:\s*boolean/);
  assert.match(signInSrc, /publicSignup\?:\s*boolean/);
  assert.match(signInSrc, /cfg\.public_signup_enabled/);
  assert.match(signInSrc, /Sign in or register with your Google account to get started\./);
  assert.match(signInSrc, /Continue with Google/);
  assert.match(signInSrc, /New here\? Signing in with Google automatically creates your account\./);
  assert.match(signInSrc, /disabled=\{!turnstileToken \|\| busy\}/);
});

test('SignInCard supports opt-in email/password auth modes and auth_action=verify|reset auto-entry', () => {
  const signInSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'SignInCard.svelte'), 'utf8');
  const apiSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'api.ts'), 'utf8');

  assert.match(apiSrc, /password_auth_enabled\?:\s*boolean/);
  assert.match(apiSrc, /u\.searchParams\.has\('auth_action'\)/);
  assert.match(signInSrc, /passwordAuthEnabled\?:\s*boolean/);
  assert.match(signInSrc, /cfg\.password_auth_enabled/);
  assert.match(signInSrc, /get\('auth_action'\)/);
  assert.match(signInSrc, /action === 'verify' \|\| action === 'reset'/);
  assert.match(signInSrc, /\/auth\/password\/login/);
  assert.match(signInSrc, /\/auth\/password\/register/);
  assert.match(signInSrc, /\/auth\/password\/verify/);
  assert.match(signInSrc, /\/auth\/password\/forgot/);
  assert.match(signInSrc, /\/auth\/password\/reset/);
  assert.match(signInSrc, /Send Verification Email/);
  assert.match(signInSrc, /Verify & Create Account/);
  assert.match(signInSrc, /Send Reset Email/);
  assert.match(signInSrc, /Reset Password & Sign In/);
  assert.match(signInSrc, /minlength="10"/);
});

test('SignInCard avoids Svelte-interpolated pattern="{...}" and normalizes 6-digit codes cleanly', () => {
  const signInSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'SignInCard.svelte'), 'utf8');

  assert.doesNotMatch(signInSrc, /pattern="[^"]*\{/);
  assert.doesNotMatch(signInSrc, /pattern='[^']*\{/);
  assert.match(signInSrc, /maxlength="12"/);
  assert.match(signInSrc, /verifCode\.replace\(\/\\D\/g,\s*''\)/);
  assert.match(signInSrc, /\/\^\\d\{6\}\$\/\.test\(cleanCode\)/);
  assert.match(signInSrc, /Please enter the 6-digit verification code from your email\./);
});

test('ProfileSettingsPanel enforces mobile overflow protection and selectable/auto-detected IANA timezone dropdown', async () => {
  const panelSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'ProfileSettingsPanel.svelte'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');
  const tzSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'timezone.ts'), 'utf8');

  // Mobile responsive fit rules (zero horizontal overflow on 360px-412px)
  assert.match(panelSrc, /\.profile-panel,[\s\S]*?min-width:\s*0;[\s\S]*?max-width:\s*100%;/);
  assert.match(panelSrc, /\.identity-hero\s*\{[^}]*flex-wrap:\s*wrap;[^}]*min-width:\s*0;[^}]*max-width:\s*100%;/s);
  assert.match(panelSrc, /\.timezone-row\s*\{[^}]*min-width:\s*0;[^}]*max-width:\s*100%;/s);
  assert.match(panelSrc, /\.tz-pills\s*\{[^}]*flex-wrap:\s*wrap;[^}]*min-width:\s*0;[^}]*max-width:\s*100%;/s);

  // Selectable IANA timezone <select> + auto-detection + device button
  assert.match(panelSrc, /<select[\s\S]*id="mwap-profile-tz"/);
  assert.match(panelSrc, /COMMON_US_TIMEZONES/);
  assert.match(panelSrc, /inferTimezoneFromAddress/);
  assert.match(panelSrc, /Auto-detected from address/);
  assert.match(panelSrc, /Detect from address/);
  assert.match(panelSrc, /Use device timezone/);
  assert.match(tzSrc, /supportedValuesOf/);
  assert.match(indexSrc, /inferTimezoneFromAddress/);

  // Execute real runtime tests against inferTimezoneFromAddress via Node TS strip or direct import
  const { inferTimezoneFromAddress, COMMON_US_TIMEZONES } = await import('../src/lib/timezone.ts');
  assert.ok(COMMON_US_TIMEZONES.some((z) => z.value === 'America/Boise'));
  assert.equal(inferTimezoneFromAddress('123 Main St, Meridian, ID 83642'), 'America/Boise');
  assert.equal(inferTimezoneFromAddress('456 Elm Ave, Boise, ID'), 'America/Boise');
  assert.equal(inferTimezoneFromAddress('12345 Sunset Blvd, Los Angeles, CA 90028'), 'America/Los_Angeles');
  assert.equal(inferTimezoneFromAddress('789 Broadway, New York, NY'), 'America/New_York');
  assert.equal(inferTimezoneFromAddress('100 Central Ave, Phoenix, AZ 85004'), 'America/Phoenix');
  assert.equal(inferTimezoneFromAddress('Austin, Texas'), 'America/Chicago');
  assert.equal(inferTimezoneFromAddress('Denver, Colorado'), 'America/Denver');
  assert.equal(inferTimezoneFromAddress('Anchorage, AK'), 'America/Anchorage');
  assert.equal(inferTimezoneFromAddress('Honolulu, HI'), 'Pacific/Honolulu');
  assert.equal(inferTimezoneFromAddress('100 Main St in Oak Park'), null);
});

test('PwaInstallBanner hides on desktop viewports (> 768px) via JS matchMedia gate and defensive CSS', () => {
  const pwaSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'PwaInstallBanner.svelte'), 'utf8');

  assert.match(pwaSrc, /window\.matchMedia\?\.\('\(max-width:\s*768px\)'\)/);
  assert.match(pwaSrc, /isMobileViewport\s*=\s*\$state\(false\)/);
  assert.match(pwaSrc, /showAndroidBanner\s*=\s*\$derived\(isMobileViewport\s*&&/);
  assert.match(pwaSrc, /showIosBanner\s*=\s*\$derived\(isMobileViewport\s*&&/);
  assert.match(pwaSrc, /data-pwa-install-banner/);
  assert.match(pwaSrc, /@media\s*\(min-width:\s*769px\)\s*\{[\s\S]*\.pwa-banner,\s*\[data-pwa-install-banner\]\s*\{[\s\S]*display:\s*none\s*!important;/);
});

test('ProfileMenu renders non-interactive version footer with /auth/config discovery and PLATFORM_VERSION fallback', () => {
  const menuSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'ProfileMenu.svelte'), 'utf8');
  const shellSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AppShell.svelte'), 'utf8');
  const apiSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'api.ts'), 'utf8');

  assert.match(apiSrc, /export const PLATFORM_VERSION = 'v0\.15\.0'/);
  assert.match(apiSrc, /platform_version\?:\s*string/);
  assert.match(apiSrc, /app_commit\?:\s*string/);
  assert.match(menuSrc, /version\?:\s*string/);
  assert.match(menuSrc, /\/auth\/config/);
  assert.match(menuSrc, /PLATFORM_VERSION/);
  assert.match(menuSrc, /data-version-footer/);
  assert.match(menuSrc, /var\(--font-mono\)/);
  assert.match(shellSrc, /version\?:\s*string/);
  assert.match(shellSrc, /\{version\}/);
});

test('SignInCard supports Passkeys, Email/SMS OTP, TOTP, Invite auto-entry, and avoids pattern interpolation', async () => {
  const signInSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'SignInCard.svelte'), 'utf8');
  const apiSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'api.ts'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  // API config flags + exports
  for (const flag of ['passkey_enabled?: boolean', 'email_otp_enabled?: boolean', 'sms_otp_enabled?: boolean', 'totp_enabled?: boolean']) {
    assert.ok(apiSrc.includes(flag), `api.ts missing ${flag}`);
  }
  assert.match(indexSrc, /AccountSecurityPanel/);
  assert.match(indexSrc, /PasskeyCredential/);
  assert.match(indexSrc, /SecurityOverviewResponse/);
  assert.match(indexSrc, /base64urlToBuffer/);
  assert.match(indexSrc, /bufferToBase64url/);

  // Primary Passkey button + Other sign-in methods
  assert.match(signInSrc, /Sign in with Passkey/);
  assert.match(signInSrc, /\/auth\/passkey\/login\/begin/);
  assert.match(signInSrc, /\/auth\/passkey\/login\/finish/);
  assert.match(signInSrc, /navigator\.credentials\.get/);
  assert.match(signInSrc, /Other sign-in methods/);
  assert.match(signInSrc, /\/auth\/otp\/email\/start/);
  assert.match(signInSrc, /\/auth\/otp\/email\/verify/);
  assert.match(signInSrc, /\/auth\/otp\/sms\/start/);
  assert.match(signInSrc, /\/auth\/otp\/sms\/verify/);
  assert.match(signInSrc, /\/auth\/totp\/login/);
  assert.match(signInSrc, /action === 'invite'/);
  assert.match(signInSrc, /Accept Invite & Sign In/);
  assert.doesNotMatch(signInSrc, /pattern="[^"]*\{/);

  // Runtime round-trip test for base64url <-> ArrayBuffer helpers
  const { base64urlToBuffer, bufferToBase64url } = await import('../src/lib/webauthn.ts');
  const sample = new Uint8Array([0, 1, 2, 251, 252, 253, 254, 255]);
  const encoded = bufferToBase64url(sample);
  assert.doesNotMatch(encoded, /[+/=]/);
  const decoded = new Uint8Array(base64urlToBuffer(encoded));
  assert.deepEqual([...decoded], [...sample]);
});

test('AccountSecurityPanel renders Passkeys + TOTP with safe SVG data URI (zero @html) and is wired into ProfileSettingsPanel', () => {
  const secSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AccountSecurityPanel.svelte'), 'utf8');
  const panelSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'ProfileSettingsPanel.svelte'), 'utf8');

  assert.match(secSrc, /\/api\/me\/security/);
  assert.match(secSrc, /\+ Add Passkey/);
  assert.match(secSrc, /\/api\/me\/passkeys\/begin/);
  assert.match(secSrc, /\/api\/me\/passkeys\/finish/);
  assert.match(secSrc, /navigator\.credentials\.create/);
  assert.match(secSrc, /\/api\/me\/passkeys\//);
  assert.match(secSrc, /Set up Authenticator App/);
  assert.match(secSrc, /\/api\/me\/totp\/begin/);
  assert.match(secSrc, /\/api\/me\/totp\/confirm/);
  assert.match(secSrc, /\/api\/me\/totp/);
  assert.match(secSrc, /data:image\/svg\+xml;utf8,/);
  assert.match(secSrc, /alt="Authenticator QR code"/);
  assert.match(secSrc, /One-Time Recovery Codes/);
  assert.doesNotMatch(secSrc, /\{@html\b|\.innerHTML\b|pattern="[^"]*\{/);

  assert.match(panelSrc, /import AccountSecurityPanel/);
  assert.match(panelSrc, /<AccountSecurityPanel/);
});

test('ProfileSettingsPanel & AccountSecurityPanel implement Linear/Clerk master-detail UX, extraTabs, dirty save bar, and hairline rows', () => {
  const panelSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'ProfileSettingsPanel.svelte'), 'utf8');
  const secSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AccountSecurityPanel.svelte'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  // Exported ProfileSettingsTab type & extraTabs/initialTab props
  assert.match(indexSrc, /type ProfileSettingsTab/);
  assert.match(panelSrc, /export interface ProfileSettingsTab/);
  assert.match(panelSrc, /extraTabs\?:\s*ProfileSettingsTab\[\]/);
  assert.match(panelSrc, /initialTab\?:\s*string/);
  assert.match(panelSrc, /hashchange/);
  assert.match(panelSrc, /norm === 'account' \|\| norm === 'security'/);

  // Interactive 80px circular avatar overlay + quiet toast + dirty-state save bar
  assert.match(panelSrc, /width="80"\s+height="80"/);
  assert.match(panelSrc, /aria-label="Change profile photo or icon"/);
  assert.match(panelSrc, /avatar-edit-badge/);
  assert.match(panelSrc, /const isDirty = \$derived/);
  assert.match(panelSrc, /Unsaved changes/);
  assert.match(panelSrc, /Save changes/);
  assert.match(panelSrc, /Discard/);
  assert.match(panelSrc, /quiet-toast/);
  assert.match(panelSrc, /grid-template-columns:\s*210px minmax\(0, 1fr\)/);
  assert.match(panelSrc, /@media\s*\(max-width:\s*768px\)/);

  // Clerk/Vercel quiet-chrome hairline rows + collapsed-by-default passkey form
  assert.match(secSrc, /border-bottom:\s*1px solid var\(--border-subtle\)/);
  assert.match(secSrc, /showAddPasskeyForm = \$state\(false\)/);
  assert.match(secSrc, /Connected/);
  assert.match(secSrc, /Active/);
  assert.doesNotMatch(panelSrc, /\{@html\b|\.innerHTML\b/);
  assert.doesNotMatch(secSrc, /\{@html\b|\.innerHTML\b/);
});

test('SignInCard respects google_enabled=false from /auth/config while defaulting to true when omitted', () => {
  const signInSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'SignInCard.svelte'), 'utf8');
  const apiSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'api.ts'), 'utf8');

  assert.match(apiSrc, /google_enabled\?:\s*boolean/);
  assert.match(signInSrc, /googleEnabled\?:\s*boolean/);
  assert.match(signInSrc, /fetchedGoogleEnabled = \$state\(true\)/);
  assert.match(signInSrc, /typeof cfg\.google_enabled === 'boolean'/);
  assert.match(signInSrc, /\{#if effectiveGoogleEnabled\}/);
});

test('AiChatComposer implements floating double-ring pill, +, model selector, Web Speech mic, circular send/stop, and AiThreadPanel wiring', () => {
  const composerSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AiChatComposer.svelte'), 'utf8');
  const threadSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AiThreadPanel.svelte'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  // Exported from index.ts
  assert.match(indexSrc, /default as AiChatComposer,\s*type AiComposerModel/);

  // Floating double-ring pill container
  assert.match(composerSrc, /class="ai-composer-outer"/);
  assert.match(composerSrc, /class="ai-composer-inner"/);
  assert.match(composerSrc, /\.ai-composer-outer\s*\{[^}]*padding:\s*4px;[^}]*border-radius:\s*28px;/s);
  assert.match(composerSrc, /\.ai-composer-inner\s*\{[^}]*border-radius:\s*24px;/s);

  // Borderless auto-growing textarea + Enter/Shift+Enter + attachment chips + drag/drop + paste
  assert.match(composerSrc, /<textarea[\s\S]*class="ai-textarea"/);
  assert.match(composerSrc, /border:\s*none;\s*outline:\s*none;/);
  assert.match(composerSrc, /event\.key === 'Enter'/);
  assert.match(composerSrc, /!event\.shiftKey/);
  assert.match(composerSrc, /ondrop=\{handleDrop\}/);
  assert.match(composerSrc, /onpaste=\{handlePaste\}/);
  assert.match(composerSrc, /class="ai-attachments"/);

  // Bottom-left: + attachment button + Model selector pill with 4-point sparkle SVG
  assert.match(composerSrc, /allowAttachments\s*=\s*true/);
  assert.match(composerSrc, /type="file"/);
  assert.match(composerSrc, /aria-label="Attach files"/);
  assert.match(composerSrc, /onAttach\?:/);
  assert.match(composerSrc, /onPlusClick\?:/);
  assert.match(composerSrc, /export interface AiComposerModel/);
  assert.match(composerSrc, /class="ai-sparkle"/);
  assert.match(composerSrc, /role="listbox"/);
  assert.match(composerSrc, /role="option"/);
  assert.match(composerSrc, /ai-model-static/);

  // Bottom-right: Web Speech API mic button + 36x36 circular send / stop / spinner button
  assert.match(composerSrc, /SpeechRecognition/);
  assert.match(composerSrc, /webkitSpeechRecognition/);
  assert.match(composerSrc, /onVoiceAudio\?:/);
  assert.match(composerSrc, /aria-label=\{isListening \? 'Stop voice dictation' : 'Voice dictation'\}/);
  assert.match(composerSrc, /\.ai-send-btn\s*\{[^}]*width:\s*36px;[^}]*height:\s*36px;[^}]*border-radius:\s*50%;/s);
  assert.match(composerSrc, /aria-label="Send message"/);
  assert.match(composerSrc, /aria-label="Stop generating"/);
  assert.match(composerSrc, /ai-spinner/);

  // Zero raw HTML sinks
  assert.doesNotMatch(composerSrc, /\{@html\b|\.innerHTML\b|\.outerHTML\b|insertAdjacentHTML\b/);

  // Wired into AiThreadPanel
  assert.match(threadSrc, /import AiChatComposer/);
  assert.match(threadSrc, /<AiChatComposer/);
});

test('FlowBuilder pure helpers implement grid snap, alignment guides, magnetic port snap, edge guards, and autoLayoutFlow', async () => {
  const flow = await import('../src/lib/flow.ts');
  const builderSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'FlowBuilder.svelte'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  // Exports
  assert.match(indexSrc, /default as FlowBuilder/);
  assert.match(indexSrc, /autoLayoutFlow/);
  assert.match(indexSrc, /computeAlignmentSnap/);
  assert.match(indexSrc, /findNearestInputPort/);
  assert.match(indexSrc, /type FlowNode/);
  assert.match(indexSrc, /type FlowEdge/);
  assert.match(indexSrc, /type FlowPort/);
  assert.match(indexSrc, /type FlowNodeTypeDef/);
  assert.match(indexSrc, /type FlowGraph/);

  // 1. Grid snapping + pointer-to-canvas transform
  assert.equal(flow.snapToGrid(29, 20, true), 20);
  assert.equal(flow.snapToGrid(31, 20, true), 40);
  assert.equal(flow.snapToGrid(31.4, 20, false), 31);
  const pt = flow.clientToCanvasPoint(250, 170, { left: 50, top: 20 }, 40, 30, 0.8);
  assert.equal(pt.x, (250 - 50 - 40) / 0.8);
  assert.equal(pt.y, (170 - 20 - 30) / 0.8);

  // 2. Smart alignment guides within 8px (edges & centers) + grid fallback outside threshold
  const peer = { id: 'p1', kind: 'input', title: 'Peer', x: 100, y: 200, width: 240, height: 80 };
  const aligned = flow.computeAlignmentSnap(
    { id: 'd1', x: 106, y: 315, width: 240, height: 80 },
    [peer],
    { threshold: 8, gridSize: 20, snapGrid: true }
  );
  assert.equal(aligned.x, 100, 'should magnetically align X left edge within 8px');
  assert.equal(aligned.y, 320, 'unaligned Y axis should snap to 20px grid');
  assert.equal(aligned.guides.length, 1);
  assert.equal(aligned.guides[0].axis, 'x');
  assert.equal(aligned.guides[0].pos, 100);

  // Center-to-center alignment on Y within 8px
  const centerAligned = flow.computeAlignmentSnap(
    { id: 'd1', x: 423, y: 194, width: 200, height: 100 }, // peer center Y=240; drag center Y=244 -> diff 4px
    [peer],
    { threshold: 8, gridSize: 20, snapGrid: true }
  );
  assert.equal(centerAligned.y, 190, 'should align vertical centers (190 + 50 === 200 + 40)');
  assert.equal(centerAligned.x, 420, 'unaligned X should snap to 20px grid');
  assert.ok(centerAligned.guides.some((g) => g.axis === 'y' && g.pos === 240));

  // 3. Magnetic wire-port snapping (36px radius, nearest match, port type compatibility)
  const types = [
    { kind: 'src', label: 'Source', inputs: [], outputs: [{ id: 'num_out', type: 'number' }] },
    { kind: 'dst_num', label: 'Num', inputs: [{ id: 'num_in', type: 'number' }], outputs: [] },
    { kind: 'dst_str', label: 'Str', inputs: [{ id: 'str_in', type: 'string' }], outputs: [] }
  ];
  const graph = {
    nodes: [
      { id: 's', kind: 'src', title: 'S', x: 40, y: 100, width: 200, height: 80 },
      { id: 'a', kind: 'dst_num', title: 'A', x: 400, y: 100, width: 200, height: 80 }, // input center (400, 140)
      { id: 'b', kind: 'dst_num', title: 'B', x: 400, y: 220, width: 200, height: 80 }, // input center (400, 260)
      { id: 'c', kind: 'dst_str', title: 'C', x: 400, y: 100, width: 200, height: 80 }  // incompatible type
    ],
    edges: []
  };

  // Within 36px of node A input (400, 140) -> distance 25px, skips incompatible C
  const snapNear = flow.findNearestInputPort(
    { x: 380, y: 155 },
    { nodeId: 's', portId: 'num_out', port: { id: 'num_out', type: 'number' } },
    graph,
    types,
    36
  );
  assert.ok(snapNear, 'expected magnetic match within 36px');
  assert.equal(snapNear.nodeId, 'a');
  assert.equal(snapNear.portId, 'num_in');
  assert.equal(snapNear.x, 400);
  assert.equal(snapNear.y, 140);

  // Outside 36px radius -> null
  const snapFar = flow.findNearestInputPort(
    { x: 350, y: 140 },
    { nodeId: 's', portId: 'num_out', port: { id: 'num_out', type: 'number' } },
    graph,
    types,
    36
  );
  assert.equal(snapFar, null, 'expected no snap outside 36px radius');

  // 4. Self-loop, duplicate, and incompatible port guards
  assert.deepEqual(flow.canAddEdge(graph, { from: 's', to: 's' }, types), { ok: false, reason: 'self_loop' });
  assert.deepEqual(flow.canAddEdge(graph, { from: 's', fromPort: 'num_out', to: 'c', toPort: 'str_in' }, types), {
    ok: false,
    reason: 'incompatible_port'
  });
  assert.equal(flow.canAddEdge(graph, { from: 's', fromPort: 'num_out', to: 'a', toPort: 'num_in' }, types).ok, true);

  const withEdge = {
    ...graph,
    edges: [{ id: 'e1', from: 's', fromPort: 'num_out', to: 'a', toPort: 'num_in' }]
  };
  assert.deepEqual(flow.canAddEdge(withEdge, { from: 's', fromPort: 'num_out', to: 'a', toPort: 'num_in' }, types), {
    ok: false,
    reason: 'duplicate'
  });

  // 5. Horizontal DAG autoLayoutFlow (left-to-right columns, grid-snapped, cycle-safe, immutable)
  const messy = {
    nodes: [
      { id: 'out', kind: 'output', title: 'Out', x: 11, y: 17 },
      { id: 'mid', kind: 'formula', title: 'Mid', x: 505, y: 99 },
      { id: 'in1', kind: 'input', title: 'In 1', x: 900, y: 400 },
      { id: 'in2', kind: 'input', title: 'In 2', x: 800, y: 50 }
    ],
    edges: [
      { id: 'e1', from: 'in1', to: 'mid' },
      { id: 'e2', from: 'in2', to: 'mid' },
      { id: 'e3', from: 'mid', to: 'out' }
    ]
  };
  const laid = flow.autoLayoutFlow(messy, { gridSize: 20 });
  assert.equal(messy.nodes[0].x, 11, 'autoLayoutFlow must not mutate original graph');
  const byId = new Map(laid.nodes.map((n) => [n.id, n]));
  assert.ok(byId.get('in1').x < byId.get('mid').x, 'inputs should be left of middle layer');
  assert.ok(byId.get('mid').x < byId.get('out').x, 'middle layer should be left of output');
  for (const n of laid.nodes) {
    assert.equal(n.x % 20, 0, `node ${n.id} x=${n.x} must snap to 20px grid`);
    assert.equal(n.y % 20, 0, `node ${n.id} y=${n.y} must snap to 20px grid`);
  }

  // Cycle safety
  const cyclic = {
    nodes: [
      { id: 'x', kind: 'rule', title: 'X', x: 0, y: 0 },
      { id: 'y', kind: 'rule', title: 'Y', x: 0, y: 0 }
    ],
    edges: [
      { id: 'c1', from: 'x', to: 'y' },
      { id: 'c2', from: 'y', to: 'x' }
    ]
  };
  const laidCyclic = flow.autoLayoutFlow(cyclic, { gridSize: 20 });
  assert.equal(laidCyclic.nodes.length, 2);

  // 6. FlowBuilder.svelte component contract (28px port hits, alignment guides, magnetic snap, wire delete, zero @html)
  assert.match(builderSrc, /data-mwap-flow-builder/);
  assert.match(builderSrc, /\.flow-port-hit\s*\{[^}]*width:\s*28px;[^}]*height:\s*28px;/s);
  assert.match(builderSrc, /portSnapRadius\s*=\s*DEFAULT_PORT_SNAP_RADIUS/);
  assert.match(builderSrc, /flow-align-guide/);
  assert.match(builderSrc, /flow-snap-halo/);
  assert.match(builderSrc, /aria-label="Delete wire"/);
  assert.match(builderSrc, /e\.key === 'Backspace' \|\| e\.key === 'Delete'/);
  assert.doesNotMatch(builderSrc, /\{@html\b|\.innerHTML\b|\.outerHTML\b|insertAdjacentHTML\b/);
});

test('FlowBuilder multi-tab helpers implement tab creation, rename, toggle enabled, safe delete with fallback, and locked guard', async () => {
  const flow = await import('../src/lib/flow.ts');
  const builderSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'FlowBuilder.svelte'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  // Exports
  assert.match(indexSrc, /type FlowTab/);
  assert.match(indexSrc, /createFlowTab/);
  assert.match(indexSrc, /renameFlowTab/);
  assert.match(indexSrc, /toggleFlowTabEnabled/);
  assert.match(indexSrc, /deleteFlowTab/);
  assert.match(indexSrc, /updateFlowTabGraph/);
  assert.match(indexSrc, /resolveActiveFlowTab/);

  // 1. Tab creation with unique IDs and names
  const lockedTab = flow.createFlowTab([], {
    id: 'main',
    name: 'Main Cashflow',
    enabled: true,
    locked: true,
    kind: 'core'
  });
  const tab2 = flow.createFlowTab([lockedTab], { name: 'Side Hustle' });
  const tab3 = flow.createFlowTab([lockedTab, tab2]);
  assert.equal(lockedTab.id, 'main');
  assert.equal(lockedTab.locked, true);
  assert.equal(tab2.name, 'Side Hustle');
  assert.equal(tab2.enabled, true);
  assert.equal(tab3.name, 'Flow 3');
  assert.notEqual(tab2.id, tab3.id);

  let tabs = [lockedTab, tab2, tab3];

  // 2. Rename tab (valid rename + empty string guard)
  tabs = flow.renameFlowTab(tabs, tab2.id, '  Tax Reserve  ');
  assert.equal(tabs[1].name, 'Tax Reserve');
  const unchanged = flow.renameFlowTab(tabs, tab2.id, '   ');
  assert.equal(unchanged[1].name, 'Tax Reserve', 'whitespace-only rename must be ignored');

  // 3. Toggle enabled (unlocked tab toggles; locked tab refuses toggle)
  tabs = flow.toggleFlowTabEnabled(tabs, tab2.id);
  assert.equal(tabs[1].enabled, false);
  tabs = flow.toggleFlowTabEnabled(tabs, tab2.id, true);
  assert.equal(tabs[1].enabled, true);
  const lockedAttempt = flow.toggleFlowTabEnabled(tabs, lockedTab.id, false);
  assert.equal(lockedAttempt[0].enabled, true, 'locked tab must not be disabled');

  // 4. Safe delete of non-locked tab + fallback active tab selection
  const delRes = flow.deleteFlowTab(tabs, tab2.id, tab2.id);
  assert.equal(delRes.deleted, true);
  assert.equal(delRes.tabs.length, 2);
  assert.equal(delRes.activeTabId, tab3.id, 'deleting active middle tab falls back to adjacent tab');

  // Deleting last tab in list falls back to preceding tab
  const delLast = flow.deleteFlowTab(delRes.tabs, tab3.id, tab3.id);
  assert.equal(delLast.deleted, true);
  assert.equal(delLast.tabs.length, 1);
  assert.equal(delLast.activeTabId, lockedTab.id);

  // 5. Locked tab guard refuses deletion
  const lockedDel = flow.deleteFlowTab(delLast.tabs, lockedTab.id, lockedTab.id);
  assert.equal(lockedDel.deleted, false);
  assert.equal(lockedDel.tabs.length, 1);
  assert.equal(lockedDel.activeTabId, lockedTab.id);

  // 6. Active tab resolution + graph update immutability
  assert.equal(flow.resolveActiveFlowTab(tabs, 'missing')?.id, lockedTab.id);
  const updatedGraph = { nodes: [{ id: 'n1', kind: 'input', title: 'N1', x: 40, y: 40 }], edges: [] };
  const afterGraph = flow.updateFlowTabGraph(tabs, tab2.id, updatedGraph);
  assert.equal(afterGraph[1].graph.nodes.length, 1);
  assert.equal(tabs[1].graph.nodes.length, 0, 'original tabs array must remain immutable');

  // 7. FlowBuilder.svelte multi-tab UI contract
  assert.match(builderSrc, /tabs = \$bindable<FlowTab\[\] \| undefined>\(undefined\)/);
  assert.match(builderSrc, /activeTabId = \$bindable<string>\(''\)/);
  assert.match(builderSrc, /tabBarPosition = 'top'/);
  assert.match(builderSrc, /allowAddTab = true/);
  assert.match(builderSrc, /onCreateTab\?:/);
  assert.match(builderSrc, /onRenameTab\?:/);
  assert.match(builderSrc, /onToggleTabEnabled\?:/);
  assert.match(builderSrc, /onDeleteTab\?:/);
  assert.match(builderSrc, /onTestRun\?:/);
  assert.match(builderSrc, /role="tablist"/);
  assert.match(builderSrc, /class="flow-tab-dot"/);
  assert.match(builderSrc, /\{#if !tab\.locked\}/);
  assert.match(builderSrc, /aria-label="Add new flow tab"/);
});

test('v0.15.0 dynamic theme presets, prepaint.js status bar sync, AppearanceSettingsPanel, and AppShell data-chrome layouts', () => {
  const prepaintSrc = fs.readFileSync(path.join(__dirname, '..', '..', 'tokens', 'prepaint.js'), 'utf8');
  const themeSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'theme.svelte.ts'), 'utf8');
  const appearanceSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AppearanceSettingsPanel.svelte'), 'utf8');
  const shellSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'components', 'AppShell.svelte'), 'utf8');
  const indexSrc = fs.readFileSync(path.join(srcRoot, 'lib', 'index.ts'), 'utf8');

  // Exports from index.ts
  assert.match(indexSrc, /AppearanceSettingsPanel/);
  assert.match(indexSrc, /THEME_PRESETS/);
  assert.match(indexSrc, /CHROME_LAYOUTS/);
  assert.match(indexSrc, /type ThemePreset/);
  assert.match(indexSrc, /type ChromeLayout/);

  // prepaint.js supports all 6 themes + status bar theme-color + 4 data-chrome layouts
  for (const [id, color] of [
    ['warm-parchment', '#fbf8f2'],
    ['light', '#f5f6f8'],
    ['dark', '#0b1220'],
    ['lumina', '#f6f7fb'],
    ['obsidian-flow', '#090c14'],
    ['editorial-minimal', '#fafaf9']
  ]) {
    assert.ok(prepaintSrc.includes(`'${id}'`), `prepaint.js missing theme ${id}`);
    assert.ok(prepaintSrc.includes(color), `prepaint.js missing status color ${color} for ${id}`);
    assert.ok(themeSrc.includes(`id: '${id}'`), `theme.svelte.ts missing THEME_PRESETS entry ${id}`);
  }
  assert.match(prepaintSrc, /meta\[name="theme-color"\]/);
  assert.match(prepaintSrc, /dataset\.theme/);
  assert.match(prepaintSrc, /dataset\.chrome/);
  assert.match(prepaintSrc, /top-bar\|floating-pill\|left-rail\|minimal/);

  // themeStore persists mwap-theme and mwap-chrome
  assert.match(themeSrc, /mwap-theme/);
  assert.match(themeSrc, /mwap-chrome/);
  assert.match(themeSrc, /setTheme/);
  assert.match(themeSrc, /setChrome/);

  // AppearanceSettingsPanel renders live theme swatches + chrome wireframes with zero @html
  assert.match(appearanceSrc, /data-mwap-appearance-panel/);
  assert.match(appearanceSrc, /THEME_PRESETS/);
  assert.match(appearanceSrc, /CHROME_LAYOUTS/);
  assert.match(appearanceSrc, /data-theme-option=\{preset\.id\}/);
  assert.match(appearanceSrc, /data-chrome-option=\{layout\.id\}/);
  assert.doesNotMatch(appearanceSrc, /\{@html\b|\.innerHTML\b|\.outerHTML\b|insertAdjacentHTML\b/);

  // AppShell wires data-chrome and supports all 4 chrome layouts cleanly
  assert.match(shellSrc, /chrome\?:\s*ChromeLayout/);
  assert.match(shellSrc, /data-chrome=\{effectiveChrome\}/);
  assert.match(shellSrc, /data-chrome="floating-pill"/);
  assert.match(shellSrc, /data-chrome="left-rail"/);
  assert.match(shellSrc, /data-chrome="minimal"/);
  assert.match(shellSrc, /backdrop-filter:\s*blur\(var\(--surface-blur/);
});
