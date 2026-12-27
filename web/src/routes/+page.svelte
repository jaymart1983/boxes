<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/stores';
	import {
		apiFetch,
		formatBoxNumber,
		formatStatus,
		type BoxSummary,
		type SearchResults,
		type StorageLocation
	} from '$lib/api';
	import { parseScannedTarget } from '$lib/qr';
	import QrScanModal from '$lib/components/QrScanModal.svelte';

	let boxes = $state<BoxSummary[]>([]);
	let locations = $state<StorageLocation[]>([]);
	let loading = $state(true);
	let errorMsg = $state('');

	let query = $state('');
	let statusFilter = $state('');
	let locationFilter = $state('');
	let searchResults = $state<SearchResults | null>(null);
	let searching = $state(false);
	let searchTimer: ReturnType<typeof setTimeout> | null = null;
	let scanOpen = $state(false);

	// Optional manual box form (secondary since Gemini/Antigravity creates most boxes)
	let showCreate = $state(false);
	let newNum = $state('');
	let newTitle = $state('');
	let newRoom = $state('');
	let newLocationId = $state('');
	let newPosition = $state('');
	let newFragile = $state(false);
	let newPriority = $state(false);
	let creating = $state(false);

	function buildQuery(entries: [string, string][]): string {
		return entries
			.filter(([, v]) => Boolean(v))
			.map(([k, v]) => `${encodeURIComponent(k)}=${encodeURIComponent(v)}`)
			.join('&');
	}

	async function loadBoxes() {
		loading = true;
		errorMsg = '';
		try {
			const qs = buildQuery([
				['status', statusFilter],
				['location_id', locationFilter]
			]);
			const [bRes, lRes] = await Promise.all([
				apiFetch<{ boxes: BoxSummary[] }>(`/api/boxes${qs ? `?${qs}` : ''}`),
				apiFetch<{ locations: StorageLocation[] }>('/api/locations')
			]);
			boxes = bRes.boxes;
			locations = lRes.locations;
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load boxes.';
		} finally {
			loading = false;
		}
	}

	function scheduleSearch() {
		if (searchTimer) clearTimeout(searchTimer);
		const q = query.trim();
		if (!q) {
			searchResults = null;
			searching = false;
			return;
		}
		searching = true;
		searchTimer = setTimeout(async () => {
			try {
				const qs = buildQuery([
					['q', q],
					['status', statusFilter],
					['location_id', locationFilter]
				]);
				searchResults = await apiFetch<SearchResults>(`/api/search?${qs}`);
			} catch (err) {
				errorMsg = err instanceof Error ? err.message : 'Search failed.';
			} finally {
				searching = false;
			}
		}, 180);
	}

	let directJumpTarget = $derived.by(() => {
		const q = query.trim();
		if (!/^(?:BOX[-#\s]*)?\d+$/i.test(q)) return null;
		return parseScannedTarget(q);
	});

	function handleSearchSubmit(e: Event) {
		e.preventDefault();
		if (directJumpTarget) {
			goto(directJumpTarget);
		}
	}

	async function createBox(e: Event) {
		e.preventDefault();
		creating = true;
		errorMsg = '';
		try {
			const payload: Record<string, unknown> = {
				title: newTitle.trim(),
				category_room: newRoom.trim(),
				position_hint: newPosition.trim(),
				is_fragile: newFragile,
				is_priority: newPriority
			};
			if (newNum.trim()) payload.box_number = Number(newNum.trim());
			if (newLocationId) payload.location_id = Number(newLocationId);

			const created = await apiFetch<{ box_number: number | null; short_code: string }>('/api/boxes', {
				method: 'POST',
				body: JSON.stringify(payload)
			});
			showCreate = false;
			goto(`/b/${created.box_number ?? created.short_code}`);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not create box.';
		} finally {
			creating = false;
		}
	}

	onMount(() => {
		loadBoxes();
		if ($page.url.searchParams.get('scan') === '1') {
			scanOpen = true;
		}
	});
</script>

<div class="row" style="margin-bottom:.85rem;">
	<div>
		<h1 style="margin:0; font-size:1.5rem;">Boxes</h1>
		<p class="muted" style="margin:.15rem 0 0; font-size:.88rem;">
			Scan a QR code, jump to a box #, or search items indexed by Gemini &amp; Antigravity.
		</p>
	</div>
	<div class="spacer"></div>
	<button class="btn btn-primary" type="button" onclick={() => (scanOpen = true)}>
		Scan QR Code
	</button>
	<a class="btn btn-sm" href="/labels">Labels</a>
	<button class="btn btn-sm" type="button" onclick={() => (showCreate = !showCreate)}>
		{showCreate ? 'Cancel' : '+ Add Box'}
	</button>
</div>

{#if errorMsg}
	<div class="error-banner" style="margin-bottom:1rem;">{errorMsg}</div>
{/if}

{#if showCreate}
	<form class="card" onsubmit={createBox} style="margin-bottom:1rem;">
		<h2 style="margin:0 0 .75rem; font-size:1.08rem;">Add Box Manually</h2>
		<div class="grid-2">
			<div>
				<label class="label" for="nb-num">Box Number (leave blank for next #)</label>
				<input id="nb-num" class="input" type="number" min="1" bind:value={newNum} placeholder="Auto" />
			</div>
			<div>
				<label class="label" for="nb-room">Room / Category</label>
				<input id="nb-room" class="input" bind:value={newRoom} placeholder="Kitchen, Garage, Office..." />
			</div>
			<div>
				<label class="label" for="nb-title">Short Title</label>
				<input id="nb-title" class="input" bind:value={newTitle} placeholder="Small appliances & linens" />
			</div>
			<div>
				<label class="label" for="nb-loc">Storage Location</label>
				<select id="nb-loc" class="select" bind:value={newLocationId}>
					<option value="">Not assigned yet</option>
					{#each locations as loc (loc.id)}
						<option value={String(loc.id)}>{loc.path}</option>
					{/each}
				</select>
			</div>
			<div>
				<label class="label" for="nb-pos">Approximate Spot / Stack Hint</label>
				<input id="nb-pos" class="input" bind:value={newPosition} placeholder="Back left wall, middle stack" />
			</div>
			<div class="row" style="align-items:flex-end; padding-bottom:.4rem;">
				<label class="row" style="cursor:pointer;">
					<input type="checkbox" bind:checked={newFragile} /> Fragile
				</label>
				<label class="row" style="cursor:pointer;">
					<input type="checkbox" bind:checked={newPriority} /> Open First
				</label>
			</div>
		</div>
		<div class="row" style="margin-top:.85rem;">
			<button class="btn btn-primary" type="submit" disabled={creating}>
				{creating ? 'Creating...' : 'Create & Open Box'}
			</button>
		</div>
	</form>
{/if}

<form class="card" onsubmit={handleSearchSubmit} style="margin-bottom:1rem;">
	<div class="row">
		<input
			class="input"
			style="flex:2; min-width:200px;"
			type="search"
			bind:value={query}
			oninput={scheduleSearch}
			placeholder='Type box # (e.g. 42) or search "green tablecloth", "waffle"...'
		/>
		{#if directJumpTarget}
			<button class="btn btn-primary btn-sm" type="submit">Open Box #{query.trim().replace(/\D+/g, '')}</button>
		{/if}
		<select
			class="select"
			style="flex:1; min-width:130px;"
			bind:value={statusFilter}
			onchange={() => {
				loadBoxes();
				scheduleSearch();
			}}
		>
			<option value="">All statuses</option>
			<option value="packing">Packing</option>
			<option value="sealed">Sealed</option>
			<option value="in_storage">In Storage</option>
			<option value="moved">Moved</option>
			<option value="unpacked">Unpacked</option>
		</select>
		<select
			class="select"
			style="flex:1; min-width:140px;"
			bind:value={locationFilter}
			onchange={() => {
				loadBoxes();
				scheduleSearch();
			}}
		>
			<option value="">All locations</option>
			{#each locations as loc (loc.id)}
				<option value={String(loc.id)}>{loc.path}</option>
			{/each}
		</select>
	</div>
</form>

{#if query.trim()}
	{#if searching}
		<p class="muted">Searching...</p>
	{:else if searchResults}
		<h2 style="font-size:1.05rem; margin:.5rem 0;">
			Matching Boxes ({searchResults.boxes.length})
		</h2>
		{#if searchResults.boxes.length === 0}
			<p class="muted">No matching boxes in text index. Ask Gemini or Antigravity via MCP to inspect photos visually.</p>
		{:else}
			<div class="grid-3" style="margin-bottom:1.25rem;">
				{#each searchResults.boxes as b (b.id)}
					<a class="card box-card" href="/b/{b.box_number ?? b.short_code}">
						<div class="row">
							<span class="box-num-pill">{formatBoxNumber(b.box_number, b.short_code)}</span>
							<span class="badge badge-teal">{formatStatus(b.status)}</span>
						</div>
						<div style="font-weight:700; margin-top:.45rem;">{b.title || b.category_room || 'Untitled box'}</div>
						{#if b.location_path || b.position_hint}
							<div class="muted" style="font-size:.85rem;">
								{b.location_path}{b.location_path && b.position_hint ? ' · ' : ''}{b.position_hint}
							</div>
						{/if}
						{#if b.matched_items && b.matched_items.length > 0}
							<div class="row" style="margin-top:.4rem;">
								{#each b.matched_items as itemName (itemName)}
									<span class="badge badge-amber">{itemName}</span>
								{/each}
							</div>
						{/if}
					</a>
				{/each}
			</div>
		{/if}

		{#if searchResults.dispositions.length > 0}
			<h2 style="font-size:1.05rem; margin:.5rem 0;">
				Donated / Sold / Loose ({searchResults.dispositions.length})
			</h2>
			<div class="grid-2" style="margin-bottom:1.25rem;">
				{#each searchResults.dispositions as d (d.id)}
					<a class="card" href="/dispositions">
						<div class="row">
							<strong>{d.name}</strong>
							<span class="badge badge-amber">{d.disposition}</span>
						</div>
						{#if d.notes || d.recipient_or_buyer}
							<p class="muted" style="margin:.35rem 0 0; font-size:.88rem;">
								{d.recipient_or_buyer}{d.recipient_or_buyer && d.notes ? ' · ' : ''}{d.notes}
							</p>
						{/if}
					</a>
				{/each}
			</div>
		{/if}

		{#if searchResults.media.length > 0}
			<h2 style="font-size:1.05rem; margin:.5rem 0;">
				Matching Photos / Videos / Audio ({searchResults.media.length})
			</h2>
			<div class="grid-3">
				{#each searchResults.media as m (m.id)}
					<a class="card" href={m.box_number ? `/b/${m.box_number}` : '/inbox'}>
						{#if m.thumb_url}
							<img src={m.thumb_url} alt={m.caption || 'Media match'} class="thumb" />
						{/if}
						<div class="row" style="margin-top:.4rem;">
							<span class="badge">{m.media_kind}</span>
							{#if m.box_number}
								<span class="badge badge-teal">Box #{m.box_number}</span>
							{:else if m.ai_status === 'needs_box_assignment'}
								<span class="badge badge-amber">Needs Box</span>
							{/if}
						</div>
						{#if m.caption || m.visual_notes || m.transcript}
							<p class="muted" style="margin:.35rem 0 0; font-size:.85rem;">
								{m.caption || m.visual_notes || m.transcript}
							</p>
						{/if}
					</a>
				{/each}
			</div>
		{/if}
	{/if}
{:else if loading}
	<p class="muted">Loading boxes...</p>
{:else if boxes.length === 0}
	<div class="card" style="text-align:center; padding:2rem 1rem;">
		<h2 style="margin:0 0 .4rem;">No boxes yet</h2>
		<p class="muted" style="margin:0 0 1rem;">
			Write or print a box number, snap a photo/video for Gemini or Antigravity to index, or scan a QR label.
		</p>
		<div class="row" style="justify-content:center;">
			<button class="btn btn-primary" type="button" onclick={() => (scanOpen = true)}>Scan QR Code</button>
			<a class="btn" href="/labels">Print Avery Labels</a>
		</div>
	</div>
{:else}
	<div class="grid-3">
		{#each boxes as b (b.id)}
			<a class="card box-card" href="/b/{b.box_number ?? b.short_code}">
				{#if b.thumb_url}
					<img src={b.thumb_url} alt="Box {b.box_number ?? b.short_code}" class="thumb" />
				{/if}
				<div class="row" style="margin-top:{b.thumb_url ? '.6rem' : '0'};">
					<span class="box-num-pill">{formatBoxNumber(b.box_number, b.short_code)}</span>
					<span class="badge badge-teal">{formatStatus(b.status)}</span>
					{#if b.is_fragile}<span class="badge badge-danger">Fragile</span>{/if}
					{#if b.is_priority}<span class="badge badge-amber">Priority</span>{/if}
				</div>
				<div style="font-weight:700; margin-top:.45rem;">{b.title || b.category_room || 'Untitled box'}</div>
				{#if b.location_path || b.position_hint}
					<div class="muted" style="font-size:.85rem; margin-top:.2rem;">
						{b.location_path}{b.location_path && b.position_hint ? ' · ' : ''}{b.position_hint}
					</div>
				{/if}
				<div class="muted" style="font-size:.8rem; margin-top:.4rem;">
					{b.item_count ?? 0} items · {b.media_count ?? 0} photos/videos
				</div>
			</a>
		{/each}
	</div>
{/if}

<QrScanModal bind:open={scanOpen} />

<style>
	.box-card {
		display: flex;
		flex-direction: column;
		transition: transform 0.1s ease, border-color 0.12s ease;
	}
	.box-card:hover {
		border-color: var(--accent);
		transform: translateY(-1px);
	}
	.thumb {
		width: 100%;
		height: 150px;
		object-fit: cover;
		border-radius: 10px;
		background: var(--surface-alt);
	}
</style>
