<script lang="ts">
	import { onMount } from 'svelte';
	import { ProfileSettingsPanel } from '@mwap/ui';
	import { apiFetch, fetchAuthState, type AuthState, type AuthUser } from '$lib/api';
	import ThemePicker from '$lib/components/ThemePicker.svelte';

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
			const [me, mcpRes] = await Promise.all([
				fetchAuthState(),
				apiFetch<{ mcp_url: string; clients: OAuthClientRow[]; pats: PatRow[] }>('/api/settings/mcp')
			]);
			auth = me;
			mcpUrl = mcpRes.mcp_url;
			clients = mcpRes.clients ?? [];
			pats = mcpRes.pats ?? [];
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
			const res = await apiFetch<{ client_id: string; client_secret: string }>('/api/settings/mcp/static-clients', {
				method: 'POST',
				body: JSON.stringify({ client_name: clientName.trim(), redirect_uris })
			});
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

	onMount(load);
</script>

<h1 style="margin:0 0 .35rem; font-size:1.45rem;">Settings &amp; 1-Click MCP</h1>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	Manage appearance, Google account sessions, and 1-click MCP connections for Gemini, Antigravity, and Claude.
</p>

{#if errorMsg}<div class="error-banner" style="margin-bottom:.8rem;">{errorMsg}</div>{/if}
{#if okMsg}<div class="ok-banner" style="margin-bottom:.8rem;">{okMsg}</div>{/if}

<div class="card row" style="margin-bottom:1rem;">
	<a class="btn btn-sm" href="/dispositions">Donated / Sold</a>
	<a class="btn btn-sm" href="/inbox">Quick Inbox</a>
	<a class="btn btn-sm" href="/labels">Print Labels</a>
</div>

<div style="margin-bottom:1rem;">
	<ProfileSettingsPanel
		user={auth?.user ?? null}
		enabledFields={auth?.profile_fields}
		onUpdated={handleProfileUpdated}
		onLogout={() => logout(false)}
		onLogoutAll={() => logout(true)}
	/>
</div>

<section id="notifications" class="card" style="margin-bottom:1rem;">
	<h2 style="margin:0 0 .4rem; font-size:1.05rem;">Notifications &amp; AI Activity</h2>
	<p class="muted" style="margin:0 0 .75rem; font-size:.9rem; line-height:1.45;">
		Track photo/video cataloging jobs and shared media uploads in real time.
	</p>
	<div class="row">
		<a class="btn btn-sm" href="/progress">View AI Progress Queue</a>
		<a class="btn btn-sm" href="/inbox">Open Quick Inbox</a>
	</div>
</section>

<div style="margin-bottom:1rem;">
	<ThemePicker />
</div>

<div class="card" style="margin-bottom:1rem;">
	<div class="row" style="margin-bottom:.45rem;">
		<h2 style="margin:0; font-size:1.1rem;">1-Click MCP Connection</h2>
		<span class="badge badge-teal">Auto OAuth 2.1</span>
	</div>
	<p class="muted" style="margin:0 0 .75rem; font-size:.9rem; line-height:1.45;">
		Paste this URL into Antigravity, Gemini, Claude, or any MCP client. When the login popup appears, sign in with Google and click <strong>Approve &amp; Connect</strong>—no manual Client IDs or secrets needed.
	</p>
	<div class="row">
		<code class="code-pill" style="flex:1;">{mcpUrl}</code>
		<button class="btn btn-primary btn-sm" type="button" onclick={() => copyText(mcpUrl, 'MCP URL')}>
			Copy MCP URL
		</button>
	</div>
</div>

<div class="card" style="margin-bottom:1rem;">
	<h2 style="margin:0 0 .5rem; font-size:1.05rem;">Connected AI Apps ({clients.length})</h2>
	{#if clients.length === 0}
		<p class="muted" style="margin:0; font-size:.9rem;">
			No AI apps connected yet. Start an MCP connection from Gemini, Antigravity, or Claude using the URL above and click <strong>Approve &amp; Connect</strong>.
		</p>
	{:else}
		{#each clients as c (c.client_id)}
			<div class="token-row">
				<div>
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
		<div>
			<h3 style="margin:0 0 .45rem; font-size:.98rem;">Personal Access Tokens (Bearer)</h3>
			{#if newlyMintedPat}
				<div class="ok-banner" style="margin-bottom:.75rem;">
					<div><strong>Copy this token now (shown once):</strong></div>
					<code style="display:block; word-break:break-all; margin:.35rem 0;">{newlyMintedPat}</code>
					<button class="btn btn-sm" type="button" onclick={() => copyText(newlyMintedPat, 'Bearer token')}>
						Copy Token
					</button>
				</div>
			{/if}

			<form onsubmit={createPat} style="display:flex; flex-direction:column; gap:.55rem; margin-bottom:.75rem;">
				<input class="input" bind:value={patName} placeholder="Token name (e.g. Antigravity)" required />
				<label class="row" style="font-size:.86rem; cursor:pointer;">
					<input type="checkbox" bind:checked={patWrite} /> Allow write tools
				</label>
				<button class="btn btn-sm" type="submit">Mint Bearer Token</button>
			</form>

			{#each pats as p (p.id)}
				<div class="token-row">
					<div>
						<strong>{p.name}</strong> <code class="muted">{p.display_prefix}</code>
						<div class="muted" style="font-size:.78rem;">
							{p.scopes.join(', ')}
							{#if p.last_used_at}· Last used {formatDate(p.last_used_at)}{/if}
						</div>
					</div>
					<button class="btn btn-sm btn-danger" type="button" onclick={() => revokePat(p.id)}>Revoke</button>
				</div>
			{/each}
		</div>

		<div>
			<h3 style="margin:0 0 .45rem; font-size:.98rem;">Static OAuth Client</h3>
			{#if newlyMintedClient}
				<div class="ok-banner" style="margin-bottom:.75rem;">
					<div><strong>Copy client secret now (shown once):</strong></div>
					<div style="margin-top:.35rem; font-size:.85rem;">
						Client ID: <code>{newlyMintedClient.client_id}</code>
					</div>
					<div style="margin:.25rem 0 .45rem; font-size:.85rem; word-break:break-all;">
						Client Secret: <code>{newlyMintedClient.client_secret}</code>
					</div>
					<div class="row">
						<button class="btn btn-sm" type="button" onclick={() => copyText(newlyMintedClient?.client_id ?? '', 'Client ID')}>
							Copy ID
						</button>
						<button class="btn btn-sm" type="button" onclick={() => copyText(newlyMintedClient?.client_secret ?? '', 'Client Secret')}>
							Copy Secret
						</button>
					</div>
				</div>
			{/if}

			<form onsubmit={createOAuthClient} style="display:flex; flex-direction:column; gap:.55rem;">
				<input class="input" bind:value={clientName} placeholder="Client name (optional fallback)" required />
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

<style>
	.code-pill {
		background: var(--code-bg);
		padding: 0.55rem 0.7rem;
		border-radius: 8px;
		font-size: 0.85rem;
		word-break: break-all;
	}
	.token-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.6rem;
		padding: 0.55rem 0;
		border-top: 1px solid var(--border-subtle);
	}
	.advanced-box {
		margin-bottom: 1rem;
	}
</style>
