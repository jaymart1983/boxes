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
	let needsBoxCount = $state(0);
	let errorAiCount = $state(0);
	let badgeTimer: ReturnType<typeof setInterval> | null = null;
	let stopTheme: (() => void) | null = null;

	async function refreshProgressBadge() {
		if (!auth?.authenticated) return;
		try {
			const res = await apiFetch<{
				counts: { active: number; needs_box_assignment?: number; error: number };
			}>('/api/media/progress?limit=1');
			activeAiCount = res.counts.active;
			needsBoxCount = res.counts.needs_box_assignment ?? 0;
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
		window.addEventListener('boxes:pending-updated', refreshProgressBadge);
		if ('serviceWorker' in navigator) {
			navigator.serviceWorker.register('/sw.js').catch(() => {});
		}
	});

	onDestroy(() => {
		stopTheme?.();
		if (typeof window !== 'undefined') {
			window.removeEventListener('boxes:auth-updated', handleAuthUpdated);
			window.removeEventListener('boxes:pending-updated', refreshProgressBadge);
		}
		if (badgeTimer) {
			clearInterval(badgeTimer);
			badgeTimer = null;
		}
	});

	let currentPath = $derived($page.url.pathname);
	let nextPath = $derived($page.url.pathname + $page.url.search);
	let progressBadge = $derived(
		activeAiCount + needsBoxCount > 0
			? activeAiCount + needsBoxCount
			: errorAiCount > 0
				? errorAiCount
				: 0
	);
	let navItems = $derived<NavItem[]>([
		{ href: '/', label: 'Boxes' },
		{ href: '/inbox', label: 'Inbox', badge: needsBoxCount > 0 ? needsBoxCount : undefined },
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
		error={auth &&
		!auth.google_enabled &&
		!auth.dev_login_enabled &&
		!auth.passkey_enabled &&
		!auth.email_otp_enabled &&
		!auth.sms_otp_enabled &&
		!auth.totp_enabled &&
		!auth.password_auth_enabled
			? 'No sign-in methods are currently enabled on this server.'
			: ''}
		devLogin={Boolean(auth?.dev_login_enabled)}
		googleEnabled={auth?.google_enabled}
		turnstileSiteKey={auth?.turnstile_site_key ?? ''}
		publicSignup={Boolean(auth?.public_signup_enabled)}
		passwordAuthEnabled={Boolean(auth?.password_auth_enabled)}
		passkeyEnabled={Boolean(auth?.passkey_enabled)}
		emailOtpEnabled={Boolean(auth?.email_otp_enabled)}
		smsOtpEnabled={Boolean(auth?.sms_otp_enabled)}
		totpEnabled={Boolean(auth?.totp_enabled)}
		autoFetchAuthConfig={false}
		onDevSignedIn={loadAuth}
		onSignedIn={loadAuth}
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
		version={auth.version}
		showInstallPrompt={true}
		onLogout={handleLogout}
	>
		{#snippet headerActions()}
			<button class="btn btn-amber btn-sm no-print" type="button" onclick={() => (snapOpen = true)}>
				+ Capture
			</button>
		{/snippet}

		<div class="container">
			{#if needsBoxCount > 0 && currentPath !== '/inbox'}
				<div class="pending-box-banner no-print">
					<div>
						<strong>Needs Box Assignment ({needsBoxCount})</strong>
						<span class="muted" style="font-size:.86rem;">
							— AI extracted items from {needsBoxCount === 1 ? 'an import' : `${needsBoxCount} imports`} waiting for you to choose an existing box or create a new one.
						</span>
					</div>
					<a class="btn btn-amber btn-sm" href="/inbox#needs-box">Review &amp; Assign →</a>
				</div>
			{/if}
			{@render children()}
		</div>
	</AppShell>

	<QuickSnapModal bind:open={snapOpen} onUploaded={refreshProgressBadge} />
{/if}

<style>
	.pending-box-banner {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 0.65rem;
		padding: 0.7rem 0.9rem;
		margin-bottom: 1rem;
		border-radius: var(--r-md);
		background: var(--warn-bg);
		border: 1px solid var(--warn);
	}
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
