<script lang="ts">
	import '../app.css';
	import { onDestroy, onMount } from 'svelte';
	import { page } from '$app/stores';
	import { apiFetch, type AuthState } from '$lib/api';
	import { themeStore } from '$lib/theme.svelte';
	import QuickSnapModal from '$lib/components/QuickSnapModal.svelte';

	let { children } = $props();

	let auth = $state<AuthState | null>(null);
	let loading = $state(true);
	let devEmail = $state('dev@example.com');
	let devErr = $state('');
	let snapOpen = $state(false);
	let activeAiCount = $state(0);
	let errorAiCount = $state(0);
	let badgeTimer: ReturnType<typeof setInterval> | null = null;
	let stopTheme: (() => void) | null = null;

	async function refreshProgressBadge() {
		if (!auth?.authenticated) return;
		try {
			const res = await apiFetch<{ counts: { active: number; error: number } }>(
				'/api/media/progress?limit=1'
			);
			activeAiCount = res.counts.active;
			errorAiCount = res.counts.error;
		} catch {
			// ignore transient network errors
		}
	}

	async function loadAuth() {
		loading = true;
		try {
			auth = await apiFetch<AuthState>('/api/auth/me');
			if (auth?.authenticated) {
				refreshProgressBadge();
			}
		} catch {
			auth = null;
		} finally {
			loading = false;
		}
	}

	async function doDevLogin(e: Event) {
		e.preventDefault();
		devErr = '';
		try {
			await apiFetch('/api/auth/dev-login', {
				method: 'POST',
				body: JSON.stringify({ email: devEmail, next: $page.url.pathname + $page.url.search })
			});
			await loadAuth();
		} catch (err) {
			devErr = err instanceof Error ? err.message : 'Dev login failed';
		}
	}

	onMount(() => {
		stopTheme = themeStore.init();
		loadAuth();
		badgeTimer = setInterval(refreshProgressBadge, 6000);
		if ('serviceWorker' in navigator) {
			navigator.serviceWorker.register('/sw.js').catch(() => {});
		}
	});

	onDestroy(() => {
		stopTheme?.();
		if (badgeTimer) {
			clearInterval(badgeTimer);
			badgeTimer = null;
		}
	});

	let currentPath = $derived($page.url.pathname);
	let googleStartHref = $derived(
		`/auth/google/start?next=${encodeURIComponent($page.url.pathname + $page.url.search)}`
	);
</script>

<a class="mwap-skip" href="#main-content">Skip to main content</a>

{#if loading}
	<div class="auth-screen">
		<div class="card" style="max-width:340px; width:100%; text-align:center;">
			<p class="muted" style="margin:0;">Loading inventory...</p>
		</div>
	</div>
{:else if !auth || !auth.authenticated}
	<div class="auth-screen">
		<div class="card auth-card">
			<div class="brand-mark">BOXES</div>
			<h1 style="margin:.75rem 0 .35rem; font-size:1.5rem;">{auth?.app_name ?? 'Boxes'}</h1>
			<p class="muted" style="margin:0 0 1.25rem; line-height:1.45;">
				Private household inventory for moving boxes, storage locations, QR labels, and AI visual search.
			</p>

			{#if auth?.google_enabled}
				<a class="btn btn-primary" style="width:100%; padding:.85rem;" href={googleStartHref}>
					Sign in with Google
				</a>
			{:else}
				<div class="error-banner" style="margin-bottom:1rem;">
					Google OIDC is not configured on this server.
				</div>
			{/if}

			{#if auth?.dev_login_enabled}
				<hr style="border:0; border-top:1px solid var(--border); margin:1.25rem 0;" />
				<form onsubmit={doDevLogin} style="display:flex; flex-direction:column; gap:.6rem;">
					<label class="label" for="dev-email">Local Dev Sign-In (localhost only)</label>
					<input id="dev-email" class="input" bind:value={devEmail} type="email" required />
					{#if devErr}
						<div class="error-banner">{devErr}</div>
					{/if}
					<button class="btn" type="submit">Continue as Dev User</button>
				</form>
			{/if}
		</div>
	</div>
{:else}
	<header class="topbar no-print">
		<div class="topbar-inner">
			<a href="/" class="logo">
				<span class="logo-dot"></span>
				<span>{auth.app_name}</span>
			</a>
			<nav class="desktop-nav">
				<a href="/" class:active={currentPath === '/'}>Boxes</a>
				<a href="/locations" class:active={currentPath.startsWith('/locations')}>Locations</a>
				<a href="/progress" class:active={currentPath.startsWith('/progress')}>
					Progress
					{#if activeAiCount > 0}
						<span class="nav-pill nav-pill-amber">{activeAiCount}</span>
					{:else if errorAiCount > 0}
						<span class="nav-pill nav-pill-red">{errorAiCount}</span>
					{/if}
				</a>
				<a href="/dispositions" class:active={currentPath.startsWith('/dispositions')}>Donated / Sold</a>
				<a href="/labels" class:active={currentPath.startsWith('/labels')}>Labels</a>
				<a href="/settings" class:active={currentPath.startsWith('/settings')}>Settings</a>
			</nav>
			<div class="spacer"></div>
			<button class="btn btn-amber btn-sm" type="button" onclick={() => (snapOpen = true)}>
				+ Snap
			</button>
		</div>
	</header>

	<main id="main-content" class="container">
		{@render children()}
	</main>

	<nav class="mobile-nav no-print" aria-label="Primary navigation">
		<a href="/" class:active={currentPath === '/'}>Boxes</a>
		<a href="/locations" class:active={currentPath.startsWith('/locations')}>Locations</a>
		<button type="button" class="snap-pill" onclick={() => (snapOpen = true)}>+ Snap</button>
		<a href="/progress" class:active={currentPath.startsWith('/progress')}>
			Progress
			{#if activeAiCount > 0}
				<span class="nav-pill nav-pill-amber">{activeAiCount}</span>
			{:else if errorAiCount > 0}
				<span class="nav-pill nav-pill-red">{errorAiCount}</span>
			{/if}
		</a>
		<a href="/settings" class:active={currentPath.startsWith('/settings')}>More</a>
	</nav>

	<QuickSnapModal bind:open={snapOpen} onUploaded={refreshProgressBadge} />
{/if}

<style>
	.auth-screen {
		min-height: 100vh;
		display: grid;
		place-items: center;
		padding: 1.25rem;
	}
	.auth-card {
		width: 100%;
		max-width: 400px;
		padding: 1.75rem;
	}
	.brand-mark {
		display: inline-block;
		background: var(--ink);
		color: #fbbf24;
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-weight: 900;
		font-size: 0.85rem;
		letter-spacing: 0.12em;
		padding: 0.35rem 0.65rem;
		border-radius: 8px;
	}
	.topbar {
		position: sticky;
		top: 0;
		z-index: 30;
		background: rgba(255, 255, 255, 0.94);
		backdrop-filter: blur(8px);
		border-bottom: 1px solid var(--border);
	}
	.topbar-inner {
		max-width: 1080px;
		margin: 0 auto;
		padding: 0.65rem 1rem;
		display: flex;
		align-items: center;
		gap: 1rem;
	}
	.logo {
		display: inline-flex;
		align-items: center;
		gap: 0.5rem;
		font-weight: 800;
		font-size: 1.02rem;
	}
	.logo-dot {
		width: 12px;
		height: 12px;
		border-radius: 4px;
		background: var(--accent);
	}
	.desktop-nav {
		display: none;
		align-items: center;
		gap: 0.25rem;
	}
	.desktop-nav a {
		padding: 0.4rem 0.7rem;
		border-radius: 8px;
		font-size: 0.9rem;
		font-weight: 600;
		color: var(--muted);
	}
	.desktop-nav a.active,
	.desktop-nav a:hover {
		background: var(--surface-alt);
		color: var(--ink);
	}
	@media (min-width: 768px) {
		.desktop-nav {
			display: flex;
		}
	}
	.mobile-nav {
		position: fixed;
		left: 0;
		right: 0;
		bottom: 0;
		z-index: 40;
		background: rgba(255, 255, 255, 0.97);
		border-top: 1px solid var(--border);
		display: grid;
		grid-template-columns: repeat(5, 1fr);
		align-items: center;
		padding: 0.4rem 0.35rem calc(0.4rem + env(safe-area-inset-bottom, 0px));
		gap: 0.25rem;
	}
	.mobile-nav a {
		text-align: center;
		padding: 0.5rem 0.2rem;
		border-radius: 10px;
		font-size: 0.8rem;
		font-weight: 700;
		color: var(--muted);
	}
	.mobile-nav a.active {
		background: var(--accent-soft);
		color: var(--accent-dark);
	}
	.snap-pill {
		background: var(--amber);
		color: #ffffff;
		border: 0;
		border-radius: 999px;
		padding: 0.55rem 0.5rem;
		font-weight: 800;
		font-size: 0.82rem;
		cursor: pointer;
	}
	.nav-pill {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 18px;
		height: 18px;
		padding: 0 5px;
		border-radius: 999px;
		font-size: 0.7rem;
		font-weight: 800;
		margin-left: 4px;
		vertical-align: middle;
	}
	.nav-pill-amber {
		background: var(--amber);
		color: #ffffff;
	}
	.nav-pill-red {
		background: #b91c1c;
		color: #ffffff;
	}
	@media (min-width: 768px) {
		.mobile-nav {
			display: none;
		}
	}
</style>
