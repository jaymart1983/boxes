<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { SessionUser } from '../api.js';
	import { themeStore, type ChromeLayout, type SchemePref } from '../theme.svelte.js';
	import ProfileMenu, { type ProfileMenuItem } from './ProfileMenu.svelte';
	import PwaInstallBanner from './PwaInstallBanner.svelte';

	export interface NavItem {
		href: string;
		label: string;
		badge?: number;
	}

	interface Props {
		appName: string;
		logoSrc?: string;
		currentPath: string;
		navItems: NavItem[];
		user?: SessionUser | null;
		settingsHref?: string;
		profileHref?: string;
		accountHref?: string;
		notificationsHref?: string;
		unreadNotifications?: number;
		extraUserItems?: ProfileMenuItem[] | Snippet;
		version?: string;
		/** Optional explicit layout chrome override (`top-bar`, `floating-pill`, `left-rail`, `minimal`); defaults to `themeStore.chrome`. */
		chrome?: ChromeLayout;
		showThemeToggle?: boolean;
		showInstallPrompt?: boolean;
		headerActions?: Snippet;
		onLogout?: () => void | Promise<void>;
		children: Snippet;
	}

	let {
		appName,
		logoSrc = '/logo.svg',
		currentPath,
		navItems,
		user = null,
		settingsHref = '/settings',
		profileHref = '/settings#profile',
		accountHref = '/settings#account',
		notificationsHref = '/settings#notifications',
		unreadNotifications = 0,
		extraUserItems,
		version,
		chrome,
		showThemeToggle = true,
		showInstallPrompt = true,
		headerActions,
		onLogout,
		children
	}: Props = $props();

	function isActive(href: string): boolean {
		if (href === '/') return currentPath === '/';
		return currentPath === href || currentPath.startsWith(href + '/');
	}

	function cycleScheme() {
		const order: SchemePref[] = ['system', 'light', 'dark'];
		const next = order[(order.indexOf(themeStore.scheme) + 1) % order.length];
		themeStore.setScheme(next);
	}

	const effectiveChrome = $derived<ChromeLayout>(chrome ?? themeStore.chrome ?? 'top-bar');

	const schemeLabel = $derived(
		themeStore.scheme === 'system'
			? `Theme: Auto (${themeStore.systemResolved})`
			: themeStore.scheme === 'dark'
				? 'Theme: Dark'
				: 'Theme: Light'
	);

	const hasSettingsInNav = $derived(navItems.some((i) => i.href === settingsHref));
	const hasDesktopTopbar = $derived(Boolean(headerActions) || Boolean(user) || effectiveChrome !== 'left-rail');
</script>

<a class="mwap-skip" href="#main-content">Skip to content</a>

<div class="mwap-shell" data-chrome={effectiveChrome}>
	<aside class="mwap-sidebar" aria-label="Primary navigation">
		<a href="/" class="brand">
			{#if logoSrc}
				<img src={logoSrc} alt="" width="28" height="28" class="brand-logo" />
			{/if}
			<strong class="brand-name">{appName}</strong>
		</a>

		<nav class="nav-list">
			{#each navItems as item (item.href)}
				<a
					href={item.href}
					class="nav-link"
					class:active={isActive(item.href)}
					aria-current={isActive(item.href) ? 'page' : undefined}
				>
					<span>{item.label}</span>
					{#if item.badge && item.badge > 0}
						<span class="mwap-pill warn">{item.badge}</span>
					{/if}
				</a>
			{/each}
		</nav>

		<div class="sidebar-foot">
			{#if showThemeToggle}
				<button type="button" class="mwap-btn foot-btn" onclick={cycleScheme} aria-label="Cycle color scheme">
					{schemeLabel}
				</button>
			{/if}

			{#if settingsHref && !hasSettingsInNav}
				<a
					href={settingsHref}
					class="nav-link"
					class:active={isActive(settingsHref)}
					aria-current={isActive(settingsHref) ? 'page' : undefined}
				>
					<span>Settings</span>
				</a>
			{/if}
		</div>
	</aside>

	<div class="shell-body">
		<header class="shell-topbar" class:has-desktop-actions={hasDesktopTopbar}>
			<div class="topbar-start">
				<a href="/" class="brand topbar-brand">
					{#if logoSrc}
						<img src={logoSrc} alt="" width="24" height="24" class="brand-logo" />
					{/if}
					<strong class="brand-name">{appName}</strong>
				</a>

				<nav class="topbar-nav" aria-label="Primary navigation">
					{#each navItems as item (item.href)}
						<a
							href={item.href}
							class="top-link"
							class:active={isActive(item.href)}
							aria-current={isActive(item.href) ? 'page' : undefined}
						>
							<span>{item.label}</span>
							{#if item.badge && item.badge > 0}
								<span class="mwap-pill warn">{item.badge}</span>
							{/if}
						</a>
					{/each}
					{#if settingsHref && !hasSettingsInNav}
						<a
							href={settingsHref}
							class="top-link"
							class:active={isActive(settingsHref)}
							aria-current={isActive(settingsHref) ? 'page' : undefined}
						>
							<span>Settings</span>
						</a>
					{/if}
				</nav>
			</div>

			<div class="topbar-actions">
				{#if headerActions}
					{@render headerActions()}
				{/if}
				{#if user}
					<ProfileMenu
						{user}
						{profileHref}
						{accountHref}
						{notificationsHref}
						{unreadNotifications}
						{extraUserItems}
						{version}
						{onLogout}
					/>
				{/if}
			</div>
		</header>

		{#if showInstallPrompt}
			<PwaInstallBanner {appName} logoSrc="/icon-192.png" />
		{/if}

		<main id="main-content" class="mwap-main">
			{@render children()}
		</main>
	</div>

	<nav class="mwap-bottom-nav" aria-label="Mobile navigation">
		{#each navItems.slice(0, 5) as item (item.href)}
			<a
				href={item.href}
				class="mob-link"
				class:active={isActive(item.href)}
				aria-current={isActive(item.href) ? 'page' : undefined}
			>
				<span>{item.label}</span>
				{#if item.badge && item.badge > 0}
					<span class="mob-dot" aria-label={`${item.badge} notifications`}></span>
				{/if}
			</a>
		{/each}
	</nav>
</div>

<style>
	.brand {
		display: flex;
		align-items: center;
		gap: var(--sp-2);
		color: var(--text);
		text-decoration: none;
		padding-block: var(--sp-1);
		min-width: 0;
	}
	.brand-logo {
		width: 28px;
		height: 28px;
		border-radius: var(--r-sm);
		object-fit: contain;
		flex-shrink: 0;
	}
	.brand-name {
		font-size: var(--text-lg);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.nav-list {
		display: flex;
		flex-direction: column;
		gap: var(--sp-1);
		flex: 1;
	}
	.nav-link {
		display: flex;
		align-items: center;
		justify-content: space-between;
		min-height: var(--touch);
		padding-inline: var(--sp-3);
		border-radius: var(--r-md);
		color: var(--text);
		text-decoration: none;
		font-weight: 500;
	}
	.nav-link:hover {
		background: var(--hover);
	}
	.nav-link.active {
		background: var(--accent-soft);
		color: var(--accent);
		font-weight: 700;
	}
	.sidebar-foot {
		display: grid;
		gap: var(--sp-2);
		padding-top: var(--sp-3);
		border-top: 1px solid var(--border-subtle);
	}
	.foot-btn {
		width: 100%;
		font-size: var(--text-sm);
	}
	.shell-body {
		min-width: 0;
		display: flex;
		flex-direction: column;
	}
	.shell-topbar {
		position: sticky;
		inset-block-start: 0;
		z-index: var(--z-sticky, 20);
		display: none;
		align-items: center;
		justify-content: space-between;
		gap: var(--sp-3);
		padding: var(--sp-3) var(--sp-5);
		background: var(--surface-bg, var(--surface));
		border-bottom: 1px solid var(--border-subtle);
		backdrop-filter: blur(var(--surface-blur, 0px));
		-webkit-backdrop-filter: blur(var(--surface-blur, 0px));
		transition:
			margin var(--dur-base, 180ms) var(--ease-out, ease-out),
			border-radius var(--dur-base, 180ms) var(--ease-out, ease-out),
			box-shadow var(--dur-base, 180ms) var(--ease-out, ease-out);
	}
	.shell-topbar.has-desktop-actions {
		display: flex;
	}
	.topbar-start {
		display: flex;
		align-items: center;
		gap: var(--sp-4);
		min-width: 0;
	}
	.topbar-nav {
		display: flex;
		align-items: center;
		gap: var(--sp-1);
		flex-wrap: wrap;
		min-width: 0;
	}
	.top-link {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: 36px;
		padding: 4px 12px;
		border-radius: var(--r-pill, 999px);
		color: var(--text-muted);
		text-decoration: none;
		font-size: var(--text-sm);
		font-weight: 600;
		white-space: nowrap;
		transition: background var(--dur-fast, 120ms), color var(--dur-fast, 120ms);
	}
	.top-link:hover {
		background: var(--hover);
		color: var(--text);
	}
	.top-link.active {
		background: var(--accent-soft);
		color: var(--accent);
	}

	/* Chrome: floating-pill — detached translucent rounded pill header */
	.mwap-shell[data-chrome="floating-pill"] .shell-topbar {
		inset-block-start: var(--sp-3);
		margin: var(--sp-3) var(--sp-5) 0;
		padding: var(--sp-2) var(--sp-4);
		border-radius: var(--r-pill, 999px);
		border: var(--card-border, 1px solid var(--border-subtle));
		box-shadow: var(--shadow-float, var(--shadow-md));
	}

	/* Chrome: left-rail — vertical sidebar on desktop; topbar shows only right actions */
	.mwap-shell[data-chrome="left-rail"] .topbar-brand,
	.mwap-shell[data-chrome="left-rail"] .topbar-nav {
		display: none;
	}
	.mwap-shell[data-chrome="left-rail"] .shell-topbar.has-desktop-actions {
		justify-content: flex-end;
	}

	/* Chrome: minimal — ultra-quiet slim header maximizing content viewport */
	.mwap-shell[data-chrome="minimal"] .shell-topbar {
		padding: 6px var(--sp-4);
		background: color-mix(in oklab, var(--surface-bg, var(--surface)) 78%, transparent);
		border-bottom: 1px solid color-mix(in oklab, var(--border-subtle) 45%, transparent);
		box-shadow: none;
	}
	.mwap-shell[data-chrome="minimal"] .brand-name {
		font-size: var(--text-base);
	}
	.mwap-shell[data-chrome="minimal"] .top-link {
		min-height: 30px;
		padding: 2px 10px;
		font-size: var(--text-xs);
	}

	.topbar-actions {
		display: flex;
		align-items: center;
		gap: var(--sp-2);
		flex-wrap: wrap;
	}
	.mob-link {
		position: relative;
		min-height: var(--touch);
		display: inline-flex;
		align-items: center;
		gap: 4px;
		padding-inline: var(--sp-2);
		color: var(--text-muted);
		text-decoration: none;
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.mob-link.active {
		color: var(--accent);
	}
	.mob-dot {
		width: 6px;
		height: 6px;
		border-radius: 999px;
		background: var(--warn);
	}
	@media (max-width: 820px) {
		.shell-topbar,
		.mwap-shell[data-chrome="left-rail"] .shell-topbar,
		.mwap-shell[data-chrome="floating-pill"] .shell-topbar,
		.mwap-shell[data-chrome="minimal"] .shell-topbar {
			display: flex;
			justify-content: space-between;
			inset-block-start: 0;
			margin: 0;
			border-radius: 0;
			padding: var(--sp-2) var(--sp-4);
			padding-block-start: calc(var(--sp-2) + var(--safe-top));
		}
		.mwap-shell[data-chrome="left-rail"] .topbar-brand {
			display: flex;
		}
		.topbar-nav {
			display: none;
		}
	}
</style>
