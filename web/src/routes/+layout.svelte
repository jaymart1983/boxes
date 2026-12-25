<script lang="ts">
	import '../app.css';
	import { onDestroy, onMount } from 'svelte';
	import { page } from '$app/stores';
	import { AppShell, SignInCard, type NavItem } from '@mwap/ui';
	import { apiFetch, fetchAuthState, type AuthState, type AuthUser } from '$lib/api';
	import { themeStore } from '$lib/theme.svelte';
	import QuickSnapModal from '$lib/components/QuickSnapModal.svelte';

	let { children } = $props();

	let auth = $state<AuthState | null>(null);
	let loading = $state(true);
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
			auth = await fetchAuthState();
			if (auth?.authenticated) {
				refreshProgressBadge();
			}
		} catch {
			auth = null;
		} finally {
			loading = false;
		}
	}

	async function handleLogout() {
		try {
			await apiFetch('/auth/logout', { method: 'POST' });
		} catch {
			// reload auth state regardless of network response
		} finally {
			await loadAuth();
		}
	}

	function handleAuthUpdated(event: Event) {
		const updated = (event as CustomEvent<AuthUser>).detail;
		if (auth && updated) {
			auth = { ...auth, user: updated };
		}
	}

	onMount(() => {
		stopTheme = themeStore.init();
		loadAuth();
		badgeTimer = setInterval(refreshProgressBadge, 6000);
		window.addEventListener('boxes:auth-updated', handleAuthUpdated);
		if ('serviceWorker' in navigator) {
			navigator.serviceWorker.register('/sw.js').catch(() => {});
		}
	});

	onDestroy(() => {
		stopTheme?.();
		if (typeof window !== 'undefined') {
			window.removeEventListener('boxes:auth-updated', handleAuthUpdated);
		}
		if (badgeTimer) {
			clearInterval(badgeTimer);
			badgeTimer = null;
		}
	});

	let currentPath = $derived($page.url.pathname);
	let nextPath = $derived($page.url.pathname + $page.url.search);
	let progressBadge = $derived(activeAiCount > 0 ? activeAiCount : errorAiCount > 0 ? errorAiCount : 0);
	let navItems = $derived<NavItem[]>([
		{ href: '/', label: 'Boxes' },
		{ href: '/locations', label: 'Locations' },
		{ href: '/progress', label: 'Progress', badge: progressBadge || undefined },
		{ href: '/dispositions', label: 'Donated / Sold' },
		{ href: '/settings', label: 'Settings' },
		{ href: '/labels', label: 'Labels' }
	]);
</script>

{#if loading}
	<div class="auth-screen">
		<div class="card" style="max-width:340px; width:100%; text-align:center;">
			<p class="muted" style="margin:0;">Loading inventory...</p>
		</div>
	</div>
{:else if !auth || !auth.authenticated}
	<SignInCard
		appName={auth?.app_name ?? 'Boxes'}
		tagline="Private household inventory for moving boxes, storage locations, QR labels, and AI visual search."
		logoSrc="/logo.svg"
		{nextPath}
		error={auth && !auth.google_enabled && !auth.dev_login_enabled
			? 'Google OIDC is not configured on this server.'
			: ''}
		devLogin={Boolean(auth?.dev_login_enabled)}
		turnstileSiteKey={auth?.turnstile_site_key ?? ''}
		autoFetchAuthConfig={false}
		onDevSignedIn={loadAuth}
	/>
{:else}
	<AppShell
		appName={auth.app_name}
		logoSrc="/logo.svg"
		{currentPath}
		{navItems}
		user={auth.user}
		profileHref="/settings#profile"
		accountHref="/settings#account"
		notificationsHref="/settings#notifications"
		showInstallPrompt={true}
		onLogout={handleLogout}
	>
		{#snippet headerActions()}
			<button class="btn btn-amber btn-sm no-print" type="button" onclick={() => (snapOpen = true)}>
				+ Snap
			</button>
		{/snippet}

		<div class="container">
			{@render children()}
		</div>
	</AppShell>

	<QuickSnapModal bind:open={snapOpen} onUploaded={refreshProgressBadge} />
{/if}

<style>
	.auth-screen {
		min-height: 100dvh;
		display: grid;
		place-items: center;
		padding: 1.25rem;
	}
	@media print {
		:global(.mwap-sidebar),
		:global(.shell-topbar),
		:global(.mwap-bottom-nav) {
			display: none !important;
		}
		:global(.mwap-shell) {
			display: block !important;
		}
		:global(.mwap-main) {
			padding: 0 !important;
		}
	}
</style>
