<script lang="ts">
	import {
		ACCENT_PRESETS,
		CHROME_LAYOUTS,
		THEME_PRESETS,
		themeStore,
		type AccentPreset,
		type ChromeLayout,
		type SchemePref,
		type ThemePreset
	} from '../theme.svelte.js';

	interface Props {
		/** Show movable layout/chrome selector (`top-bar`, `floating-pill`, `left-rail`, `minimal`). Default `true`. */
		showChromeSelector?: boolean;
		/** Show WCAG AA accent preset swatches. Default `true`. */
		showAccentPicker?: boolean;
		/** Show subtle canvas tint intensity slider. Default `true`. */
		showCanvasTint?: boolean;
		/** Optional callback fired when a theme preset is selected. */
		onThemeChange?: (theme: ThemePreset | '') => void;
		/** Optional callback fired when the navigation chrome layout changes. */
		onChromeChange?: (chrome: ChromeLayout) => void;
		/** Optional callback fired when accent preset changes. */
		onAccentChange?: (accent: AccentPreset) => void;
	}

	let {
		showChromeSelector = true,
		showAccentPicker = true,
		showCanvasTint = true,
		onThemeChange,
		onChromeChange,
		onAccentChange
	}: Props = $props();

	const activeTheme = $derived<ThemePreset | ''>(
		themeStore.theme ||
			(themeStore.scheme === 'dark' ? 'dark' : themeStore.scheme === 'light' ? 'light' : '')
	);

	function selectTheme(id: ThemePreset) {
		themeStore.setTheme(id);
		onThemeChange?.(id);
	}

	function selectSystemAuto() {
		themeStore.setScheme('system');
		onThemeChange?.('');
	}

	function selectChrome(id: ChromeLayout) {
		themeStore.setChrome(id);
		onChromeChange?.(id);
	}

	function selectAccent(id: AccentPreset) {
		themeStore.setAccent(id);
		onAccentChange?.(id);
	}

	const schemeQuickOptions = $derived<Array<{ value: SchemePref; label: string }>>([
		{ value: 'system', label: `Auto (${themeStore.systemResolved})` }
	]);
</script>

<section class="mwap-card appearance-panel" aria-label="Appearance settings" data-mwap-appearance-panel="">
	<header class="ap-head">
		<div>
			<h2 class="ap-title">Appearance &amp; Layout</h2>
			<p class="ap-sub">Switch surface materials, color atmosphere, and navigation chrome live.</p>
		</div>
		{#each schemeQuickOptions as opt (opt.value)}
			<button
				type="button"
				class="mwap-btn ap-auto-btn"
				class:mwap-btn-primary={themeStore.theme === '' && themeStore.scheme === 'system'}
				aria-pressed={themeStore.theme === '' && themeStore.scheme === 'system'}
				onclick={selectSystemAuto}
			>
				{opt.label}
			</button>
		{/each}
	</header>

	<!-- Theme Preset Live Swatches -->
	<fieldset class="ap-group">
		<legend>Theme preset</legend>
		<div class="theme-grid">
			{#each THEME_PRESETS as preset (preset.id)}
				{@const selected = activeTheme === preset.id}
				<button
					type="button"
					class="theme-card"
					class:selected
					aria-pressed={selected}
					data-theme-option={preset.id}
					onclick={() => selectTheme(preset.id)}
				>
					<span
						class="theme-preview"
						style={`background:${preset.previewBg};`}
						aria-hidden="true"
					>
						<span
							class="preview-surface"
							class:frosted={preset.frosted}
							style={`background:${preset.previewSurface};`}
						>
							<span class="preview-bar" style={`background:${preset.previewAccent};`}></span>
							<span class="preview-line"></span>
							<span class="preview-line short"></span>
						</span>
					</span>
					<span class="theme-meta">
						<span class="theme-row">
							<strong class="theme-name">{preset.label}</strong>
							<span class="theme-mode">{preset.mode}</span>
						</span>
						<span class="theme-desc">{preset.subtitle}</span>
					</span>
				</button>
			{/each}
		</div>
	</fieldset>

	<!-- Movable Navigation Chrome Selector -->
	{#if showChromeSelector}
		<fieldset class="ap-group">
			<legend>Navigation layout</legend>
			<div class="chrome-grid">
				{#each CHROME_LAYOUTS as layout (layout.id)}
					{@const selected = themeStore.chrome === layout.id}
					<button
						type="button"
						class="chrome-card"
						class:selected
						aria-pressed={selected}
						data-chrome-option={layout.id}
						onclick={() => selectChrome(layout.id)}
					>
						<span class="chrome-wireframe wf-{layout.id}" aria-hidden="true">
							{#if layout.id === 'left-rail'}
								<span class="wf-rail"></span>
								<span class="wf-content"></span>
							{:else if layout.id === 'floating-pill'}
								<span class="wf-pill"></span>
								<span class="wf-content"></span>
							{:else if layout.id === 'minimal'}
								<span class="wf-slim"></span>
								<span class="wf-content"></span>
							{:else}
								<span class="wf-top"></span>
								<span class="wf-content"></span>
							{/if}
						</span>
						<span class="chrome-meta">
							<strong class="theme-name">{layout.label}</strong>
							<span class="theme-desc">{layout.description}</span>
						</span>
					</button>
				{/each}
			</div>
		</fieldset>
	{/if}

	<!-- Accent Color Swatches -->
	{#if showAccentPicker}
		<fieldset class="ap-group">
			<legend>Accent color (WCAG AA)</legend>
			<div class="accent-swatches">
				{#each ACCENT_PRESETS as preset (preset.id)}
					<button
						type="button"
						class="accent-swatch"
						class:active={themeStore.accent === preset.id}
						aria-pressed={themeStore.accent === preset.id}
						onclick={() => selectAccent(preset.id)}
					>
						<span class="accent-dot" style={`background:${preset.light};`}></span>
						<span>{preset.label}</span>
					</button>
				{/each}
			</div>
		</fieldset>
	{/if}

	<!-- Subtle Canvas Tint Slider -->
	{#if showCanvasTint}
		<div class="ap-group">
			<label class="ap-label" for="mwap-appearance-canvas-slider">
				Canvas tint intensity: <strong>{themeStore.canvasMix}%</strong>
			</label>
			<input
				id="mwap-appearance-canvas-slider"
				type="range"
				min="0"
				max="18"
				step="2"
				value={themeStore.canvasMix}
				oninput={(e) => themeStore.setCanvasMix(Number((e.currentTarget as HTMLInputElement).value))}
			/>
		</div>
	{/if}
</section>

<style>
	.appearance-panel {
		display: flex;
		flex-direction: column;
		gap: var(--sp-4, 16px);
	}

	.ap-head {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: var(--sp-3, 12px);
		flex-wrap: wrap;
	}

	.ap-title {
		margin: 0;
		font-size: var(--text-lg, 1.125rem);
		color: var(--text);
	}

	.ap-sub {
		margin: 4px 0 0;
		font-size: var(--text-sm, 0.875rem);
		color: var(--text-muted);
	}

	.ap-auto-btn {
		min-height: 36px;
		padding-inline: 12px;
		font-size: var(--text-xs, 0.75rem);
	}

	.ap-group {
		border: 0;
		padding: 0;
		margin: 0;
	}

	.ap-group legend,
	.ap-label {
		display: block;
		font-weight: 600;
		font-size: var(--text-sm, 0.875rem);
		color: var(--text);
		margin-bottom: var(--sp-2, 8px);
	}

	.theme-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(195px, 1fr));
		gap: var(--sp-3, 12px);
	}

	.theme-card {
		box-sizing: border-box;
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 10px;
		border-radius: var(--r-lg, 14px);
		border: 1.5px solid var(--border-subtle);
		background: var(--surface);
		color: var(--text);
		text-align: start;
		cursor: pointer;
		transition:
			border-color var(--dur-fast, 120ms) var(--ease-out, ease-out),
			box-shadow var(--dur-fast, 120ms) var(--ease-out, ease-out),
			transform var(--dur-fast, 120ms) var(--ease-out, ease-out);
	}

	.theme-card:hover {
		border-color: var(--border);
	}

	.theme-card.selected {
		border-color: var(--accent);
		box-shadow: 0 0 0 3px color-mix(in oklab, var(--accent) 20%, transparent);
	}

	.theme-preview {
		display: flex;
		align-items: center;
		justify-content: center;
		height: 64px;
		padding: 10px;
		border-radius: 10px;
		border: 1px solid color-mix(in oklab, var(--border-subtle) 75%, transparent);
		forced-color-adjust: none;
	}

	.preview-surface {
		width: 100%;
		height: 100%;
		padding: 7px 9px;
		border-radius: 7px;
		border: 1px solid rgba(148, 163, 184, 0.28);
		display: flex;
		flex-direction: column;
		justify-content: center;
		gap: 5px;
		box-shadow: 0 2px 8px rgba(15, 23, 42, 0.08);
	}

	.preview-surface.frosted {
		backdrop-filter: blur(8px);
		-webkit-backdrop-filter: blur(8px);
	}

	.preview-bar {
		width: 34%;
		height: 5px;
		border-radius: 999px;
	}

	.preview-line {
		width: 78%;
		height: 4px;
		border-radius: 999px;
		background: rgba(148, 163, 184, 0.45);
	}

	.preview-line.short {
		width: 52%;
		opacity: 0.7;
	}

	.theme-meta,
	.chrome-meta {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}

	.theme-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 6px;
	}

	.theme-name {
		font-size: var(--text-sm, 0.875rem);
		color: var(--text);
	}

	.theme-mode {
		font-size: 10px;
		font-weight: 700;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		padding: 1px 6px;
		border-radius: var(--r-pill, 999px);
		background: var(--surface-subtle);
		color: var(--text-muted);
	}

	.theme-desc {
		font-size: var(--text-xs, 0.75rem);
		color: var(--text-muted);
		line-height: 1.35;
	}

	.chrome-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
		gap: var(--sp-2, 8px);
	}

	.chrome-card {
		box-sizing: border-box;
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 10px;
		border-radius: var(--r-md, 10px);
		border: 1.5px solid var(--border-subtle);
		background: var(--surface);
		color: var(--text);
		text-align: start;
		cursor: pointer;
		transition: border-color var(--dur-fast, 120ms), box-shadow var(--dur-fast, 120ms);
	}

	.chrome-card:hover {
		border-color: var(--border);
	}

	.chrome-card.selected {
		border-color: var(--accent);
		background: var(--accent-soft);
	}

	.chrome-wireframe {
		position: relative;
		display: flex;
		flex-direction: column;
		gap: 5px;
		height: 46px;
		padding: 5px;
		border-radius: 7px;
		background: var(--surface-subtle);
		border: 1px solid var(--border-subtle);
	}

	.chrome-wireframe.wf-left-rail {
		flex-direction: row;
	}

	.wf-top {
		height: 9px;
		border-radius: 3px;
		background: var(--accent);
		opacity: 0.7;
	}

	.wf-pill {
		height: 9px;
		width: 82%;
		margin-inline: auto;
		border-radius: 999px;
		background: var(--accent);
		opacity: 0.75;
	}

	.wf-rail {
		width: 18px;
		height: 100%;
		border-radius: 3px;
		background: var(--accent);
		opacity: 0.7;
		flex-shrink: 0;
	}

	.wf-slim {
		height: 4px;
		border-radius: 2px;
		background: var(--accent);
		opacity: 0.6;
	}

	.wf-content {
		flex: 1;
		border-radius: 4px;
		background: var(--surface);
		border: 1px solid var(--border-subtle);
	}

	.accent-swatches {
		display: flex;
		flex-wrap: wrap;
		gap: var(--sp-2, 8px);
	}

	.accent-swatch {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		min-height: var(--touch, 44px);
		padding-inline: 12px;
		border-radius: var(--r-pill, 999px);
		border: 1px solid var(--border-subtle);
		background: var(--surface-raised, var(--surface));
		color: var(--text);
		font-size: var(--text-sm, 0.875rem);
		cursor: pointer;
	}

	.accent-swatch.active {
		border-color: var(--accent);
		background: var(--accent-soft);
		font-weight: 600;
	}

	.accent-dot {
		width: 14px;
		height: 14px;
		border-radius: 999px;
		forced-color-adjust: none;
	}
</style>
