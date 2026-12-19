<script lang="ts">
	import { onMount } from 'svelte';
	import { apiFetch, type AuthState } from '$lib/api';

	interface PatRow {
		id: number;
		name: string;
		token_prefix: string;
		scopes: string[];
		expires_at: string | null;
		last_used_at: string | null;
		created_at: string;
	}

	interface OAuthClientRow {
		client_id: string;
		client_name: string;
		redirect_uris: string[];
		created_at: string;
	}

	let auth = $state<AuthState | null>(null);
	let mcpUrl = $state('');
	let pats = $state<PatRow[]>([]);
	let clients = $state<OAuthClientRow[]>([]);
	let errorMsg = $state('');
	let okMsg = $state('');

	let patName = $state('Antigravity');
	let patWrite = $state(true);
	let newlyMintedPat = $state('');

	let clientName = $state('Gemini');
	let newlyMintedClient = $state<{ client_id: string; client_secret: string } | null>(null);

	async function load() {
		try {
			const [me, pRes, cRes] = await Promise.all([
				apiFetch<AuthState>('/api/auth/me'),
				apiFetch<{ tokens: PatRow[] }>('/api/settings/tokens'),
				apiFetch<{ mcp_url: string; clients: OAuthClientRow[] }>('/api/settings/oauth-clients')
			]);
			auth = me;
			pats = pRes.tokens;
			mcpUrl = cRes.mcp_url;
			clients = cRes.clients;
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load settings.';
		}
	}

	async function createPat(e: Event) {
		e.preventDefault();
		errorMsg = '';
		newlyMintedPat = '';
		try {
			const scopes = patWrite ? ['moving:read', 'moving:write'] : ['moving:read'];
			const res = await apiFetch<{ token: string }>('/api/settings/tokens', {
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

	async function revokePat(id: number) {
		await apiFetch(`/api/settings/tokens/${id}`, { method: 'DELETE' });
		await load();
	}

	async function createOAuthClient(e: Event) {
		e.preventDefault();
		errorMsg = '';
		newlyMintedClient = null;
		try {
			const res = await apiFetch<{ client_id: string; client_secret: string }>('/api/settings/oauth-clients', {
				method: 'POST',
				body: JSON.stringify({ client_name: clientName.trim(), redirect_uris: [] })
			});
			newlyMintedClient = res;
			clientName = '';
			await load();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not create OAuth client.';
		}
	}

	async function revokeClient(clientId: string) {
		await apiFetch(`/api/settings/oauth-clients/${encodeURIComponent(clientId)}`, { method: 'DELETE' });
		await load();
	}

	async function logout(all: boolean) {
		await apiFetch(all ? '/api/auth/logout-all' : '/api/auth/logout', { method: 'POST' });
		window.location.assign('/');
	}

	async function copyText(val: string, label: string) {
		await navigator.clipboard.writeText(val);
		okMsg = `Copied ${label}.`;
	}

	onMount(load);
</script>

<h1 style="margin:0 0 .35rem; font-size:1.45rem;">Settings & AI MCP Access</h1>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	Manage your session, quick links, Antigravity Bearer tokens, and Gemini OAuth 2.1 MCP connectors.
</p>

{#if errorMsg}<div class="error-banner" style="margin-bottom:.8rem;">{errorMsg}</div>{/if}
{#if okMsg}<div class="ok-banner" style="margin-bottom:.8rem;">{okMsg}</div>{/if}

<div class="card row" style="margin-bottom:1rem;">
	<a class="btn btn-sm" href="/dispositions">Donated / Sold</a>
	<a class="btn btn-sm" href="/inbox">Quick Inbox</a>
	<a class="btn btn-sm" href="/labels">Print Labels</a>
	<div class="spacer"></div>
	{#if auth?.user}
		<span class="muted" style="font-size:.88rem;">{auth.user.email} ({auth.user.role})</span>
		<button class="btn btn-sm" type="button" onclick={() => logout(false)}>Sign out</button>
		<button class="btn btn-sm btn-danger" type="button" onclick={() => logout(true)}>Sign out all</button>
	{/if}
</div>

<div class="card" style="margin-bottom:1rem;">
	<h2 style="margin:0 0 .4rem; font-size:1.05rem;">MCP Server Endpoint</h2>
	<div class="row">
		<code class="code-pill">{mcpUrl}</code>
		<button class="btn btn-sm" type="button" onclick={() => copyText(mcpUrl, 'MCP URL')}>Copy URL</button>
	</div>
	<p class="muted" style="margin:.45rem 0 0; font-size:.86rem;">
		Supports both OAuth 2.1 (Gemini / Claude) and Personal Bearer Tokens (Antigravity / scripts).
	</p>
</div>

<div class="grid-2" style="align-items:start;">
	<div class="card">
		<h2 style="margin:0 0 .5rem; font-size:1.05rem;">Personal Access Tokens (Antigravity)</h2>
		<p class="muted" style="margin:0 0 .75rem; font-size:.86rem;">
			Create a scoped Bearer token for Antigravity MCP or automated photo/video upload scripts.
		</p>

		{#if newlyMintedPat}
			<div class="ok-banner" style="margin-bottom:.75rem;">
				<div><strong>Copy this token now (shown once):</strong></div>
				<code style="display:block; word-break:break-all; margin:.35rem 0;">{newlyMintedPat}</code>
				<button class="btn btn-sm" type="button" onclick={() => copyText(newlyMintedPat, 'Bearer token')}>Copy Token</button>
			</div>
		{/if}

		<form onsubmit={createPat} style="display:flex; flex-direction:column; gap:.55rem; margin-bottom:.85rem;">
			<input class="input" bind:value={patName} placeholder="Token name (e.g. Antigravity)" required />
			<label class="row" style="font-size:.88rem; cursor:pointer;">
				<input type="checkbox" bind:checked={patWrite} /> Allow write tools (upsert boxes, upload tickets)
			</label>
			<button class="btn btn-primary btn-sm" type="submit">Mint Personal Access Token</button>
		</form>

		{#each pats as p (p.id)}
			<div class="token-row">
				<div>
					<strong>{p.name}</strong> <code class="muted">{p.token_prefix}…</code>
					<div class="muted" style="font-size:.78rem;">{p.scopes.join(', ')}</div>
				</div>
				<button class="btn btn-sm btn-danger" type="button" onclick={() => revokePat(p.id)}>Revoke</button>
			</div>
		{/each}
	</div>

	<div class="card">
		<h2 style="margin:0 0 .5rem; font-size:1.05rem;">OAuth 2.1 Clients (Gemini)</h2>
		<p class="muted" style="margin:0 0 .75rem; font-size:.86rem;">
			Generate a Client ID & Secret for Gemini custom MCP connectors (Google redirect URIs are accepted automatically). Claude CIMD is built in.
		</p>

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
					<button class="btn btn-sm" type="button" onclick={() => copyText(newlyMintedClient?.client_id ?? '', 'Client ID')}>Copy ID</button>
					<button class="btn btn-sm" type="button" onclick={() => copyText(newlyMintedClient?.client_secret ?? '', 'Client Secret')}>Copy Secret</button>
				</div>
			</div>
		{/if}

		<form onsubmit={createOAuthClient} style="display:flex; flex-direction:column; gap:.55rem; margin-bottom:.85rem;">
			<input class="input" bind:value={clientName} placeholder="Client name (e.g. Gemini)" required />
			<button class="btn btn-primary btn-sm" type="submit">Create OAuth Client</button>
		</form>

		{#each clients as c (c.client_id)}
			<div class="token-row">
				<div>
					<strong>{c.client_name}</strong>
					<div class="muted" style="font-size:.78rem; word-break:break-all;">{c.client_id}</div>
				</div>
				<button class="btn btn-sm btn-danger" type="button" onclick={() => revokeClient(c.client_id)}>Revoke</button>
			</div>
		{/each}
	</div>
</div>

<style>
	.code-pill {
		background: var(--surface-alt);
		padding: 0.45rem 0.7rem;
		border-radius: 8px;
		font-size: 0.88rem;
		word-break: break-all;
	}
	.token-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
		padding: 0.55rem 0;
		border-top: 1px solid var(--border);
	}
</style>
