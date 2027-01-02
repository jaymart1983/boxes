<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { page } from '$app/stores';
	import { goto } from '$app/navigation';
	import {
		apiFetch,
		fetchAuthState,
		formatBoxNumber,
		type BoxDetail,
		type BoxItem,
		type StorageLocation
	} from '$lib/api';
	import { boxShareUrl } from '$lib/qr';
	import QrSvg from '$lib/components/QrSvg.svelte';
	import QuickSnapModal from '$lib/components/QuickSnapModal.svelte';
	import AudioRecorder from '$lib/components/AudioRecorder.svelte';
	import { uploadMediaFile } from '$lib/upload';

	let refParam = $derived($page.params.ref ?? '');
	let box = $state<BoxDetail | null>(null);
	let locations = $state<StorageLocation[]>([]);
	let aiEnabled = $state(false);
	let loading = $state(true);
	let errorMsg = $state('');
	let okMsg = $state('');

	// Editable box fields (including box_number in case AI misread a handwritten number)
	let editBoxNumber = $state('');
	let editTitle = $state('');
	let editRoom = $state('');
	let editStatus = $state('packing');
	let editLocId = $state('');
	let editPos = $state('');
	let editNotes = $state('');
	let editFragile = $state(false);
	let editPriority = $state(false);
	let saving = $state(false);

	// New item fields
	let itemName = $state('');
	let itemQty = $state(1);
	let itemColor = $state('');
	let addingItem = $state(false);

	// Inline item editing (for fixing AI mistakes quickly)
	let editingItemId = $state<number | null>(null);
	let editItemName = $state('');
	let editItemColor = $state('');
	let editItemQty = $state(1);
	let savingItem = $state(false);
	let analyzingMedia = $state<Record<number, boolean>>({});
	let pollTimer: ReturnType<typeof setInterval> | null = null;

	let snapOpen = $state(false);
	let showQuickVoice = $state(false);
	let importingVoice = $state(false);

	async function importRecordedVoiceToBox(file: File) {
		if (!box) return;
		importingVoice = true;
		errorMsg = '';
		okMsg = '';
		try {
			await uploadMediaFile({
				file,
				scope: 'box',
				boxId: box.id,
				autoAnalyze: true
			});
			showQuickVoice = false;
			okMsg = aiEnabled
				? 'Voice note added directly to this box — AI is transcribing & extracting items now.'
				: 'Voice note attached to this box.';
			await loadBox(true);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to upload voice note.';
		} finally {
			importingVoice = false;
		}
	}

	function syncPolling(b: BoxDetail | null) {
		const active = Boolean(
			b?.media?.some((m) => m.ai_status === 'queued' || m.ai_status === 'processing')
		);
		if (active && !pollTimer) {
			pollTimer = setInterval(() => {
				loadBox(true);
			}, 3000);
		} else if (!active && pollTimer) {
			clearInterval(pollTimer);
			pollTimer = null;
		}
	}

	async function loadBox(silent = false) {
		if (!silent) loading = true;
		errorMsg = '';
		try {
			const [me, b, l] = await Promise.all([
				fetchAuthState(),
				apiFetch<BoxDetail>(`/api/boxes/${encodeURIComponent(refParam)}`),
				apiFetch<{ locations: StorageLocation[] }>('/api/locations')
			]);
			aiEnabled = Boolean(me.ai_enabled);
			box = b;
			locations = l.locations;
			if (!silent) {
				editBoxNumber = b.box_number !== null ? String(b.box_number) : '';
				editTitle = b.title;
				editRoom = b.category_room;
				editStatus = b.status;
				editLocId = b.location_id ? String(b.location_id) : '';
				editPos = b.position_hint;
				editNotes = b.notes;
				editFragile = b.is_fragile;
				editPriority = b.is_priority;
			}
			syncPolling(b);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Box not found.';
			box = null;
			syncPolling(null);
		} finally {
			if (!silent) loading = false;
		}
	}

	async function analyzeMedia(mediaId: number) {
		analyzingMedia = { ...analyzingMedia, [mediaId]: true };
		errorMsg = '';
		okMsg = '';
		try {
			await apiFetch(`/api/media/${mediaId}/analyze`, { method: 'POST' });
			okMsg = 'AI is analyzing this photo/video — items and transcript will appear automatically.';
			await loadBox(true);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not start AI analysis.';
		} finally {
			analyzingMedia = { ...analyzingMedia, [mediaId]: false };
		}
	}

	async function saveBox(e: Event) {
		e.preventDefault();
		if (!box) return;
		saving = true;
		errorMsg = '';
		okMsg = '';
		try {
			const payload: Record<string, unknown> = {
				title: editTitle,
				category_room: editRoom,
				status: editStatus,
				location_id: editLocId ? Number(editLocId) : null,
				clear_location: !editLocId,
				position_hint: editPos,
				notes: editNotes,
				is_fragile: editFragile,
				is_priority: editPriority
			};
			const parsedNum = editBoxNumber.trim() ? Number(editBoxNumber.trim()) : null;
			if (parsedNum && parsedNum !== box.box_number) {
				payload.box_number = parsedNum;
			}
			const updated = await apiFetch<BoxDetail>(`/api/boxes/${encodeURIComponent(refParam)}`, {
				method: 'PATCH',
				body: JSON.stringify(payload)
			});
			box = updated;
			okMsg = 'Box saved.';
			if (parsedNum && String(parsedNum) !== refParam) {
				goto(`/b/${parsedNum}`, { replaceState: true });
			}
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to save.';
		} finally {
			saving = false;
		}
	}

	async function addItem(e: Event) {
		e.preventDefault();
		if (!box || !itemName.trim()) return;
		addingItem = true;
		errorMsg = '';
		try {
			await apiFetch(`/api/boxes/${encodeURIComponent(refParam)}/items`, {
				method: 'POST',
				body: JSON.stringify({
					name: itemName.trim(),
					quantity: itemQty,
					color_details: itemColor.trim()
				})
			});
			itemName = '';
			itemQty = 1;
			itemColor = '';
			await loadBox();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to add item.';
		} finally {
			addingItem = false;
		}
	}

	function startEditItem(it: BoxItem) {
		editingItemId = it.id;
		editItemName = it.name;
		editItemColor = it.color_details;
		editItemQty = it.quantity;
	}

	async function saveEditItem(e: Event) {
		e.preventDefault();
		if (!box || editingItemId === null || !editItemName.trim()) return;
		savingItem = true;
		errorMsg = '';
		try {
			await apiFetch(`/api/boxes/${encodeURIComponent(refParam)}/items/${editingItemId}`, {
				method: 'PATCH',
				body: JSON.stringify({
					name: editItemName.trim(),
					color_details: editItemColor.trim(),
					quantity: editItemQty
				})
			});
			editingItemId = null;
			await loadBox();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to update item.';
		} finally {
			savingItem = false;
		}
	}

	async function removeItem(itemId: number) {
		if (!box) return;
		try {
			await apiFetch(`/api/boxes/${encodeURIComponent(refParam)}/items/${itemId}`, { method: 'DELETE' });
			await loadBox();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to remove item.';
		}
	}

	async function deleteMedia(mediaId: number) {
		try {
			await apiFetch(`/api/media/${mediaId}`, { method: 'DELETE' });
			await loadBox();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to delete media.';
		}
	}

	async function deleteBox() {
		if (!box || !confirm(`Delete box ${formatBoxNumber(box.box_number, box.short_code)}?`)) return;
		await apiFetch(`/api/boxes/${encodeURIComponent(refParam)}`, { method: 'DELETE' });
		goto('/');
	}

	let shareUrl = $derived(
		box && typeof window !== 'undefined'
			? boxShareUrl(window.location.origin, box.box_number, box.short_code)
			: ''
	);

	async function handleCopyUrl() {
		if (!shareUrl) return;
		await navigator.clipboard.writeText(shareUrl);
		okMsg = 'Box link copied.';
	}

	onMount(() => {
		loadBox();
	});

	onDestroy(() => {
		if (pollTimer) {
			clearInterval(pollTimer);
			pollTimer = null;
		}
	});
</script>

{#if loading}
	<p class="muted">Loading box...</p>
{:else if !box}
	<div class="error-banner">{errorMsg || 'Box not found.'}</div>
	<p><a class="btn" href="/">Back to Boxes</a></p>
{:else}
	<div class="row" style="margin-bottom:1rem;">
		<a class="btn btn-sm" href="/">← Boxes</a>
		<span class="box-num-pill" style="font-size:1.75rem; padding:.4rem .9rem;">
			{formatBoxNumber(box.box_number, box.short_code)}
		</span>
		<span class="badge">{box.short_code}</span>
		<div class="spacer"></div>
		<button class="btn btn-amber btn-sm" type="button" onclick={() => (snapOpen = true)}>
			+ Add Media / AI Import
		</button>
		<a class="btn btn-sm" href="/labels?box={box.box_number ?? box.short_code}">Print Label</a>
	</div>

	{#if errorMsg}<div class="error-banner" style="margin-bottom:.85rem;">{errorMsg}</div>{/if}
	{#if okMsg}<div class="ok-banner" style="margin-bottom:.85rem;">{okMsg}</div>{/if}

	<div class="grid-2" style="align-items:start;">
		<form class="card" onsubmit={saveBox}>
			<h2 style="margin:0 0 .75rem; font-size:1.05rem;">Box Details &amp; Location</h2>
			<div class="stack">
				<div class="grid-2">
					<div>
						<label class="label" for="bd-num">Box Number</label>
						<input id="bd-num" class="input" type="number" min="1" bind:value={editBoxNumber} />
					</div>
					<div>
						<label class="label" for="bd-status">Status</label>
						<select id="bd-status" class="select" bind:value={editStatus}>
							<option value="packing">Packing</option>
							<option value="sealed">Sealed</option>
							<option value="in_storage">In Storage</option>
							<option value="moved">Moved</option>
							<option value="unpacked">Unpacked</option>
						</select>
					</div>
				</div>
				<div>
					<label class="label" for="bd-title">Title</label>
					<input id="bd-title" class="input" bind:value={editTitle} placeholder="Kitchen linens & appliances" />
				</div>
				<div>
					<label class="label" for="bd-room">Room / Category</label>
					<input id="bd-room" class="input" bind:value={editRoom} />
				</div>
				<div>
					<label class="label" for="bd-loc">Storage Location</label>
					<select id="bd-loc" class="select" bind:value={editLocId}>
						<option value="">Unassigned</option>
						{#each locations as loc (loc.id)}
							<option value={String(loc.id)}>{loc.path}</option>
						{/each}
					</select>
				</div>
				<div>
					<label class="label" for="bd-pos">Approximate Position in Storage</label>
					<input id="bd-pos" class="input" bind:value={editPos} placeholder="Back left wall, under Box 19" />
				</div>
				<div>
					<label class="label" for="bd-notes">Notes</label>
					<textarea id="bd-notes" class="textarea" rows="3" bind:value={editNotes}></textarea>
				</div>
				<div class="row">
					<label class="row" style="cursor:pointer;">
						<input type="checkbox" bind:checked={editFragile} /> Fragile
					</label>
					<label class="row" style="cursor:pointer;">
						<input type="checkbox" bind:checked={editPriority} /> Open First
					</label>
				</div>
				<div class="row">
					<button class="btn btn-primary" type="submit" disabled={saving}>
						{saving ? 'Saving...' : 'Save Changes'}
					</button>
					<div class="spacer"></div>
					<button class="btn btn-danger btn-sm" type="button" onclick={deleteBox}>Delete Box</button>
				</div>
			</div>
		</form>

		<div class="stack">
			<div class="card">
				<h2 style="margin:0 0 .65rem; font-size:1.05rem;">Items in Box ({box.items.length})</h2>
				<form onsubmit={addItem} class="row" style="margin-bottom:.75rem;">
					<input class="input" style="flex:2; min-width:140px;" bind:value={itemName} placeholder="Add item (e.g. Green tablecloth)" required />
					<input class="input" style="flex:1; min-width:100px;" bind:value={itemColor} placeholder="Color / details" />
					<input class="input" style="width:68px;" type="number" min="1" bind:value={itemQty} />
					<button class="btn btn-primary btn-sm" type="submit" disabled={addingItem}>Add</button>
				</form>

				{#if box.items.length === 0}
					<p class="muted" style="margin:0; font-size:.9rem;">No items listed yet.</p>
				{:else}
					<ul class="item-list">
						{#each box.items as it (it.id)}
							<li>
								{#if editingItemId === it.id}
									<form onsubmit={saveEditItem} class="row" style="width:100%;">
										<input class="input" style="flex:2; padding:.38rem .55rem;" bind:value={editItemName} required />
										<input class="input" style="flex:1; padding:.38rem .55rem;" bind:value={editItemColor} placeholder="Details" />
										<input class="input" style="width:60px; padding:.38rem .45rem;" type="number" min="1" bind:value={editItemQty} />
										<button class="btn btn-primary btn-sm" type="submit" disabled={savingItem}>Save</button>
										<button class="btn btn-sm" type="button" onclick={() => (editingItemId = null)}>Cancel</button>
									</form>
								{:else}
									<div>
										<strong>{it.name}</strong>
										{#if it.quantity > 1}<span class="badge">×{it.quantity}</span>{/if}
										{#if it.source === 'ai'}<span class="badge badge-teal">AI</span>{/if}
										{#if it.color_details}
											<span class="muted" style="font-size:.85rem;"> · {it.color_details}</span>
										{/if}
									</div>
									<div class="row" style="gap:.3rem; flex-shrink:0;">
										<button class="btn btn-sm" type="button" onclick={() => startEditItem(it)}>Edit</button>
										<button class="btn btn-sm btn-danger" type="button" onclick={() => removeItem(it.id)}>×</button>
									</div>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
			</div>

			{#if box.spotted_in_location_photos.length > 0}
				<div class="card">
					<h2 style="margin:0 0 .6rem; font-size:1.05rem;">Spotted in Storage Unit Photos</h2>
					<div class="stack">
						{#each box.spotted_in_location_photos as spot (spot.tag_id)}
							<div class="row" style="align-items:flex-start;">
								{#if spot.media.thumb_url}
									<a href={spot.media.medium_url || spot.media.file_url || '#'} target="_blank" rel="noopener">
										<img src={spot.media.thumb_url} alt="Storage unit view" style="width:96px; height:72px; object-fit:cover; border-radius:8px;" />
									</a>
								{/if}
								<div style="flex:1;">
									<strong>{spot.location_path || 'Storage overview'}</strong>
									{#if spot.position_hint}
										<div class="muted" style="font-size:.88rem;">{spot.position_hint}</div>
									{/if}
								</div>
							</div>
						{/each}
					</div>
				</div>
			{/if}

			<div class="card">
				<h2 style="margin:0 0 .7rem; font-size:1.05rem;">QR Code &amp; Box Link</h2>
				<div class="row" style="align-items:center;">
					{#if shareUrl}
						<div style="border:1px solid var(--border); padding:.4rem; border-radius:10px; background:#fff;">
							<QrSvg value={shareUrl} size={110} />
						</div>
					{/if}
					<div class="stack" style="flex:1; min-width:160px;">
						<div class="muted" style="font-size:.82rem; word-break:break-all;">{shareUrl}</div>
						<button class="btn btn-sm" type="button" onclick={handleCopyUrl}>Copy Box Link</button>
						<a class="btn btn-primary btn-sm" href="/labels?box={box.box_number ?? box.short_code}">
							Print Avery Label
						</a>
					</div>
				</div>
			</div>
		</div>
	</div>

	<div class="card" style="margin-top:1rem;">
		<div class="row" style="margin-bottom:.75rem;">
			<h2 style="margin:0; font-size:1.05rem;">Photos, Videos &amp; Audio ({box.media.length})</h2>
			<div class="spacer"></div>
			<button
				class="btn btn-sm"
				type="button"
				onclick={() => (showQuickVoice = !showQuickVoice)}
			>
				{showQuickVoice ? 'Close Recorder' : '● Record Audio Note'}
			</button>
			<button class="btn btn-amber btn-sm" type="button" onclick={() => (snapOpen = true)}>
				+ Add Media / AI Import to This Box
			</button>
		</div>

		{#if showQuickVoice}
			<div style="margin-bottom:.85rem;">
				<AudioRecorder
					disabled={importingVoice}
					importLabel={importingVoice
						? 'Uploading...'
						: `Import Audio Directly to ${formatBoxNumber(box.box_number, box.short_code)}`}
					onImport={importRecordedVoiceToBox}
				/>
			</div>
		{/if}

		{#if box.media.length === 0}
			<p class="muted" style="margin:0;">
				No photos, videos, or audio clips attached yet. Use <strong>Add Media / AI Import to This Box</strong> or record a spoken inventory note directly into this box.
			</p>
		{:else}
			<div class="grid-2">
				{#each box.media as m (m.id)}
					<div class="media-card">
						{#if m.media_kind === 'audio' && m.file_url}
							<div class="audio-card-player">
								<span class="badge badge-teal">Audio Clip</span>
								<audio controls src={m.file_url} style="width:100%; margin-top:.4rem;"></audio>
							</div>
						{:else if m.media_kind === 'video' && m.file_url}
							<!-- svelte-ignore a11y_media_has_caption -->
							<video controls playsinline poster={m.thumb_url ?? undefined} src={m.file_url} class="media-el"></video>
						{:else if m.medium_url || m.file_url}
							<a href={m.file_url || m.medium_url || '#'} target="_blank" rel="noopener">
								<img src={m.medium_url || m.file_url || ''} alt={m.caption || 'Box photo'} class="media-el" />
							</a>
						{:else if m.external_url}
							<a class="btn btn-sm" href={m.external_url} target="_blank" rel="noopener">
								Open in {m.external_source || 'External Source'}
							</a>
						{/if}

						<div class="row" style="margin-top:.5rem; gap:.35rem;">
							<span class="badge">{m.media_kind}</span>
							{#if m.duration_sec}
								<span class="badge">{Math.round(m.duration_sec)}s</span>
							{/if}
							{#if m.external_source}
								<span class="badge badge-amber">{m.external_source}</span>
							{/if}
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
							{#if aiEnabled && m.storage_mode === 'local'}
								<button
									class="btn btn-sm"
									type="button"
									disabled={analyzingMedia[m.id] || m.ai_status === 'queued' || m.ai_status === 'processing'}
									onclick={() => analyzeMedia(m.id)}
								>
									{m.ai_status === 'done' ? 'Re-analyze' : 'Analyze AI'}
								</button>
							{/if}
							<button class="btn btn-sm btn-danger" type="button" onclick={() => deleteMedia(m.id)}>Delete</button>
						</div>

						{#if m.ai_summary}
							<p style="margin:.4rem 0 0; font-size:.86rem; color:var(--teal); font-weight:600;">{m.ai_summary}</p>
						{/if}
						{#if m.ai_error}
							<p style="margin:.4rem 0 0; font-size:.84rem; color:#b91c1c;">{m.ai_error}</p>
						{/if}
						{#if m.caption}<p style="margin:.4rem 0 0; font-weight:600;">{m.caption}</p>{/if}
						{#if m.transcript}
							<p class="muted" style="margin:.35rem 0 0; font-size:.86rem;">
								<strong>Transcript:</strong> {m.transcript}
							</p>
						{/if}
						{#if m.visual_notes}
							<p class="muted" style="margin:.35rem 0 0; font-size:.86rem;">
								<strong>Visual notes:</strong> {m.visual_notes}
							</p>
						{/if}

						{#if m.keyframes && m.keyframes.length > 0}
							<div class="kf-strip">
								{#each m.keyframes as kf (kf.id)}
									<a href={kf.image_url} target="_blank" rel="noopener" class="kf-item">
										<img src={kf.thumb_url} alt="Frame at {kf.timestamp_sec}s" />
										<span>{kf.timestamp_sec.toFixed(1)}s</span>
									</a>
								{/each}
							</div>
						{/if}
					</div>
				{/each}
			</div>
		{/if}
	</div>

	<QuickSnapModal
		bind:open={snapOpen}
		defaultScope="box"
		defaultBoxRef={String(box.box_number ?? box.short_code)}
		lockedBoxId={box.id}
		lockedBoxLabel={formatBoxNumber(box.box_number, box.short_code)}
		onUploaded={() => loadBox(true)}
	/>
{/if}

<style>
	.audio-card-player {
		padding: 0.65rem;
		border-radius: 8px;
		background: var(--surface-bg);
		border: var(--card-border);
		backdrop-filter: blur(var(--surface-blur));
		-webkit-backdrop-filter: blur(var(--surface-blur));
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
	}
	.item-list {
		list-style: none;
		padding: 0;
		margin: 0;
		display: flex;
		flex-direction: column;
		gap: 0.45rem;
	}
	.item-list li {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
		padding: 0.5rem 0.65rem;
		border-radius: 9px;
		background: var(--surface-alt);
	}
	.media-card {
		border: var(--card-border);
		border-radius: 12px;
		padding: 0.75rem;
		background: var(--surface-bg);
		box-shadow: var(--shadow-card);
		backdrop-filter: blur(var(--surface-blur));
		-webkit-backdrop-filter: blur(var(--surface-blur));
	}
	.media-el {
		width: 100%;
		max-height: 280px;
		object-fit: cover;
		border-radius: 8px;
		background: #0f172a;
	}
	.kf-strip {
		display: flex;
		gap: 0.4rem;
		overflow-x: auto;
		margin-top: 0.55rem;
		padding-bottom: 0.25rem;
	}
	.kf-item {
		flex: 0 0 auto;
		text-align: center;
		font-size: 0.72rem;
		color: var(--muted);
	}
	.kf-item img {
		display: block;
		width: 82px;
		height: 58px;
		object-fit: cover;
		border-radius: 6px;
		border: 1px solid var(--border);
	}
</style>
