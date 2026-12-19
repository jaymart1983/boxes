<script lang="ts">
	import { onMount } from 'svelte';
	import { apiFetch, type MediaAsset, type StorageLocation } from '$lib/api';

	let media = $state<MediaAsset[]>([]);
	let locations = $state<StorageLocation[]>([]);
	let assignBox = $state<Record<number, string>>({});
	let assignLoc = $state<Record<number, string>>({});
	let errorMsg = $state('');

	async function load() {
		try {
			const [mRes, lRes] = await Promise.all([
				apiFetch<{ media: MediaAsset[] }>('/api/media?scope=inbox&limit=80'),
				apiFetch<{ locations: StorageLocation[] }>('/api/locations')
			]);
			media = mRes.media;
			locations = lRes.locations;
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load inbox.';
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
		await load();
	}

	onMount(load);
</script>

<h1 style="margin:0 0 .35rem; font-size:1.45rem;">Quick Snap Inbox</h1>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	Unassigned photos & videos captured on the go. Even while unassigned, Gemini and Antigravity can inspect them via MCP.
</p>

{#if errorMsg}<div class="error-banner" style="margin-bottom:.8rem;">{errorMsg}</div>{/if}

{#if media.length === 0}
	<div class="card" style="text-align:center; padding:2rem 1rem;">
		<p class="muted" style="margin:0;">Inbox is empty. Use <strong>+ Snap</strong> anytime to capture quick photos or videos.</p>
	</div>
{:else}
	<div class="grid-2">
		{#each media as m (m.id)}
			<div class="card">
				{#if m.media_kind === 'video' && m.file_url}
					<!-- svelte-ignore a11y_media_has_caption -->
					<video controls playsinline poster={m.thumb_url ?? undefined} src={m.file_url} style="width:100%; max-height:220px; border-radius:8px; background:#0f172a;"></video>
				{:else if m.medium_url || m.file_url}
					<img src={m.medium_url || m.file_url || ''} alt={m.caption || 'Inbox media'} style="width:100%; max-height:220px; object-fit:cover; border-radius:8px;" />
				{/if}

				<div class="row" style="margin-top:.5rem;">
					<span class="badge">{m.media_kind}</span>
					<div class="spacer"></div>
					<button class="btn btn-sm btn-danger" type="button" onclick={() => deleteMedia(m.id)}>Delete</button>
				</div>
				{#if m.caption}<p style="margin:.35rem 0 0; font-weight:600;">{m.caption}</p>{/if}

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
