<script lang="ts">
	import { onMount } from 'svelte';
	import { AppearanceSettingsPanel, ProfileSettingsPanel, type ProfileSettingsTab } from '@mwap/ui';
	import { apiFetch, fetchAuthState, type AuthState, type AuthUser } from '$lib/api';

	interface PatRow {
		id: string;
		name: string;
		display_prefix: string;
		scopes: string[];
		expires_at?: string | null;
		last_used_at?: string | null;
		created_at: string;
	}

	interface OAuthClientRow {
		client_id: string;
		client_name: string;
		redirect_uris: string[];
		registration_mode: string;
		status: string;
		approved_at?: string | null;
		last_used_at?: string | null;
		created_at: string;
	}

	let auth = $state<AuthState | null>(null);
	let mcpUrl = $state('');
	let pats = $state<PatRow[]>([]);
	let clients = $state<OAuthClientRow[]>([]);
	let activeAiCount = $state(0);
	let needsBoxCount = $state(0);
	let errorMsg = $state('');
	let okMsg = $state('');

	let patName = $state('');
	let patWrite = $state(true);
	let newlyMintedPat = $state('');

	let clientName = $state('');
	let clientRedirects = $state('');
	let newlyMintedClient = $state<{ client_id: string; client_secret: string } | null>(null);

	async function load() {
		try {
			const [me, mcpRes, progRes] = await Promise.all([
				fetchAuthState(),
				apiFetch<{ mcp_url: string; clients: OAuthClientRow[]; pats: PatRow[] }>('/api/settings/mcp'),
				apiFetch<{ counts?: { active?: number; needs_box_assignment?: number } }>(
					'/api/media/progress?limit=1'
				).catch(() => ({ counts: { active: 0, needs_box_assignment: 0 } }))
			]);
			auth = me;
			mcpUrl = mcpRes.mcp_url;
			clients = mcpRes.clients ?? [];
			pats = mcpRes.pats ?? [];
			activeAiCount = progRes.counts?.active ?? 0;
			needsBoxCount = progRes.counts?.needs_box_assignment ?? 0;
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load settings.';
		}
	}

	async function createPat(e: Event) {
		e.preventDefault();
		errorMsg = '';
		newlyMintedPat = '';
		try {
			const scopes = patWrite ? ['read', 'write'] : ['read'];
			const res = await apiFetch<{ token: string }>('/api/settings/mcp/pats', {
				method: 'POST',
				body: JSON.stringify({ name: patName.trim(), scopes })
			});
			newlyMintedPat = res.token;
			patName = '';
			await load();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not create token.';
		}
	}

	async function revokePat(id: string) {
		await apiFetch(`/api/settings/mcp/pats/${encodeURIComponent(id)}`, { method: 'DELETE' });
		okMsg = 'Token revoked.';
		await load();
	}

	async function createOAuthClient(e: Event) {
		e.preventDefault();
		errorMsg = '';
		newlyMintedClient = null;
		try {
			const redirect_uris = clientRedirects
				.split(/\s+/)
				.map((s) => s.trim())
				.filter(Boolean);
			const res = await apiFetch<{ client_id: string; client_secret: string }>(
				'/api/settings/mcp/static-clients',
				{
					method: 'POST',
					body: JSON.stringify({ client_name: clientName.trim(), redirect_uris })
				}
			);
			newlyMintedClient = res;
			clientName = '';
			clientRedirects = '';
			await load();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not create OAuth client.';
		}
	}

	async function revokeClient(clientId: string) {
		await apiFetch(`/api/settings/mcp/clients/${encodeURIComponent(clientId)}`, { method: 'DELETE' });
		okMsg = 'Disconnected AI client and revoked its keys.';
		await load();
	}

	function handleProfileUpdated(updated: AuthUser) {
		if (auth) {
			auth = { ...auth, user: updated };
		}
		if (typeof window !== 'undefined') {
			window.dispatchEvent(new CustomEvent<AuthUser>('boxes:auth-updated', { detail: updated }));
		}
	}

	async function logout(all: boolean) {
		await apiFetch(all ? '/auth/logout-all' : '/auth/logout', { method: 'POST' });
		window.location.assign('/');
	}

	async function copyText(val: string, label: string) {
		await navigator.clipboard.writeText(val);
		okMsg = `Copied ${label}.`;
	}

	function formatDate(iso: string | null | undefined): string {
		if (!iso) return '';
		try {
			return new Date(iso).toLocaleDateString();
		} catch {
			return '';
		}
	}

	const extraTabs = $derived<ProfileSettingsTab[]>([
		{
			id: 'notifications',
			label: 'Notifications & AI Activity',
			icon: 'bell',
			content: notificationsTab
		},
		{
			id: 'appearance',
			label: 'Appearance',
			icon: 'palette',
			content: appearanceTab
		},
		{
			id: 'mcp',
			label: 'Connected AI / MCP',
			icon: 'plug',
			content: mcpTab
		}
	]);

	onMount(load);
</script>

{#snippet notificationsTab()}
	<section class="settings-section">
		<header class="section-head">
			<h2>Notifications &amp; AI Activity</h2>
			<p class="muted">
				Monitor background photo, video, and audio cataloging jobs and review unassigned phone shares.
			</p>
		</header>

		<div class="activity-grid">
			<div class="activity-card">
				<span class="activity-label">Evaluating Now</span>
				<strong class="activity-value">{activeAiCount}</strong>
			</div>
			<div class="activity-card">
				<span class="activity-label">Needs Box Assignment</span>
				<strong class="activity-value">{needsBoxCount}</strong>
			</div>
		</div>

		<div class="row" style="margin-top:.85rem;">
			<a class="btn btn-primary btn-sm" href="/progress">View AI Progress Queue</a>
			<a class="btn btn-sm" href="/inbox#needs-box">Open Quick Capture Inbox</a>
		</div>
	</section>
{/snippet}

{#snippet appearanceTab()}
	<section class="settings-section">
		<AppearanceSettingsPanel />
	</section>
{/snippet}

{#snippet mcpTab()}
	<section class="settings-section">
		{#if errorMsg}<div class="error-banner">{errorMsg}</div>{/if}
		{#if okMsg}<div class="ok-banner">{okMsg}</div>{/if}

		<div class="card">
			<div class="row" style="margin-bottom:.45rem;">
				<h2 style="margin:0; font-size:1.05rem;">1-Click MCP Connection</h2>
				<span class="badge badge-teal">Auto OAuth 2.1</span>
			</div>
			<p class="muted" style="margin:0 0 .75rem; font-size:.9rem; line-height:1.45;">
				Paste this URL into Antigravity, Gemini, Claude, or any MCP client. Sign in when prompted and click
				<strong>Approve &amp; Connect</strong> — no manual Client IDs or secrets needed.
			</p>
			<div class="row">
				<code class="code-pill" style="flex:1;">{mcpUrl}</code>
				<button class="btn btn-primary btn-sm" type="button" onclick={() => copyText(mcpUrl, 'MCP URL')}>
					Copy MCP URL
				</button>
			</div>
		</div>

		<div class="card">
			<h2 style="margin:0 0 .5rem; font-size:1.02rem;">Connected AI Apps ({clients.length})</h2>
			{#if clients.length === 0}
				<p class="muted" style="margin:0; font-size:.9rem;">
					No AI apps connected yet. Start an MCP connection from Gemini, Antigravity, or Claude using the URL above and click <strong>Approve &amp; Connect</strong>.
				</p>
			{:else}
				{#each clients as c (c.client_id)}
					<div class="token-row">
						<div class="token-meta">
							<div class="row" style="gap:.4rem;">
								<strong>{c.client_name}</strong>
								<span class="badge">{c.registration_mode === 'dcr' ? '1-click' : c.registration_mode}</span>
							</div>
							<div class="muted" style="font-size:.8rem; margin-top:.15rem;">
								Connected {formatDate(c.approved_at || c.created_at)}
								{#if c.last_used_at}· Last used {formatDate(c.last_used_at)}{/if}
							</div>
						</div>
						<button class="btn btn-sm btn-danger" type="button" onclick={() => revokeClient(c.client_id)}>
							Disconnect
						</button>
					</div>
				{/each}
			{/if}
		</div>

		<details class="card advanced-box">
			<summary style="font-weight:700; cursor:pointer; user-select:none;">
				Advanced: Manual API Tokens &amp; Static OAuth Clients
			</summary>
			<p class="muted" style="margin:.6rem 0 1rem; font-size:.86rem;">
				Only needed for scripts or clients that do not support automatic OAuth 2.1 discovery / Dynamic Client Registration.
			</p>

			<div class="grid-2" style="align-items:start;">
				<div class="adv-col">
					<h3 style="margin:0 0 .45rem; font-size:.96rem;">Personal Access Tokens (Bearer)</h3>
					{#if newlyMintedPat}
						<div class="ok-banner" style="margin-bottom:.75rem;">
							<div><strong>Copy this token now (shown once):</strong></div>
							<code class="token-secret">{newlyMintedPat}</code>
							<button
								class="btn btn-sm"
								type="button"
								onclick={() => copyText(newlyMintedPat, 'Bearer token')}
							>
								Copy Token
							</button>
						</div>
					{/if}

					<form
						onsubmit={createPat}
						style="display:flex; flex-direction:column; gap:.55rem; margin-bottom:.75rem;"
					>
						<input
							class="input"
							bind:value={patName}
							placeholder="Token name (e.g. Antigravity)"
							required
						/>
						<label class="row" style="font-size:.86rem; cursor:pointer;">
							<input type="checkbox" bind:checked={patWrite} /> Allow write tools
						</label>
						<button class="btn btn-sm" type="submit">Mint Bearer Token</button>
					</form>

					{#each pats as p (p.id)}
						<div class="token-row">
							<div class="token-meta">
								<strong>{p.name}</strong> <code class="muted">{p.display_prefix}</code>
								<div class="muted" style="font-size:.78rem;">
									{p.scopes.join(', ')}
									{#if p.last_used_at}· Last used {formatDate(p.last_used_at)}{/if}
								</div>
							</div>
							<button class="btn btn-sm btn-danger" type="button" onclick={() => revokePat(p.id)}>
								Revoke
							</button>
						</div>
					{/each}
				</div>

				<div class="adv-col">
					<h3 style="margin:0 0 .45rem; font-size:.96rem;">Static OAuth Client</h3>
					{#if newlyMintedClient}
						<div class="ok-banner" style="margin-bottom:.75rem;">
							<div><strong>Copy client secret now (shown once):</strong></div>
							<div style="margin-top:.35rem; font-size:.85rem;">
								Client ID: <code class="token-secret-inline">{newlyMintedClient.client_id}</code>
							</div>
							<div style="margin:.25rem 0 .45rem; font-size:.85rem;">
								Client Secret: <code class="token-secret-inline">{newlyMintedClient.client_secret}</code>
							</div>
							<div class="row">
								<button
									class="btn btn-sm"
									type="button"
									onclick={() => copyText(newlyMintedClient?.client_id ?? '', 'Client ID')}
								>
									Copy ID
								</button>
								<button
									class="btn btn-sm"
									type="button"
									onclick={() => copyText(newlyMintedClient?.client_secret ?? '', 'Client Secret')}
								>
									Copy Secret
								</button>
							</div>
						</div>
					{/if}

					<form onsubmit={createOAuthClient} style="display:flex; flex-direction:column; gap:.55rem;">
						<input
							class="input"
							bind:value={clientName}
							placeholder="Client name (optional fallback)"
							required
						/>
						<input
							class="input"
							bind:value={clientRedirects}
							placeholder="Redirect URI (https://... or http://127.0.0.1:...)"
							required
						/>
						<button class="btn btn-sm" type="submit">Generate Static OAuth Client</button>
					</form>
				</div>
			</div>
		</details>
	</section>
{/snippet}

<ProfileSettingsPanel
	user={auth?.user ?? null}
	enabledFields={auth?.profile_fields}
	{extraTabs}
	onUpdated={handleProfileUpdated}
	onLogout={() => logout(false)}
	onLogoutAll={() => logout(true)}
/>

<style>
	.settings-section {
		display: flex;
		flex-direction: column;
		gap: 0.9rem;
		min-width: 0;
		max-width: 100%;
	}
	.section-head h2 {
		margin: 0 0 0.25rem;
		font-size: 1.08rem;
	}
	.section-head p {
		margin: 0;
		font-size: 0.9rem;
		line-height: 1.45;
	}
	.activity-grid {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 0.75rem;
	}
	.activity-card {
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
		padding: 0.8rem 0.9rem;
		border-radius: var(--r-md);
		border: var(--card-border);
		background: var(--surface-bg);
		backdrop-filter: blur(var(--surface-blur));
		-webkit-backdrop-filter: blur(var(--surface-blur));
		box-shadow: var(--shadow-card);
	}
	.activity-label {
		font-size: 0.8rem;
		color: var(--text-muted);
	}
	.activity-value {
		font-size: 1.35rem;
		line-height: 1.1;
	}
	.code-pill {
		background: var(--code-bg);
		padding: 0.55rem 0.7rem;
		border-radius: 8px;
		font-size: 0.85rem;
		min-width: 0;
		overflow-wrap: anywhere;
		word-break: break-all;
	}
	.token-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 0.6rem;
		padding: 0.6rem 0;
		border-top: 1px solid var(--border-subtle);
	}
	.token-meta {
		min-width: 0;
		flex: 1 1 180px;
		overflow-wrap: anywhere;
	}
	.token-secret {
		display: block;
		word-break: break-all;
		margin: 0.35rem 0;
	}
	.token-secret-inline {
		word-break: break-all;
	}
	.adv-col {
		min-width: 0;
	}
	.advanced-box {
		min-width: 0;
	}
</style>
