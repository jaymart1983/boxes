<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import {
		apiFetch,
		fetchAuthState,
		formatBoxNumber,
		type BoxSummary,
		type MediaAsset,
		type StorageLocation
	} from '$lib/api';
	import { formatBytes, uploadMediaFile } from '$lib/upload';
	import AssignBoxCard from '$lib/components/AssignBoxCard.svelte';
	import QuickSnapModal from '$lib/components/QuickSnapModal.svelte';

	const SHARE_CACHE = 'boxes-share-inbox';

	let pendingBoxImports = $state<MediaAsset[]>([]);
	let media = $state<MediaAsset[]>([]);
	let recentAi = $state<MediaAsset[]>([]);
	let boxes = $state<BoxSummary[]>([]);
	let locations = $state<StorageLocation[]>([]);
	let aiEnabled = $state(false);
	let assignBox = $state<Record<number, string>>({});
	let assignLoc = $state<Record<number, string>>({});
	let analyzingIds = $state<Record<number, boolean>>({});
	let importingShare = $state(false);
	let snapOpen = $state(false);
	let statusMsg = $state('');
	let errorMsg = $state('');
	let pollTimer: ReturnType<typeof setInterval> | null = null;

	function hasActiveAi(list: MediaAsset[]): boolean {
		return list.some((m) => m.ai_status === 'queued' || m.ai_status === 'processing');
	}

	function syncPolling() {
		const active = hasActiveAi(media) || hasActiveAi(recentAi);
		if (active && !pollTimer) {
			pollTimer = setInterval(() => {
				load();
			}, 3000);
		} else if (!active && pollTimer) {
			clearInterval(pollTimer);
			pollTimer = null;
		}
	}

	async function load() {
		try {
			const [me, pRes, mRes, recentRes, bRes, lRes] = await Promise.all([
				fetchAuthState(),
				apiFetch<{ count: number; items: MediaAsset[] }>('/api/media/pending-box?limit=50'),
				apiFetch<{ media: MediaAsset[] }>('/api/media?scope=inbox&limit=80'),
				apiFetch<{ media: MediaAsset[] }>('/api/media?limit=15'),
				apiFetch<{ boxes: BoxSummary[] }>('/api/boxes?limit=300'),
				apiFetch<{ locations: StorageLocation[] }>('/api/locations')
			]);
			aiEnabled = Boolean(me.ai_enabled);
			pendingBoxImports = pRes.items;
			const pendingIds = new Set(pRes.items.map((x) => x.id));
			media = mRes.media.filter((m) => !pendingIds.has(m.id));
			recentAi = recentRes.media.filter(
				(m) => m.scope !== 'inbox' && m.ai_status && m.ai_status !== 'none'
			);
			boxes = bRes.boxes;
			locations = lRes.locations;
			syncPolling();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load inbox.';
		}
	}

	async function consumeSharedFiles() {
		if (typeof caches === 'undefined') return;
		try {
			const hasCache = await caches.has(SHARE_CACHE);
			if (!hasCache) return;
			const cache = await caches.open(SHARE_CACHE);
			const metaRes = await cache.match('/__shared__/meta.json');
			if (!metaRes) return;
			const meta = (await metaRes.json()) as { count?: number; note?: string };
			const count = Number(meta.count || 0);
			const note = String(meta.note || '');
			if (count <= 0) {
				await caches.delete(SHARE_CACHE);
				return;
			}

			importingShare = true;
			statusMsg = `Uploading ${count} shared file${count > 1 ? 's' : ''} from your phone...`;
			errorMsg = '';

			let uploaded = 0;
			for (let i = 0; i < count; i++) {
				const fileRes = await cache.match(`/__shared__/file-${i}`);
				if (!fileRes) continue;
				const blob = await fileRes.blob();
				const rawName = fileRes.headers.get('X-Share-Filename');
				const fname = rawName ? decodeURIComponent(rawName) : `shared-${i}.bin`;
				const file = new File([blob], fname, {
					type: blob.type || fileRes.headers.get('Content-Type') || 'application/octet-stream'
				});
				const prefix = count > 1 ? `Shared file ${i + 1}/${count}: ` : '';
				await uploadMediaFile({
					file,
					scope: 'inbox',
					caption: note,
					autoAnalyze: true,
					onProgress: (p) => {
						if (p.phase === 'processing') {
							statusMsg = `${prefix}Processing media on server...`;
						} else if (p.totalChunks && p.totalChunks > 1) {
							statusMsg = `${prefix}Uploading ${formatBytes(p.loaded)} / ${formatBytes(p.total)} (${p.percent}% · chunk ${p.chunkIndex}/${p.totalChunks})`;
						} else {
							statusMsg = `${prefix}Uploading ${formatBytes(p.total)}...`;
						}
					}
				});
				uploaded += 1;
			}
			await caches.delete(SHARE_CACHE);
			if (typeof window !== 'undefined') {
				window.dispatchEvent(new CustomEvent('boxes:pending-updated'));
			}
			statusMsg =
				uploaded > 0
					? `Uploaded ${uploaded} shared file${uploaded > 1 ? 's' : ''}. AI is analyzing photos, videos & audio automatically.`
					: '';
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to import shared files.';
		} finally {
			importingShare = false;
			if (typeof window !== 'undefined' && window.location.search.includes('shared=')) {
				window.history.replaceState({}, '', '/inbox');
			}
		}
	}

	async function analyzeMedia(id: number) {
		analyzingIds = { ...analyzingIds, [id]: true };
		errorMsg = '';
		try {
			await apiFetch(`/api/media/${id}/analyze`, { method: 'POST' });
			statusMsg = 'AI analysis queued — inspecting media & extracting items...';
			await load();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not start AI analysis.';
		} finally {
			analyzingIds = { ...analyzingIds, [id]: false };
		}
	}

	async function moveToBox(id: number) {
		const ref = (assignBox[id] || '').trim();
		if (!ref) return;
		try {
			await apiFetch(`/api/media/${id}`, {
				method: 'PATCH',
				body: JSON.stringify({ scope: 'box', box_ref: ref })
			});
			await load();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not assign to box.';
		}
	}

	async function moveToLocation(id: number) {
		const locId = assignLoc[id];
		if (!locId) return;
		try {
			await apiFetch(`/api/media/${id}`, {
				method: 'PATCH',
				body: JSON.stringify({ scope: 'location', location_id: Number(locId) })
			});
			await load();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not assign to location.';
		}
	}

	async function deleteMedia(id: number) {
		await apiFetch(`/api/media/${id}`, { method: 'DELETE' });
		if (typeof window !== 'undefined') {
			window.dispatchEvent(new CustomEvent('boxes:pending-updated'));
		}
		await load();
	}

	onMount(async () => {
		await consumeSharedFiles();
		await load();
	});

	onDestroy(() => {
		if (pollTimer) {
			clearInterval(pollTimer);
			pollTimer = null;
		}
	});
</script>

<div class="row" style="margin-bottom:.35rem;">
	<h1 style="margin:0; font-size:1.45rem;">Quick Capture Inbox</h1>
	<div class="spacer"></div>
	<button class="btn btn-amber btn-sm" type="button" onclick={() => (snapOpen = true)}>
		+ Upload / Record Audio
	</button>
</div>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	{#if aiEnabled}
		Share photos, narrated videos, or voice memos from your phone (<strong>Share → Boxes</strong>) or tap <strong>+ Upload / Record Audio</strong>. When AI doesn't recognize an existing box, your extracted items wait safely below for you to pick an existing box or create a new one.
	{:else}
		Unassigned photos, videos &amp; audio clips captured on the go.
	{/if}
</p>

{#if errorMsg}<div class="error-banner" style="margin-bottom:.8rem;">{errorMsg}</div>{/if}
{#if statusMsg || importingShare}
	<div class="ok-banner" style="margin-bottom:.8rem;">
		{statusMsg || 'Importing shared media...'}
	</div>
{/if}

{#if pendingBoxImports.length > 0}
	<section id="needs-box" style="margin-bottom:1.25rem;">
		<div class="row" style="margin-bottom:.65rem;">
			<h2 style="margin:0; font-size:1.12rem;">
				Needs Box Assignment ({pendingBoxImports.length})
			</h2>
			<span class="badge badge-amber">Action needed</span>
		</div>
		<div class="stack" style="gap:.9rem;">
			{#each pendingBoxImports as pm (pm.id)}
				<AssignBoxCard
					media={pm}
					{boxes}
					{locations}
					onAssigned={(res) => {
						statusMsg = `Committed media & items to Box ${formatBoxNumber(
							res.box.box_number,
							res.box.short_code
						)}${res.box.title ? ` (${res.box.title})` : ''}.`;
						load();
					}}
					onDismissed={load}
					onDeleted={load}
				/>
			{/each}
		</div>
	</section>
{/if}

{#if recentAi.length > 0}
	<div class="card" style="margin-bottom:1rem;">
		<h2 style="margin:0 0 .6rem; font-size:1.02rem;">Recently Auto-Cataloged by AI</h2>
		<div class="stack" style="gap:.55rem;">
			{#each recentAi.slice(0, 6) as r (r.id)}
				<div class="row" style="padding:.5rem .65rem; border:var(--card-border); background:var(--surface-bg); border-radius:8px; gap:.6rem;">
					{#if r.thumb_url}
						<img src={r.thumb_url} alt={r.caption || 'Media'} style="width:48px; height:48px; object-fit:cover; border-radius:6px;" />
					{:else if r.media_kind === 'audio'}
						<span class="badge badge-teal">AUDIO</span>
					{/if}
					<div style="flex:1; min-width:160px;">
						<div class="row" style="gap:.4rem;">
							{#if r.ai_status === 'queued' || r.ai_status === 'processing'}
								<span class="badge badge-amber">AI analyzing...</span>
							{:else if r.ai_status === 'done'}
								<span class="badge badge-teal">AI cataloged</span>
							{:else if r.ai_status === 'error'}
								<span class="badge badge-danger">AI error</span>
							{/if}
							<span class="badge">{r.media_kind}</span>
						</div>
						<div style="font-size:.88rem; margin-top:.2rem;">
							{r.ai_summary || r.ai_error || r.caption || 'Processed media'}
						</div>
					</div>
					{#if r.box_number || r.box_short_code}
						<a class="btn btn-sm btn-primary" href="/b/{r.box_number ?? r.box_short_code}">
							Open {formatBoxNumber(r.box_number ?? null, r.box_short_code ?? '')} →
						</a>
					{:else if r.scope === 'disposition'}
						<a class="btn btn-sm" href="/dispositions">View Donated/Sold →</a>
					{:else if r.scope === 'location'}
						<a class="btn btn-sm" href="/locations">View Location →</a>
					{/if}
				</div>
			{/each}
		</div>
	</div>
{/if}

{#if media.length === 0 && pendingBoxImports.length === 0}
	<div class="card" style="text-align:center; padding:2rem 1rem;">
		<p class="muted" style="margin:0;">
			Inbox is empty. Use <strong>+ Upload / Record Audio</strong> or <strong>Share → Boxes</strong> from your phone to upload photos, videos, or voice notes.
		</p>
	</div>
{:else if media.length > 0}
	<div class="grid-2">
		{#each media as m (m.id)}
			<div class="card">
				{#if m.media_kind === 'audio' && m.file_url}
					<audio controls src={m.file_url} style="width:100%;"></audio>
				{:else if m.media_kind === 'video' && m.file_url}
					<!-- svelte-ignore a11y_media_has_caption -->
					<video controls playsinline poster={m.thumb_url ?? undefined} src={m.file_url} style="width:100%; max-height:220px; border-radius:8px; background:#0f172a;"></video>
				{:else if m.medium_url || m.file_url}
					<img src={m.medium_url || m.file_url || ''} alt={m.caption || 'Inbox media'} style="width:100%; max-height:220px; object-fit:cover; border-radius:8px;" />
				{/if}

				<div class="row" style="margin-top:.5rem; gap:.35rem;">
					<span class="badge">{m.media_kind}</span>
					{#if m.ai_status === 'queued' || m.ai_status === 'processing'}
						<span class="badge badge-amber">
							{m.ai_status === 'processing'
								? m.media_kind === 'audio'
									? 'AI listening...'
									: 'AI watching...'
								: 'AI queued...'}
						</span>
					{:else if m.ai_status === 'done'}
						<span class="badge badge-teal">AI done</span>
					{:else if m.ai_status === 'error'}
						<span class="badge badge-danger">AI error</span>
					{/if}
					<div class="spacer"></div>
					{#if aiEnabled}
						<button
							class="btn btn-sm"
							type="button"
							disabled={analyzingIds[m.id] || m.ai_status === 'queued' || m.ai_status === 'processing'}
							onclick={() => analyzeMedia(m.id)}
						>
							{m.ai_status === 'done' ? 'Re-analyze AI' : 'Analyze with AI'}
						</button>
					{/if}
					<button class="btn btn-sm btn-danger" type="button" onclick={() => deleteMedia(m.id)}>Delete</button>
				</div>

				{#if m.ai_summary}
					<p style="margin:.4rem 0 0; font-size:.86rem; color:var(--accent); font-weight:600;">{m.ai_summary}</p>
				{/if}
				{#if m.ai_error}
					<p style="margin:.4rem 0 0; font-size:.84rem; color:var(--danger);">{m.ai_error}</p>
				{/if}
				{#if m.caption}<p style="margin:.35rem 0 0; font-weight:600;">{m.caption}</p>{/if}
				{#if m.transcript}
					<p class="muted" style="margin:.3rem 0 0; font-size:.84rem;">
						<strong>Transcript:</strong> {m.transcript}
					</p>
				{/if}
				{#if m.visual_notes}
					<p class="muted" style="margin:.3rem 0 0; font-size:.84rem;">
						<strong>Visual notes:</strong> {m.visual_notes}
					</p>
				{/if}

				<div class="row" style="margin-top:.65rem;">
					<input class="input" style="flex:1; padding:.45rem .6rem;" bind:value={assignBox[m.id]} placeholder="Box # (e.g. 42)" />
					<button class="btn btn-sm btn-primary" type="button" onclick={() => moveToBox(m.id)}>Assign Box</button>
				</div>

				{#if locations.length > 0}
					<div class="row" style="margin-top:.45rem;">
						<select class="select" style="flex:1; padding:.45rem .6rem;" bind:value={assignLoc[m.id]}>
							<option value="">Or assign as Storage Wall Photo...</option>
							{#each locations as loc (loc.id)}
								<option value={String(loc.id)}>{loc.path}</option>
							{/each}
						</select>
						<button class="btn btn-sm" type="button" onclick={() => moveToLocation(m.id)}>Assign Wall</button>
					</div>
				{/if}
			</div>
		{/each}
	</div>
{/if}

<QuickSnapModal bind:open={snapOpen} onUploaded={load} />

<style>
	.stack {
		display: flex;
		flex-direction: column;
	}
</style>
