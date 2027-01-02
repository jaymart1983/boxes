<script lang="ts">
	import { onMount } from 'svelte';
	import { apiFetch, type MediaAsset, type PlaceMatch, type StorageLocation } from '$lib/api';
	import QuickSnapModal from '$lib/components/QuickSnapModal.svelte';
	import FacilityMap, { type MapPin } from '$lib/components/FacilityMap.svelte';

	interface LocationDetail extends StorageLocation {
		boxes: { id: number; box_number: number | null; short_code: string; title: string; status: string; position_hint: string }[];
		media: MediaAsset[];
	}

	let locations = $state<StorageLocation[]>([]);
	let selectedId = $state<number | null>(null);
	let detail = $state<LocationDetail | null>(null);
	let errorMsg = $state('');
	let okMsg = $state('');

	// New facility / zone form
	let newName = $state('');
	let newParentId = $state('');
	let newAddress = $state('');
	let newPhone = $state('');
	let newUnit = $state('');
	let newGate = $state('');
	let newHours = $state('');
	let newWebsite = $state('');
	let newDesc = $state('');
	let newLat = $state<number | null>(null);
	let newLon = $state<number | null>(null);
	let newPlaceId = $state('');
	let creating = $state(false);

	// Nearby facility search using phone GPS
	let searchQuery = $state('');
	let searching = $state(false);
	let gpsLat = $state<number | null>(null);
	let gpsLon = $state<number | null>(null);
	let gpsStatus = $state('');
	let placeResults = $state<PlaceMatch[]>([]);
	let pickedPlaceId = $state('');

	// Edit existing selected facility
	let editingDetail = $state(false);
	let editName = $state('');
	let editAddress = $state('');
	let editPhone = $state('');
	let editUnit = $state('');
	let editGate = $state('');
	let editHours = $state('');
	let editWebsite = $state('');
	let editDesc = $state('');
	let editLat = $state<number | null>(null);
	let editLon = $state<number | null>(null);
	let savingEdit = $state(false);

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
		editingDetail = false;
		try {
			const d = await apiFetch<LocationDetail>(`/api/locations/${id}`);
			detail = d;
			editName = d.name;
			editAddress = d.address;
			editPhone = d.phone;
			editUnit = d.unit_number;
			editGate = d.gate_code;
			editHours = d.hours;
			editWebsite = d.website;
			editDesc = d.description;
			editLat = d.latitude;
			editLon = d.longitude;
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load location details.';
		}
	}

	function requestPhoneLocation(): Promise<{ lat: number; lon: number } | null> {
		return new Promise((resolve) => {
			if (typeof navigator === 'undefined' || !navigator.geolocation) {
				gpsStatus = 'Browser geolocation unavailable — searching by name only.';
				resolve(null);
				return;
			}
			gpsStatus = 'Getting your phone location...';
			navigator.geolocation.getCurrentPosition(
				(pos) => {
					gpsLat = Number(pos.coords.latitude.toFixed(6));
					gpsLon = Number(pos.coords.longitude.toFixed(6));
					gpsStatus = `Phone GPS locked (${gpsLat.toFixed(4)}, ${gpsLon.toFixed(4)})`;
					resolve({ lat: gpsLat, lon: gpsLon });
				},
				() => {
					gpsStatus = 'Location permission denied — searching by name/city instead.';
					resolve(null);
				},
				{ enableHighAccuracy: false, timeout: 8000, maximumAge: 120000 }
			);
		});
	}

	async function findClosestFacility(e?: Event) {
		e?.preventDefault();
		const q = (searchQuery || newName).trim();
		if (q.length < 2) {
			errorMsg = 'Type a storage facility name (e.g. Public Storage, Extra Space, U-Haul).';
			return;
		}
		searching = true;
		errorMsg = '';
		try {
			let lat = gpsLat;
			let lon = gpsLon;
			if (lat === null || lon === null) {
				const coords = await requestPhoneLocation();
				if (coords) {
					lat = coords.lat;
					lon = coords.lon;
				}
			}
			const parts = [`q=${encodeURIComponent(q)}`];
			if (lat !== null && lon !== null) {
				parts.push(`lat=${encodeURIComponent(String(lat))}`);
				parts.push(`lon=${encodeURIComponent(String(lon))}`);
			}
			const res = await apiFetch<{ results: PlaceMatch[] }>(`/api/locations/place-search?${parts.join('&')}`);
			placeResults = res.results;
			if (placeResults.length === 0) {
				errorMsg = 'No matching places found. Try adding your city or ZIP code.';
			} else {
				applyPlaceMatch(placeResults[0]);
			}
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Facility search failed.';
		} finally {
			searching = false;
		}
	}

	function applyPlaceMatch(p: PlaceMatch) {
		pickedPlaceId = p.place_id;
		newName = p.name;
		newAddress = p.address;
		newPhone = p.phone;
		newHours = p.hours;
		newWebsite = p.website;
		newLat = p.latitude;
		newLon = p.longitude;
		newPlaceId = p.place_id;
	}

	let searchMapPins = $derived.by<MapPin[]>(() => {
		const out: MapPin[] = [];
		if (gpsLat !== null && gpsLon !== null) {
			out.push({ id: 'me', label: 'Your location', lat: gpsLat, lon: gpsLon, kind: 'user' });
		}
		for (const p of placeResults) {
			out.push({
				id: p.place_id,
				label: `${p.name}${p.distance_miles !== null ? ` (${p.distance_miles} mi)` : ''}`,
				lat: p.latitude,
				lon: p.longitude,
				kind: p.place_id === pickedPlaceId ? 'selected' : 'candidate'
			});
		}
		if (newLat !== null && newLon !== null && !placeResults.some((p) => p.place_id === pickedPlaceId)) {
			out.push({ id: 'picked', label: newName || 'Selected spot', lat: newLat, lon: newLon, kind: 'selected' });
		}
		return out;
	});

	let detailMapPins = $derived.by<MapPin[]>(() => {
		if (!detail || detail.latitude === null || detail.longitude === null) return [];
		return [
			{
				id: String(detail.id),
				label: detail.name,
				lat: detail.latitude,
				lon: detail.longitude,
				kind: 'selected'
			}
		];
	});

	async function createLocation(e: Event) {
		e.preventDefault();
		if (!newName.trim()) return;
		creating = true;
		errorMsg = '';
		okMsg = '';
		try {
			const created = await apiFetch<{ id: number }>('/api/locations', {
				method: 'POST',
				body: JSON.stringify({
					name: newName.trim(),
					parent_id: newParentId ? Number(newParentId) : null,
					address: newAddress.trim(),
					phone: newPhone.trim(),
					unit_number: newUnit.trim(),
					gate_code: newGate.trim(),
					hours: newHours.trim(),
					website: newWebsite.trim(),
					description: newDesc.trim(),
					latitude: newLat,
					longitude: newLon,
					place_id: newPlaceId
				})
			});
			newName = '';
			newParentId = '';
			newAddress = '';
			newPhone = '';
			newUnit = '';
			newGate = '';
			newHours = '';
			newWebsite = '';
			newDesc = '';
			newLat = null;
			newLon = null;
			newPlaceId = '';
			searchQuery = '';
			placeResults = [];
			pickedPlaceId = '';
			okMsg = 'Storage location saved.';
			await loadLocations();
			await selectLocation(created.id);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not create location.';
		} finally {
			creating = false;
		}
	}

	async function saveEdit(e: Event) {
		e.preventDefault();
		if (!detail) return;
		savingEdit = true;
		errorMsg = '';
		okMsg = '';
		try {
			await apiFetch(`/api/locations/${detail.id}`, {
				method: 'PATCH',
				body: JSON.stringify({
					name: editName.trim(),
					address: editAddress.trim(),
					phone: editPhone.trim(),
					unit_number: editUnit.trim(),
					gate_code: editGate.trim(),
					hours: editHours.trim(),
					website: editWebsite.trim(),
					description: editDesc.trim(),
					latitude: editLat,
					longitude: editLon
				})
			});
			okMsg = 'Facility details updated.';
			await loadLocations();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to update location.';
		} finally {
			savingEdit = false;
		}
	}

	async function deleteLocation(id: number, label: string) {
		if (!confirm(`Delete "${label}"? Any boxes assigned here will stay safe and simply become unassigned.`)) {
			return;
		}
		errorMsg = '';
		okMsg = '';
		try {
			await apiFetch(`/api/locations/${id}`, { method: 'DELETE' });
			if (selectedId === id) {
				selectedId = null;
				detail = null;
				editingDetail = false;
			}
			okMsg = `Deleted "${label}".`;
			await loadLocations();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to delete location.';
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

	function mapsHref(loc: StorageLocation): string {
		if (loc.latitude !== null && loc.longitude !== null) {
			return `https://www.google.com/maps/search/?api=1&query=${loc.latitude},${loc.longitude}`;
		}
		return `https://www.google.com/maps/search/?api=1&query=${encodeURIComponent(loc.address || loc.name)}`;
	}

	onMount(loadLocations);
</script>

<h1 style="margin:0 0 .35rem; font-size:1.45rem;">Storage Facilities &amp; Locations</h1>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	Search by facility name using your phone's location to auto-fill address, phone number, hours, and map pin—or add zones like shelves and walls inside a unit.
</p>

{#if errorMsg}<div class="error-banner" style="margin-bottom:.8rem;">{errorMsg}</div>{/if}
{#if okMsg}<div class="ok-banner" style="margin-bottom:.8rem;">{okMsg}</div>{/if}

<div class="grid-2" style="align-items:start;">
	<div style="display:flex; flex-direction:column; gap:.85rem;">
		<div class="card" style="display:flex; flex-direction:column; gap:.75rem;">
			<h2 style="margin:0; font-size:1.08rem;">Add Storage Facility or Zone</h2>

			<form onsubmit={findClosestFacility} class="lookup-box">
				<label class="label" for="fac-search">Find Closest Storage Facility (uses phone GPS)</label>
				<div class="row">
					<input
						id="fac-search"
						class="input"
						style="flex:1;"
						bind:value={searchQuery}
						placeholder="e.g. Public Storage, Extra Space, U-Haul..."
					/>
					<button class="btn btn-primary btn-sm" type="submit" disabled={searching}>
						{searching ? 'Finding...' : 'Find Closest'}
					</button>
				</div>
				{#if gpsStatus}
					<div class="muted" style="font-size:.8rem; margin-top:.35rem;">{gpsStatus}</div>
				{/if}

				{#if searchMapPins.length > 0}
					<div style="margin-top:.65rem;">
						<FacilityMap
							pins={searchMapPins}
							height="220px"
							interactive={true}
							onSelectPin={(id) => {
								const match = placeResults.find((p) => p.place_id === id);
								if (match) applyPlaceMatch(match);
							}}
							onPickPoint={(lat, lon) => {
								newLat = lat;
								newLon = lon;
							}}
						/>
						<div class="muted" style="font-size:.76rem; margin-top:.25rem;">
							Tap any amber pin to pick a match, or tap the map to fine-tune the pin.
						</div>
					</div>
				{/if}

				{#if placeResults.length > 0}
					<div class="results-list">
						{#each placeResults as p (p.place_id)}
							<button
								type="button"
								class="place-row"
								class:picked={pickedPlaceId === p.place_id}
								onclick={() => applyPlaceMatch(p)}
							>
								<div class="row" style="justify-content:space-between; width:100%;">
									<strong>{p.name}</strong>
									{#if p.distance_miles !== null}
										<span class="badge badge-teal">{p.distance_miles} mi</span>
									{/if}
								</div>
								<div class="muted" style="font-size:.82rem; text-align:left;">{p.address}</div>
								{#if p.phone}
									<div class="muted" style="font-size:.8rem; text-align:left;">{p.phone}</div>
								{/if}
							</button>
						{/each}
					</div>
				{/if}
			</form>

			<form onsubmit={createLocation} style="display:flex; flex-direction:column; gap:.6rem;">
				<div>
					<label class="label" for="loc-name">Facility or Zone Name</label>
					<input id="loc-name" class="input" bind:value={newName} placeholder="Public Storage — Kirkland, or Back Left Wall" required />
				</div>
				<div>
					<label class="label" for="loc-parent">Inside Another Location (optional)</label>
					<select id="loc-parent" class="select" bind:value={newParentId}>
						<option value="">Top-level facility / site</option>
						{#each locations as loc (loc.id)}
							<option value={String(loc.id)}>Inside: {loc.path}</option>
						{/each}
					</select>
				</div>
				<div>
					<label class="label" for="loc-addr">Address</label>
					<input id="loc-addr" class="input" bind:value={newAddress} placeholder="Street, City, State ZIP" />
				</div>
				<div class="grid-2">
					<div>
						<label class="label" for="loc-phone">Phone Number</label>
						<input id="loc-phone" class="input" type="tel" bind:value={newPhone} placeholder="(555) 123-4567" />
					</div>
					<div>
						<label class="label" for="loc-unit">Unit #</label>
						<input id="loc-unit" class="input" bind:value={newUnit} placeholder="Unit 214" />
					</div>
					<div>
						<label class="label" for="loc-gate">Gate / Access Code</label>
						<input id="loc-gate" class="input" bind:value={newGate} placeholder="#1234*" />
					</div>
					<div>
						<label class="label" for="loc-hours">Hours</label>
						<input id="loc-hours" class="input" bind:value={newHours} placeholder="Daily 6am–9pm" />
					</div>
				</div>
				<div>
					<label class="label" for="loc-web">Website</label>
					<input id="loc-web" class="input" type="url" bind:value={newWebsite} placeholder="https://..." />
				</div>
				<div>
					<label class="label" for="loc-desc">Notes</label>
					<input id="loc-desc" class="input" bind:value={newDesc} placeholder="Climate controlled, 2nd floor near elevator..." />
				</div>
				<button class="btn btn-primary" type="submit" disabled={creating}>
					{creating ? 'Saving...' : '+ Save Location'}
				</button>
			</form>
		</div>

		<div class="card">
			<h2 style="margin:0 0 .65rem; font-size:1.05rem;">All Locations ({locations.length})</h2>
			{#if locations.length === 0}
				<p class="muted" style="margin:0;">Add your first storage facility or zone above.</p>
			{:else}
				<div style="display:flex; flex-direction:column; gap:.4rem;">
					{#each locations as loc (loc.id)}
						<button
							type="button"
							class="loc-btn"
							class:selected={selectedId === loc.id}
							onclick={() => selectLocation(loc.id)}
						>
							<div style="text-align:left;">
								<div style="font-weight:700;">{loc.path}</div>
								{#if loc.unit_number || loc.address}
									<div class="muted" style="font-size:.78rem;">
										{loc.unit_number}{loc.unit_number && loc.address ? ' · ' : ''}{loc.address}
									</div>
								{/if}
							</div>
							<span class="badge">{loc.box_count} boxes</span>
						</button>
					{/each}
				</div>
			{/if}
		</div>
	</div>

	<div class="card">
		{#if !detail}
			<p class="muted" style="margin:0;">Select a location to view its map, details, boxes, and overview photos.</p>
		{:else}
			<div class="row" style="margin-bottom:.75rem;">
				<div>
					<h2 style="margin:0; font-size:1.2rem;">{detail.path}</h2>
					{#if detail.unit_number}
						<span class="badge badge-amber" style="margin-top:.25rem;">{detail.unit_number}</span>
					{/if}
				</div>
				<div class="spacer"></div>
				<button class="btn btn-sm" type="button" onclick={() => (editingDetail = !editingDetail)}>
					{editingDetail ? 'Cancel' : 'Edit Details'}
				</button>
				<button class="btn btn-amber btn-sm" type="button" onclick={() => (snapOpen = true)}>
					+ Wall Photo
				</button>
				<button
					class="btn btn-danger btn-sm"
					type="button"
					onclick={() => detail && deleteLocation(detail.id, detail.path)}
				>
					Delete
				</button>
			</div>

			{#if editingDetail}
				<form onsubmit={saveEdit} class="lookup-box" style="display:flex; flex-direction:column; gap:.55rem; margin-bottom:1rem;">
					<input class="input" bind:value={editName} placeholder="Name" required />
					<input class="input" bind:value={editAddress} placeholder="Address" />
					<div class="grid-2">
						<input class="input" bind:value={editPhone} placeholder="Phone" />
						<input class="input" bind:value={editUnit} placeholder="Unit #" />
						<input class="input" bind:value={editGate} placeholder="Gate code" />
						<input class="input" bind:value={editHours} placeholder="Hours" />
					</div>
					<input class="input" bind:value={editWebsite} placeholder="Website" />
					<input class="input" bind:value={editDesc} placeholder="Notes" />
					<button class="btn btn-primary btn-sm" type="submit" disabled={savingEdit}>
						{savingEdit ? 'Saving...' : 'Save Facility Details'}
					</button>
				</form>
			{:else if detail.address || detail.phone || detail.gate_code || detail.hours || detail.website || detail.description || detailMapPins.length > 0}
				<div class="facility-info">
					{#if detailMapPins.length > 0}
						<div style="margin-bottom:.65rem;">
							<FacilityMap pins={detailMapPins} height="190px" />
						</div>
					{/if}
					{#if detail.address}
						<div><strong>Address:</strong> {detail.address}</div>
					{/if}
					{#if detail.phone}
						<div><strong>Phone:</strong> <a href="tel:{detail.phone}" style="color:var(--accent); font-weight:700;">{detail.phone}</a></div>
					{/if}
					{#if detail.gate_code}
						<div><strong>Gate Code:</strong> <code>{detail.gate_code}</code></div>
					{/if}
					{#if detail.hours}
						<div><strong>Hours:</strong> {detail.hours}</div>
					{/if}
					{#if detail.description}
						<div class="muted">{detail.description}</div>
					{/if}
					<div class="row" style="margin-top:.55rem;">
						{#if detail.address || detail.latitude !== null}
							<a class="btn btn-sm btn-primary" href={mapsHref(detail)} target="_blank" rel="noopener noreferrer">
								Open in Maps
							</a>
						{/if}
						{#if detail.phone}
							<a class="btn btn-sm" href="tel:{detail.phone}">Call Facility</a>
						{/if}
						{#if detail.website}
							<a class="btn btn-sm" href={detail.website} target="_blank" rel="noopener noreferrer">Website</a>
						{/if}
					</div>
				</div>
			{/if}

			<h3 style="margin:.75rem 0 .45rem; font-size:.95rem;">Boxes Here ({detail.boxes.length})</h3>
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
				<p class="muted" style="font-size:.88rem;">Snap a wide photo of this wall/stack so Gemini &amp; Antigravity can spot box numbers.</p>
			{:else}
				<div style="display:flex; flex-direction:column; gap:.85rem;">
					{#each detail.media as m (m.id)}
						<div style="border:var(--card-border); border-radius:10px; padding:.65rem; background:var(--surface-bg); backdrop-filter:blur(var(--surface-blur)); -webkit-backdrop-filter:blur(var(--surface-blur));">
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
	.lookup-box {
		background: var(--surface-bg);
		border: var(--card-border);
		border-radius: 10px;
		padding: 0.75rem;
		backdrop-filter: blur(var(--surface-blur));
		-webkit-backdrop-filter: blur(var(--surface-blur));
	}
	.results-list {
		display: flex;
		flex-direction: column;
		gap: 0.4rem;
		margin-top: 0.65rem;
		max-height: 220px;
		overflow-y: auto;
	}
	.place-row {
		display: flex;
		flex-direction: column;
		gap: 0.15rem;
		padding: 0.55rem 0.65rem;
		border: var(--card-border);
		border-radius: 8px;
		background: var(--surface-bg);
		color: var(--text);
		cursor: pointer;
	}
	.place-row.picked {
		border-color: var(--accent);
		background: var(--accent-soft);
	}
	.facility-info {
		background: var(--surface-bg);
		border: var(--card-border);
		border-radius: 10px;
		padding: 0.75rem;
		display: flex;
		flex-direction: column;
		gap: 0.3rem;
		font-size: 0.9rem;
		margin-bottom: 0.85rem;
		backdrop-filter: blur(var(--surface-blur));
		-webkit-backdrop-filter: blur(var(--surface-blur));
	}
	.loc-btn {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
		padding: 0.6rem 0.75rem;
		border: var(--card-border);
		border-radius: 10px;
		background: var(--surface-bg);
		color: var(--text);
		backdrop-filter: blur(var(--surface-blur));
		-webkit-backdrop-filter: blur(var(--surface-blur));
		cursor: pointer;
	}
	.loc-btn.selected {
		border-color: var(--accent);
		background: var(--accent-soft);
	}
</style>
