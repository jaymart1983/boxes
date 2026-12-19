<script lang="ts">
	import { onMount } from 'svelte';
	import { apiFetch, type MediaAsset, type StorageLocation } from '$lib/api';
	import QuickSnapModal from '$lib/components/QuickSnapModal.svelte';

	interface LocationDetail {
		id: number;
		name: string;
		path: string;
		description: string;
		boxes: { id: number; box_number: number | null; short_code: string; title: string; status: string; position_hint: string }[];
		media: MediaAsset[];
	}

	let locations = $state<StorageLocation[]>([]);
	let selectedId = $state<number | null>(null);
	let detail = $state<LocationDetail | null>(null);
	let errorMsg = $state('');
	let okMsg = $state('');

	let newName = $state('');
	let newParentId = $state('');
	let newDesc = $state('');
	let creating = $state(false);

	let snapOpen = $state(false);
	let tagInputByMedia = $state<Record<number, string>>({});
	let posInputByMedia = $state<Record<number, string>>({});

	async function loadLocations() {
		try {
			const res = await apiFetch<{ locations: StorageLocation[] }>('/api/locations');
			locations = res.locations;
			if (selectedId === null && locations.length > 0) {
				await selectLocation(locations[0].id);
			} else if (selectedId !== null) {
				await selectLocation(selectedId);
			}
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load locations.';
		}
	}

	async function selectLocation(id: number) {
		selectedId = id;
		try {
			detail = await apiFetch<LocationDetail>(`/api/locations/${id}`);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load location details.';
		}
	}

	async function createLocation(e: Event) {
		e.preventDefault();
		if (!newName.trim()) return;
		creating = true;
		errorMsg = '';
		try {
			const created = await apiFetch<{ id: number }>('/api/locations', {
				method: 'POST',
				body: JSON.stringify({
					name: newName.trim(),
					parent_id: newParentId ? Number(newParentId) : null,
					description: newDesc.trim()
				})
			});
			newName = '';
			newParentId = '';
			newDesc = '';
			await loadLocations();
			await selectLocation(created.id);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not create location.';
		} finally {
			creating = false;
		}
	}

	async function tagBoxes(mediaId: number) {
		const raw = (tagInputByMedia[mediaId] || '').trim();
		if (!raw) return;
		const pos = (posInputByMedia[mediaId] || '').trim();
		const refs = raw
			.split(/[,\s]+/)
			.map((s) => s.trim())
			.filter(Boolean);
		try {
			await apiFetch(`/api/locations/photos/${mediaId}/tags`, {
				method: 'POST',
				body: JSON.stringify({
					tags: refs.map((r) => ({ box_ref: r, position_hint: pos })),
					update_box_location: true
				})
			});
			tagInputByMedia[mediaId] = '';
			posInputByMedia[mediaId] = '';
			okMsg = `Tagged ${refs.length} box(es) in storage photo.`;
			if (selectedId) await selectLocation(selectedId);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to tag boxes.';
		}
	}

	onMount(loadLocations);
</script>

<h1 style="margin:0 0 .35rem; font-size:1.45rem;">Storage Locations & Unit Photos</h1>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	Organize storage facilities and walls/shelves, and snap wide overview photos so visible giant box numbers automatically link each box to its stack.
</p>

{#if errorMsg}<div class="error-banner" style="margin-bottom:.8rem;">{errorMsg}</div>{/if}
{#if okMsg}<div class="ok-banner" style="margin-bottom:.8rem;">{okMsg}</div>{/if}

<div class="grid-2" style="align-items:start;">
	<div style="display:flex; flex-direction:column; gap:.85rem;">
		<form class="card" onsubmit={createLocation} style="display:flex; flex-direction:column; gap:.65rem;">
			<h2 style="margin:0; font-size:1.05rem;">Add Facility or Zone</h2>
			<input class="input" bind:value={newName} placeholder="e.g. Storage Unit 12, Back Left Wall..." required />
			<select class="select" bind:value={newParentId}>
				<option value="">Top-level facility (no parent)</option>
				{#each locations as loc (loc.id)}
					<option value={String(loc.id)}>Inside: {loc.path}</option>
				{/each}
			</select>
			<input class="input" bind:value={newDesc} placeholder="Notes (gate code hint, unit size, etc.)" />
			<button class="btn btn-primary btn-sm" type="submit" disabled={creating}>+ Add Location</button>
		</form>

		<div class="card">
			<h2 style="margin:0 0 .65rem; font-size:1.05rem;">All Locations ({locations.length})</h2>
			{#if locations.length === 0}
				<p class="muted" style="margin:0;">Add your first storage location above.</p>
			{:else}
				<div style="display:flex; flex-direction:column; gap:.4rem;">
					{#each locations as loc (loc.id)}
						<button
							type="button"
							class="loc-btn"
							class:selected={selectedId === loc.id}
							onclick={() => selectLocation(loc.id)}
						>
							<span style="font-weight:700; text-align:left;">{loc.path}</span>
							<span class="badge">{loc.box_count} boxes · {loc.photo_count} photos</span>
						</button>
					{/each}
				</div>
			{/if}
		</div>
	</div>

	<div class="card">
		{#if !detail}
			<p class="muted" style="margin:0;">Select a location to view its boxes and overview photos.</p>
		{:else}
			<div class="row" style="margin-bottom:.75rem;">
				<div>
					<h2 style="margin:0; font-size:1.15rem;">{detail.path}</h2>
					{#if detail.description}<p class="muted" style="margin:.2rem 0 0; font-size:.88rem;">{detail.description}</p>{/if}
				</div>
				<div class="spacer"></div>
				<button class="btn btn-amber btn-sm" type="button" onclick={() => (snapOpen = true)}>
					+ Wall Overview Photo
				</button>
			</div>

			<h3 style="margin:.5rem 0 .45rem; font-size:.95rem;">Boxes Here ({detail.boxes.length})</h3>
			{#if detail.boxes.length === 0}
				<p class="muted" style="font-size:.88rem;">No boxes assigned here yet.</p>
			{:else}
				<div class="row" style="margin-bottom:1rem;">
					{#each detail.boxes as b (b.id)}
						<a class="btn btn-sm" href="/b/{b.box_number ?? b.short_code}">
							<strong>#{b.box_number ?? b.short_code}</strong>
							{#if b.title}<span class="muted">{b.title}</span>{/if}
						</a>
					{/each}
				</div>
			{/if}

			<h3 style="margin:.75rem 0 .5rem; font-size:.95rem;">Storage Overview Photos ({detail.media.length})</h3>
			{#if detail.media.length === 0}
				<p class="muted" style="font-size:.88rem;">Snap a wide photo of this wall/stack so Gemini & Antigravity can spot box numbers.</p>
			{:else}
				<div style="display:flex; flex-direction:column; gap:.85rem;">
					{#each detail.media as m (m.id)}
						<div style="border:1px solid var(--border); border-radius:10px; padding:.65rem;">
							{#if m.medium_url || m.file_url}
								<a href={m.file_url || m.medium_url || '#'} target="_blank" rel="noopener">
									<img src={m.medium_url || m.file_url || ''} alt={m.caption || 'Storage overview'} style="width:100%; max-height:240px; object-fit:cover; border-radius:8px;" />
								</a>
							{/if}
							{#if m.caption}<p style="margin:.4rem 0 0; font-weight:600;">{m.caption}</p>{/if}
							{#if m.box_tags && m.box_tags.length > 0}
								<div class="row" style="margin-top:.45rem;">
									{#each m.box_tags as t (t.id)}
										<a class="badge badge-teal" href="/b/{t.box_number ?? t.short_code}">
											Box #{t.box_number ?? t.short_code}{t.position_hint ? ` · ${t.position_hint}` : ''}
										</a>
									{/each}
								</div>
							{/if}
							<div class="row" style="margin-top:.55rem;">
								<input
									class="input"
									style="flex:1; min-width:120px; padding:.45rem .6rem;"
									placeholder="Tag visible box #s (e.g. 12, 14, 19)"
									bind:value={tagInputByMedia[m.id]}
								/>
								<input
									class="input"
									style="flex:1; min-width:120px; padding:.45rem .6rem;"
									placeholder="Position hint (optional)"
									bind:value={posInputByMedia[m.id]}
								/>
								<button class="btn btn-sm btn-primary" type="button" onclick={() => tagBoxes(m.id)}>Tag</button>
							</div>
						</div>
					{/each}
				</div>
			{/if}
		{/if}
	</div>
</div>

<QuickSnapModal
	bind:open={snapOpen}
	defaultScope="location"
	defaultLocationId={selectedId}
	onUploaded={loadLocations}
/>

<style>
	.loc-btn {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
		padding: 0.6rem 0.75rem;
		border: 1px solid var(--border);
		border-radius: 10px;
		background: var(--surface);
		cursor: pointer;
	}
	.loc-btn.selected {
		border-color: var(--accent);
		background: var(--accent-soft);
	}
</style>
