import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const css = fs.readFileSync(path.join(__dirname, '../src/styles/mwap-tokens.css'), 'utf8');

function parseLightDarkTokens(source) {
  const tokens = {};
  const re = /(--[a-z0-9-]+)\s*:\s*light-dark\(\s*(#[0-9a-fA-F]{6})\s*,\s*(#[0-9a-fA-F]{6})\s*\)/g;
  for (const m of source.matchAll(re)) {
    tokens[m[1]] = { light: m[2].toLowerCase(), dark: m[3].toLowerCase() };
  }
  return tokens;
}

function parseThemeBlock(source, themeId) {
  const re = new RegExp(`:root\\[data-theme="${themeId}"\\]\\s*\\{([\\s\\S]*?)\\}`, 'm');
  const match = source.match(re);
  assert.ok(match, `Missing :root[data-theme="${themeId}"] block in mwap-tokens.css`);
  const block = match[1];
  const modeMatch = block.match(/color-scheme:\s*(light|dark)/);
  assert.ok(modeMatch, `Theme ${themeId} must declare color-scheme: light|dark`);
  const hexTokens = {};
  for (const m of block.matchAll(/(--[a-z0-9-]+)\s*:\s*(#[0-9a-fA-F]{6})\s*;/g)) {
    hexTokens[m[1]] = m[2].toLowerCase();
  }
  return { mode: modeMatch[1], block, hexTokens };
}

function hexToRgb(hex) {
  const n = parseInt(hex.slice(1), 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}

function relLuminance(hex) {
  const [r, g, b] = hexToRgb(hex).map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrastRatio(hexA, hexB) {
  const l1 = relLuminance(hexA);
  const l2 = relLuminance(hexB);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

test('declares canonical @layer cascade order', () => {
  assert.match(
    css,
    /@layer\s+tokens,\s*base,\s*components,\s*layout,\s*pages,\s*overrides;/,
    'mwap-tokens.css must declare the 6 canonical cascade layers first'
  );
});

test('avoids global * reset and avoids oklch neutral color-mix', () => {
  assert.doesNotMatch(css, /^\s*\*\s*\{/m, 'must not define a global * reset');
  assert.doesNotMatch(css, /color-mix\(\s*in\s+oklch/i, 'must use color-mix(in oklab, ...)');
});

test('declares all v0.15.0 material depth, flowing canvas, and surface tokens', () => {
  for (const tok of [
    '--bg-image',
    '--surface-bg',
    '--surface-blur',
    '--surface-sheen',
    '--card-border',
    '--shadow-card',
    '--shadow-float',
    '--shadow-glow',
    '--btn-bg',
    '--btn-hover-bg',
    '--btn-radius'
  ]) {
    assert.ok(css.includes(`${tok}:`), `mwap-tokens.css missing material token ${tok}`);
  }
  assert.match(css, /background-image:\s*var\(--bg-image\)/);
  assert.match(css, /backdrop-filter:\s*blur\(var\(--surface-blur\)\)/);
});

test('all text and accent tokens satisfy WCAG 2.1 AA contrast (>= 4.5:1) in light and dark', () => {
  const t = parseLightDarkTokens(css);
  for (const mode of ['light', 'dark']) {
    for (const fg of ['--text', '--text-muted']) {
      for (const bg of ['--bg', '--surface']) {
        const ratio = contrastRatio(t[fg][mode], t[bg][mode]);
        assert.ok(
          ratio >= 4.5,
          `${mode}: ${fg} (${t[fg][mode]}) on ${bg} (${t[bg][mode]}) contrast ${ratio.toFixed(2)} < 4.5`
        );
      }
    }

    for (const accent of ['--accent-teal', '--accent-blue', '--accent-violet', '--accent-emerald', '--accent-amber', '--accent-rose']) {
      const ratio = contrastRatio(t[accent][mode], t['--accent-ink'][mode]);
      assert.ok(
        ratio >= 4.5,
        `${mode}: ${accent} (${t[accent][mode]}) vs --accent-ink (${t['--accent-ink'][mode]}) contrast ${ratio.toFixed(2)} < 4.5`
      );
    }

    // UI border contrast >= 3:1 against --surface (WCAG 1.4.11).
    const borderRatio = contrastRatio(t['--border'][mode], t['--surface'][mode]);
    assert.ok(
      borderRatio >= 3.0,
      `${mode}: --border (${t['--border'][mode]}) vs --surface (${t['--surface'][mode]}) contrast ${borderRatio.toFixed(2)} < 3.0`
    );

    // Status text vs status backgrounds >= 4.5:1.
    for (const status of ['ok', 'warn', 'danger', 'info']) {
      const ratio = contrastRatio(t[`--${status}`][mode], t[`--${status}-bg`][mode]);
      assert.ok(
        ratio >= 4.5,
        `${mode}: --${status} on --${status}-bg contrast ${ratio.toFixed(2)} < 4.5`
      );
    }
  }
});

test('all theme presets (warm-parchment, lumina, obsidian-flow, editorial-minimal) satisfy WCAG 2.1 AA contrast', () => {
  const baseTokens = parseLightDarkTokens(css);
  const presets = [
    { id: 'warm-parchment', expectedMode: 'light', expectedBg: '#fbf8f2', expectsBlur: false },
    { id: 'lumina', expectedMode: 'light', expectedBg: '#f6f7fb', expectsBlur: true },
    { id: 'obsidian-flow', expectedMode: 'dark', expectedBg: '#090c14', expectsBlur: true },
    { id: 'editorial-minimal', expectedMode: 'light', expectedBg: '#fafaf9', expectsBlur: false }
  ];

  for (const preset of presets) {
    const parsed = parseThemeBlock(css, preset.id);
    assert.equal(parsed.mode, preset.expectedMode, `${preset.id} color-scheme mismatch`);
    assert.equal(parsed.hexTokens['--bg'], preset.expectedBg, `${preset.id} --bg mismatch`);

    if (preset.expectsBlur) {
      assert.match(parsed.block, /--surface-blur:\s*(1[6-9]|20)px/, `${preset.id} must configure 16-20px --surface-blur`);
      assert.match(parsed.block, /--bg-image:\s*radial-gradient\(/, `${preset.id} must configure radial-gradient --bg-image`);
    }

    for (const fg of ['--text', '--text-muted']) {
      for (const bg of ['--bg', '--surface']) {
        const ratio = contrastRatio(parsed.hexTokens[fg], parsed.hexTokens[bg]);
        assert.ok(
          ratio >= 4.5,
          `${preset.id}: ${fg} (${parsed.hexTokens[fg]}) on ${bg} (${parsed.hexTokens[bg]}) contrast ${ratio.toFixed(2)} < 4.5`
        );
      }
    }

    const borderRatio = contrastRatio(parsed.hexTokens['--border'], parsed.hexTokens['--surface']);
    assert.ok(
      borderRatio >= 3.0,
      `${preset.id}: --border (${parsed.hexTokens['--border']}) vs --surface (${parsed.hexTokens['--surface']}) contrast ${borderRatio.toFixed(2)} < 3.0`
    );

    const accentInk = parsed.hexTokens['--accent-ink'];
    for (const accent of ['--accent-teal', '--accent-blue', '--accent-violet', '--accent-emerald', '--accent-amber', '--accent-rose']) {
      const accentColor = baseTokens[accent][parsed.mode];
      const ratio = contrastRatio(accentColor, accentInk);
      assert.ok(
        ratio >= 4.5,
        `${preset.id}: ${accent} (${accentColor}) vs --accent-ink (${accentInk}) contrast ${ratio.toFixed(2)} < 4.5`
      );
    }
  }
});
