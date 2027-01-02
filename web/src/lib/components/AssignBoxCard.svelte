<script lang="ts">
	import {
		apiFetch,
		formatBoxNumber,
		type BoxDetail,
		type BoxSummary,
		type MediaAsset,
		type PendingImportItem,
		type StorageLocation
	} from '$lib/api';

	interface EditableItem extends PendingImportItem {
		include: boolean;
	}

	let {
		media,
		boxes = [],
		locations = [],
		onAssigned,
		onDismissed,
		onDeleted
	}: {
		media: MediaAsset;
		boxes: BoxSummary[];
		locations: StorageLocation[];
		onAssigned?: (result: { box: BoxDetail; media: MediaAsset }) => void;
		onDismissed?: () => void;
		onDeleted?: () => void;
	} = $props();

	let mode = $state<'existing' | 'new'>('existing');
	let boxSearch = $state('');
	let selectedBoxId = $state<number | null>(null);

	// New box fields pre-filled from AI suggestion
	let newBoxNum = $state('');
	let newTitle = $state('');
	let newRoom = $state('');
	let newLocationId = $state('');
	let newLocationName = $state('');
	let newPositionHint = $state('');
	let newNotes = $state('');
	let newFragile = $state(false);
	let newPriority = $state(false);

	// Editable items list
	let items = $state<EditableItem[]>([]);
	let quickItemName = $state('');
	let quickItemQty = $state(1);

	let submitting = $state(false);
	let errorMsg = $state('');

	let lastInitMediaId = $state<number | null>(null);

	$effect(() => {
		if (media.id !== lastInitMediaId) {
			lastInitMediaId = media.id;
			const p = media.ai_pending_import;
			mode = boxes.length > 0 ? 'existing' : 'new';
			selectedBoxId = null;
			boxSearch = '';
			newBoxNum = p?.suggested_box_number ? String(p.suggested_box_number) : '';
			newTitle = p?.suggested_title || media.caption || '';
			newRoom = p?.category_room || '';
			newPositionHint = p?.position_hint || '';
			newNotes = p?.notes || '';
			newFragile = Boolean(p?.is_fragile);
			newPriority = Boolean(p?.is_priority);

			const suggestedLoc = (p?.location_name || '').trim().toLowerCase();
			const matchedLoc = suggestedLoc
				? locations.find(
						(l) =>
							l.name.toLowerCase() === suggestedLoc || l.path.toLowerCase() === suggestedLoc
					)
				: undefined;
			newLocationId = matchedLoc ? String(matchedLoc.id) : '';
			newLocationName = matchedLoc ? '' : p?.location_name || '';

			items = (p?.items ?? []).map((it) => ({
				name: it.name,
				quantity: it.quantity || 1,
				color_details: it.color_details || '',
				category: it.category || '',
				notes: it.notes || '',
				source: 'ai',
				include: true
			}));
			errorMsg = '';
		}
	});

	let filteredBoxes = $derived.by(() => {
		const q = boxSearch.trim().toLowerCase();
		if (!q) return boxes;
		return boxes.filter((b) => {
			const hay = [
				b.box_number !== null ? `#${b.box_number} ${b.box_number}` : '',
				b.short_code,
				b.title,
				b.category_room,
				b.location_path,
				b.position_hint
			]
				.join(' ')
				.toLowerCase();
			return hay.includes(q);
		});
	});

	let selectedBox = $derived(boxes.find((b) => b.id === selectedBoxId) ?? null);
	let includedCount = $derived(items.filter((it) => it.include && it.name.trim()).length);

	function addManualItem() {
		if (!quickItemName.trim()) return;
		items = [
			...items,
			{
				name: quickItemName.trim(),
				quantity: Math.max(1, quickItemQty || 1),
				color_details: '',
				category: '',
				notes: '',
				source: 'manual',
				include: true
			}
		];
		quickItemName = '';
		quickItemQty = 1;
	}

	async function handleConfirm(e: Event) {
		e.preventDefault();
		errorMsg = '';
		if (mode === 'existing' && !selectedBoxId) {
			errorMsg = 'Select an existing box first, or switch to "Create a New Box".';
			return;
		}
		submitting = true;
		try {
			const selectedItems = items
				.filter((it) => it.include && it.name.trim())
				.map((it) => ({
					name: it.name.trim(),
					quantity: Math.max(1, Number(it.quantity) || 1),
					color_details: it.color_details.trim(),
					category: it.category.trim(),
					notes: it.notes.trim(),
					source: it.source || 'ai'
				}));

			const payload: Record<string, unknown> =
				mode === 'existing'
					? {
							mode: 'existing',
							box_id: selectedBoxId,
							items: selectedItems
						}
					: {
							mode: 'new',
							box_number: newBoxNum.trim() ? Number(newBoxNum.trim()) : null,
							title: newTitle.trim(),
							category_room: newRoom.trim(),
							location_id: newLocationId ? Number(newLocationId) : null,
							location_name: !newLocationId ? newLocationName.trim() : '',
							position_hint: newPositionHint.trim(),
							notes: newNotes.trim(),
							is_fragile: newFragile,
							is_priority: newPriority,
							items: selectedItems
						};

			const res = await apiFetch<{ media: MediaAsset; box: BoxDetail }>(
				`/api/media/${media.id}/assign-box`,
				{
					method: 'POST',
					body: JSON.stringify(payload)
				}
			);
			if (typeof window !== 'undefined') {
				window.dispatchEvent(new CustomEvent('boxes:pending-updated'));
			}
			onAssigned?.(res);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not assign box.';
		} finally {
			submitting = false;
		}
	}

	async function handleDismiss() {
		submitting = true;
		errorMsg = '';
		try {
			await apiFetch(`/api/media/${media.id}/dismiss-pending`, { method: 'POST' });
			if (typeof window !== 'undefined') {
				window.dispatchEvent(new CustomEvent('boxes:pending-updated'));
			}
			onDismissed?.();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not dismiss pending import.';
		} finally {
			submitting = false;
		}
	}

	async function handleDelete() {
		if (!confirm('Delete this pending media import permanently?')) return;
		submitting = true;
		errorMsg = '';
		try {
			await apiFetch(`/api/media/${media.id}`, { method: 'DELETE' });
			if (typeof window !== 'undefined') {
				window.dispatchEvent(new CustomEvent('boxes:pending-updated'));
			}
			onDeleted?.();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not delete media.';
		} finally {
			submitting = false;
		}
	}
</script>

<div class="card assign-card">
	<div class="row" style="margin-bottom:.65rem;">
		<span class="badge badge-amber">Needs Box Assignment</span>
		<span class="badge">{media.media_kind}</span>
		{#if media.duration_sec}
			<span class="badge">{Math.round(media.duration_sec)}s</span>
		{/if}
		<div class="spacer"></div>
		{#if onDismissed}
			<button class="btn btn-sm" type="button" disabled={submitting} onclick={handleDismiss}>
				Leave in Inbox
			</button>
		{/if}
		{#if onDeleted}
			<button class="btn btn-sm btn-danger" type="button" disabled={submitting} onclick={handleDelete}>
				Delete
			</button>
		{/if}
	</div>

	{#if errorMsg}
		<div class="error-banner" style="margin-bottom:.7rem;">{errorMsg}</div>
	{/if}

	<div class="assign-preview">
		{#if media.media_kind === 'audio' && media.file_url}
			<audio controls src={media.file_url} style="width:100%;"></audio>
		{:else if media.media_kind === 'video' && media.file_url}
			<!-- svelte-ignore a11y_media_has_caption -->
			<video
				controls
				playsinline
				poster={media.thumb_url ?? undefined}
				src={media.file_url}
				class="preview-visual"
			></video>
		{:else if media.medium_url || media.file_url}
			<img
				src={media.medium_url || media.file_url || ''}
				alt={media.caption || 'Pending media import'}
				class="preview-visual"
			/>
		{/if}

		{#if media.caption}
			<p style="margin:.45rem 0 0; font-weight:600; font-size:.92rem;">{media.caption}</p>
		{/if}
		{#if media.transcript}
			<p class="muted" style="margin:.3rem 0 0; font-size:.84rem;">
				<strong>Transcript:</strong> {media.transcript}
			</p>
		{/if}
		{#if media.visual_notes}
			<p class="muted" style="margin:.3rem 0 0; font-size:.84rem;">
				<strong>Visual notes:</strong> {media.visual_notes}
			</p>
		{/if}
	</div>

	<div class="items-section">
		<div class="row" style="margin-bottom:.4rem;">
			<span class="label" style="margin:0;">
				Extracted Items to Commit ({includedCount})
			</span>
		</div>

		{#if items.length > 0}
			<div class="pending-item-list">
				{#each items as item, idx (idx)}
					<div class="pending-item-row">
						<input type="checkbox" bind:checked={item.include} aria-label="Include {item.name}" />
						<input
							class="input compact-input"
							style="flex:2; min-width:120px;"
							bind:value={item.name}
							placeholder="Item name"
						/>
						<input
							class="input compact-input"
							style="flex:1; min-width:85px;"
							bind:value={item.color_details}
							placeholder="Color / notes"
						/>
						<input
							class="input compact-input"
							style="width:58px;"
							type="number"
							min="1"
							bind:value={item.quantity}
							aria-label="Quantity"
						/>
					</div>
				{/each}
			</div>
		{:else}
			<p class="muted" style="margin:0 0 .45rem; font-size:.84rem;">
				No specific items extracted — media will still be attached to your chosen box.
			</p>
		{/if}

		<div class="row" style="margin-top:.45rem;">
			<input
				class="input compact-input"
				style="flex:1; min-width:140px;"
				bind:value={quickItemName}
				placeholder="+ Add another item before confirming..."
				onkeydown={(e) => {
					if (e.key === 'Enter') {
						e.preventDefault();
						addManualItem();
					}
				}}
			/>
			<input
				class="input compact-input"
				style="width:58px;"
				type="number"
				min="1"
				bind:value={quickItemQty}
				aria-label="New item quantity"
			/>
			<button class="btn btn-sm" type="button" onclick={addManualItem}>Add</button>
		</div>
	</div>

	<form onsubmit={handleConfirm} class="stack-md" style="margin-top:.85rem;">
		<div class="mode-tabs">
			<button
				type="button"
				class="btn btn-sm"
				class:btn-primary={mode === 'existing'}
				onclick={() => (mode = 'existing')}
			>
				Add to Existing Box
			</button>
			<button
				type="button"
				class="btn btn-sm"
				class:btn-primary={mode === 'new'}
				onclick={() => (mode = 'new')}
			>
				Create a New Box
			</button>
		</div>

		{#if mode === 'existing'}
			<div class="stack-sm">
				<input
					class="input"
					type="search"
					bind:value={boxSearch}
					placeholder="Search boxes by #, code, title, room, or location..."
				/>
				{#if filteredBoxes.length === 0}
					<p class="muted" style="margin:0; font-size:.86rem;">
						No matching existing boxes. Switch to <strong>Create a New Box</strong> above.
					</p>
				{:else}
					<div class="box-picker-list">
						{#each filteredBoxes.slice(0, 40) as b (b.id)}
							<button
								type="button"
								class="box-picker-option"
								class:selected={selectedBoxId === b.id}
								onclick={() => (selectedBoxId = b.id)}
							>
								<span class="box-num-pill picker-pill">
									{formatBoxNumber(b.box_number, b.short_code)}
								</span>
								<div class="picker-meta">
									<strong>{b.title || b.category_room || 'Untitled box'}</strong>
									<div class="muted" style="font-size:.78rem;">
										{[b.short_code, b.category_room, b.location_path]
											.filter(Boolean)
											.join(' · ')}
									</div>
								</div>
							</button>
						{/each}
					</div>
				{/if}

				<button
					class="btn btn-primary"
					type="submit"
					disabled={submitting || !selectedBoxId}
				>
					{#if submitting}
						Saving...
					{:else if selectedBox}
						Add Media &amp; {includedCount} Item{includedCount === 1 ? '' : 's'} to Box {formatBoxNumber(
							selectedBox.box_number,
							selectedBox.short_code
						)}
					{:else}
						Select an Existing Box Above
					{/if}
				</button>
			</div>
		{:else}
			<div class="grid-2">
				<div>
					<label class="label" for="ab-title-{media.id}">Box Title</label>
					<input
						id="ab-title-{media.id}"
						class="input"
						bind:value={newTitle}
						placeholder="e.g. Winter Coats & Scarves"
					/>
				</div>
				<div>
					<label class="label" for="ab-room-{media.id}">Room / Category</label>
					<input
						id="ab-room-{media.id}"
						class="input"
						bind:value={newRoom}
						placeholder="Kitchen, Garage, Closet..."
					/>
				</div>
				<div>
					<label class="label" for="ab-num-{media.id}">Box # (blank = auto next #)</label>
					<input
						id="ab-num-{media.id}"
						class="input"
						type="number"
						min="1"
						bind:value={newBoxNum}
						placeholder="Auto"
					/>
				</div>
				<div>
					<label class="label" for="ab-loc-{media.id}">Storage Location</label>
					<select id="ab-loc-{media.id}" class="select" bind:value={newLocationId}>
						<option value="">{newLocationName ? `Create "${newLocationName}"` : 'Unassigned'}</option>
						{#each locations as loc (loc.id)}
							<option value={String(loc.id)}>{loc.path}</option>
						{/each}
					</select>
				</div>
				{#if !newLocationId}
					<div>
						<label class="label" for="ab-locname-{media.id}">Or New Location Name</label>
						<input
							id="ab-locname-{media.id}"
							class="input"
							bind:value={newLocationName}
							placeholder="e.g. Garage › North Wall"
						/>
					</div>
				{/if}
				<div>
					<label class="label" for="ab-pos-{media.id}">Position Hint (optional)</label>
					<input
						id="ab-pos-{media.id}"
						class="input"
						bind:value={newPositionHint}
						placeholder="Top shelf, left stack..."
					/>
				</div>
			</div>

			<div class="row">
				<label class="row" style="cursor:pointer; font-size:.88rem;">
					<input type="checkbox" bind:checked={newFragile} /> Fragile
				</label>
				<label class="row" style="cursor:pointer; font-size:.88rem;">
					<input type="checkbox" bind:checked={newPriority} /> Open First
				</label>
			</div>

			<button class="btn btn-primary" type="submit" disabled={submitting}>
				{submitting
					? 'Creating Box...'
					: `Create New Box & Add ${includedCount} Item${includedCount === 1 ? '' : 's'}`}
			</button>
		{/if}
	</form>
</div>

<style>
	.assign-card {
		border: 2px solid var(--warn);
	}
	.assign-preview {
		margin-bottom: 0.75rem;
	}
	.preview-visual {
		width: 100%;
		max-height: 220px;
		object-fit: cover;
		border-radius: 8px;
		background: #0f172a;
	}
	.items-section {
		padding: 0.65rem 0.75rem;
		border-radius: var(--r-md);
		background: var(--surface-bg);
		border: var(--card-border);
		backdrop-filter: blur(var(--surface-blur));
		-webkit-backdrop-filter: blur(var(--surface-blur));
	}
	.pending-item-list {
		display: flex;
		flex-direction: column;
		gap: 0.4rem;
	}
	.pending-item-row {
		display: flex;
		align-items: center;
		gap: 0.4rem;
		flex-wrap: wrap;
	}
	.compact-input {
		padding: 0.4rem 0.55rem;
		font-size: 0.86rem;
	}
	.stack-md {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
	}
	.stack-sm {
		display: flex;
		flex-direction: column;
		gap: 0.55rem;
	}
	.mode-tabs {
		display: flex;
		gap: 0.45rem;
		flex-wrap: wrap;
	}
	.box-picker-list {
		max-height: 210px;
		overflow-y: auto;
		display: flex;
		flex-direction: column;
		gap: 0.4rem;
		padding-right: 0.15rem;
	}
	.box-picker-option {
		display: flex;
		align-items: center;
		gap: 0.65rem;
		width: 100%;
		text-align: left;
		padding: 0.5rem 0.65rem;
		border-radius: var(--r-md);
		border: var(--card-border);
		background: var(--surface-bg);
		color: var(--text);
		cursor: pointer;
	}
	.box-picker-option:hover {
		border-color: var(--accent);
	}
	.box-picker-option.selected {
		border: 2px solid var(--accent);
		background: var(--accent-soft);
	}
	.picker-pill {
		font-size: 0.9rem;
		min-width: 2.5rem;
		padding: 0.2rem 0.45rem;
	}
	.picker-meta {
		flex: 1;
		min-width: 0;
	}
</style>
