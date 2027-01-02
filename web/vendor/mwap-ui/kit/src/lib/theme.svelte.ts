// Reactive theme & movable chrome store synced with data-theme, data-chrome,
// <meta name="color-scheme">, <meta name="theme-color">, localStorage, and cross-tab storage events.

export type SchemePref = 'system' | 'light' | 'dark';
export type AccentPreset = 'teal' | 'blue' | 'violet' | 'emerald' | 'amber' | 'rose';
export type ThemePreset =
	| 'lumina'
	| 'obsidian-flow'
	| 'editorial-minimal'
	| 'warm-parchment'
	| 'light'
	| 'dark';
export type ChromeLayout = 'top-bar' | 'floating-pill' | 'left-rail' | 'minimal';

export interface ThemePresetDef {
	id: ThemePreset;
	label: string;
	subtitle: string;
	mode: 'light' | 'dark';
	statusColor: string;
	previewBg: string;
	previewSurface: string;
	previewAccent: string;
	frosted?: boolean;
}

export interface ChromeLayoutDef {
	id: ChromeLayout;
	label: string;
	description: string;
}

export const THEME_PRESETS: ReadonlyArray<ThemePresetDef> = [
	{
		id: 'lumina',
		label: 'Lumina',
		subtitle: 'Flowing daylight aurora with frosted glass cards',
		mode: 'light',
		statusColor: '#f6f7fb',
		previewBg: 'radial-gradient(circle at 20% 20%, #fbcbb2 0%, #f6f7fb 52%, #bae6fd 100%)',
		previewSurface: 'rgba(255, 255, 255, 0.82)',
		previewAccent: '#0f766e',
		frosted: true
	},
	{
		id: 'obsidian-flow',
		label: 'Obsidian Flow',
		subtitle: 'Velvet dark indigo aurora with translucent depth',
		mode: 'dark',
		statusColor: '#090c14',
		previewBg: 'radial-gradient(circle at 20% 20%, #312e81 0%, #090c14 58%, #134e4a 100%)',
		previewSurface: 'rgba(18, 23, 38, 0.82)',
		previewAccent: '#2dd4bf',
		frosted: true
	},
	{
		id: 'editorial-minimal',
		label: 'Editorial Minimal',
		subtitle: 'Crisp sunlit alabaster, whisper-soft borders',
		mode: 'light',
		statusColor: '#fafaf9',
		previewBg: '#fafaf9',
		previewSurface: '#ffffff',
		previewAccent: '#18181b'
	},
	{
		id: 'warm-parchment',
		label: 'Warm Parchment',
		subtitle: 'Warm paper canvas with classic editorial tones',
		mode: 'light',
		statusColor: '#fbf8f2',
		previewBg: '#fbf8f2',
		previewSurface: '#fffdf9',
		previewAccent: '#b45309'
	},
	{
		id: 'light',
		label: 'Classic Light',
		subtitle: 'Crisp solid surfaces with neutral daylight slate',
		mode: 'light',
		statusColor: '#f5f6f8',
		previewBg: '#f5f6f8',
		previewSurface: '#ffffff',
		previewAccent: '#1d4ed8'
	},
	{
		id: 'dark',
		label: 'Classic Dark',
		subtitle: 'Deep midnight slate with crisp contrast',
		mode: 'dark',
		statusColor: '#0b1220',
		previewBg: '#0b1220',
		previewSurface: '#131c2e',
		previewAccent: '#60a5fa'
	}
];

export const CHROME_LAYOUTS: ReadonlyArray<ChromeLayoutDef> = [
	{
		id: 'top-bar',
		label: 'Top Bar',
		description: 'Classic sticky horizontal navigation bar'
	},
	{
		id: 'floating-pill',
		label: 'Floating Pill',
		description: 'Detached translucent rounded pill header'
	},
	{
		id: 'left-rail',
		label: 'Left Rail',
		description: 'Vertical sidebar rail on desktop, compact mobile nav'
	},
	{
		id: 'minimal',
		label: 'Minimal',
		description: 'Ultra-quiet slim header maximizing viewport space'
	}
];

export const ACCENT_PRESETS: ReadonlyArray<{ id: AccentPreset; label: string; light: string; dark: string }> = [
	{ id: 'teal', label: 'Teal', light: '#0f766e', dark: '#2dd4bf' },
	{ id: 'blue', label: 'Blue', light: '#1d4ed8', dark: '#60a5fa' },
	{ id: 'violet', label: 'Violet', light: '#6d28d9', dark: '#c084fc' },
	{ id: 'emerald', label: 'Emerald', light: '#047857', dark: '#34d399' },
	{ id: 'amber', label: 'Amber', light: '#b45309', dark: '#fbbf24' },
	{ id: 'rose', label: 'Rose', light: '#be123c', dark: '#fb7185' }
];

const VALID_ACCENTS = new Set<string>(ACCENT_PRESETS.map((p) => p.id));
const THEME_MAP = new Map<string, ThemePresetDef>(THEME_PRESETS.map((t) => [t.id, t]));
const VALID_CHROMES = new Set<string>(CHROME_LAYOUTS.map((c) => c.id));

function readStoredScheme(): SchemePref {
	try {
		const raw = localStorage.getItem('color-scheme');
		if (raw === 'light' || raw === 'dark') return raw;
	} catch {
		// Ignore blocked storage.
	}
	return 'system';
}

function readStoredTheme(): ThemePreset | '' {
	try {
		const raw = localStorage.getItem('mwap-theme');
		if (raw && THEME_MAP.has(raw)) return raw as ThemePreset;
	} catch {
		// Ignore blocked storage.
	}
	return '';
}

function readStoredChrome(): ChromeLayout {
	try {
		const raw = localStorage.getItem('mwap-chrome');
		if (raw && VALID_CHROMES.has(raw)) return raw as ChromeLayout;
	} catch {
		// Ignore blocked storage.
	}
	return 'top-bar';
}

function readStoredAccent(): AccentPreset {
	try {
		const raw = localStorage.getItem('mwap-accent');
		if (raw && VALID_ACCENTS.has(raw)) return raw as AccentPreset;
	} catch {
		// Ignore blocked storage.
	}
	return 'teal';
}

function readStoredCanvasMix(): number {
	try {
		const n = Number(localStorage.getItem('mwap-canvas-mix') ?? '0');
		if (Number.isFinite(n) && n >= 0 && n <= 18) return Math.round(n);
	} catch {
		// Ignore blocked storage.
	}
	return 0;
}

function applyToDocument(
	scheme: SchemePref,
	theme: ThemePreset | '',
	chrome: ChromeLayout,
	accent: AccentPreset,
	canvasMix: number
) {
	if (typeof document === 'undefined') return;
	const root = document.documentElement;
	const presetDef = theme ? THEME_MAP.get(theme) : undefined;

	if (presetDef) {
		root.dataset.theme = presetDef.id;
	} else {
		delete root.dataset.theme;
	}

	root.dataset.chrome = chrome;
	root.dataset.accent = accent;
	root.style.setProperty('--canvas-mix', `${canvasMix}%`);

	const meta = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
	if (meta) {
		meta.content = presetDef ? presetDef.mode : scheme === 'system' ? 'light dark' : scheme;
	}

	const themeColorMeta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
	if (themeColorMeta) {
		if (presetDef) {
			themeColorMeta.content = presetDef.statusColor;
		} else {
			themeColorMeta.content = scheme === 'dark' ? '#0b1220' : '#f5f6f8';
		}
	}
}

export function createThemeStore() {
	let scheme = $state<SchemePref>('system');
	let theme = $state<ThemePreset | ''>('');
	let chrome = $state<ChromeLayout>('top-bar');
	let accent = $state<AccentPreset>('teal');
	let canvasMix = $state<number>(0);
	let systemDark = $state<boolean>(false);

	function init(): () => void {
		if (typeof window === 'undefined') return () => {};
		scheme = readStoredScheme();
		theme = readStoredTheme();
		chrome = readStoredChrome();
		accent = readStoredAccent();
		canvasMix = readStoredCanvasMix();
		applyToDocument(scheme, theme, chrome, accent, canvasMix);

		const mq = window.matchMedia('(prefers-color-scheme: dark)');
		systemDark = mq.matches;
		const onMedia = (e: MediaQueryListEvent) => {
			systemDark = e.matches;
		};
		mq.addEventListener('change', onMedia);

		const onStorage = (e: StorageEvent) => {
			if (
				e.key === 'color-scheme' ||
				e.key === 'mwap-theme' ||
				e.key === 'mwap-chrome' ||
				e.key === 'mwap-accent' ||
				e.key === 'mwap-canvas-mix' ||
				e.key === null
			) {
				scheme = readStoredScheme();
				theme = readStoredTheme();
				chrome = readStoredChrome();
				accent = readStoredAccent();
				canvasMix = readStoredCanvasMix();
				applyToDocument(scheme, theme, chrome, accent, canvasMix);
			}
		};
		window.addEventListener('storage', onStorage);

		return () => {
			mq.removeEventListener('change', onMedia);
			window.removeEventListener('storage', onStorage);
		};
	}

	function setScheme(next: SchemePref) {
		scheme = next;
		// When explicitly choosing system/light/dark scheme, clear custom theme override so light-dark works cleanly.
		theme = '';
		try {
			localStorage.removeItem('mwap-theme');
			if (next === 'system') {
				localStorage.removeItem('color-scheme');
			} else {
				localStorage.setItem('color-scheme', next);
			}
		} catch {
			// Apply even if storage is unavailable.
		}
		applyToDocument(scheme, theme, chrome, accent, canvasMix);
	}

	function setTheme(next: ThemePreset | '') {
		const def = next ? THEME_MAP.get(next) : undefined;
		theme = def ? def.id : '';
		if (def) {
			scheme = def.mode;
		}
		try {
			if (def) {
				localStorage.setItem('mwap-theme', def.id);
				localStorage.setItem('color-scheme', def.mode);
			} else {
				localStorage.removeItem('mwap-theme');
			}
		} catch {
			// Ignore blocked storage.
		}
		applyToDocument(scheme, theme, chrome, accent, canvasMix);
	}

	function setChrome(next: ChromeLayout) {
		chrome = VALID_CHROMES.has(next) ? next : 'top-bar';
		try {
			localStorage.setItem('mwap-chrome', chrome);
		} catch {
			// Ignore blocked storage.
		}
		applyToDocument(scheme, theme, chrome, accent, canvasMix);
	}

	function setAccent(next: AccentPreset) {
		accent = next;
		try {
			localStorage.setItem('mwap-accent', next);
		} catch {
			// Ignore blocked storage.
		}
		applyToDocument(scheme, theme, chrome, accent, canvasMix);
	}

	function setCanvasMix(next: number) {
		const clamped = Math.max(0, Math.min(18, Math.round(next)));
		canvasMix = clamped;
		try {
			localStorage.setItem('mwap-canvas-mix', String(clamped));
		} catch {
			// Ignore blocked storage.
		}
		applyToDocument(scheme, theme, chrome, accent, canvasMix);
	}

	return {
		get scheme() {
			return scheme;
		},
		get theme() {
			return theme;
		},
		get chrome() {
			return chrome;
		},
		get accent() {
			return accent;
		},
		get canvasMix() {
			return canvasMix;
		},
		get systemResolved(): 'light' | 'dark' {
			return systemDark ? 'dark' : 'light';
		},
		init,
		setScheme,
		setTheme,
		setChrome,
		setAccent,
		setCanvasMix
	};
}

export const themeStore = createThemeStore();
