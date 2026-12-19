<script lang="ts">
	import { onMount } from 'svelte';
	import { apiFetch, type DispositionItem } from '$lib/api';

	let items = $state<DispositionItem[]>([]);
	let filter = $state('');
	let errorMsg = $state('');

	let name = $state('');
	let disposition = $state<'donated' | 'sold' | 'trashed' | 'loose' | 'with_us'>('donated');
	let colorDetails = $state('');
	let recipient = $state('');
	let notes = $state('');
	let saving = $state(false);

	async function load() {
		try {
			const qs = filter ? `?disposition=${encodeURIComponent(filter)}` : '';
			const res = await apiFetch<{ dispositions: DispositionItem[] }>(`/api/dispositions${qs}`);
			items = res.dispositions;
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load records.';
		}
	}

	async function addRecord(e: Event) {
		e.preventDefault();
		if (!name.trim()) return;
		saving = true;
		errorMsg = '';
		try {
			await apiFetch('/api/dispositions', {
				method: 'POST',
				body: JSON.stringify({
					name: name.trim(),
					disposition,
					color_details: colorDetails.trim(),
					recipient_or_buyer: recipient.trim(),
					notes: notes.trim()
				})
			});
			name = '';
			colorDetails = '';
			recipient = '';
			notes = '';
			await load();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to save.';
		} finally {
			saving = false;
		}
	}

	async function removeRecord(id: number) {
		await apiFetch(`/api/dispositions/${id}`, { method: 'DELETE' });
		await load();
	}

	onMount(load);
</script>

<h1 style="margin:0 0 .35rem; font-size:1.45rem;">Donated, Sold & Non-Box Items</h1>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	Track anything donated, sold, trashed, loose in storage, or kept with you—so neither you nor Gemini hunts through 40 boxes for it later.
</p>

{#if errorMsg}<div class="error-banner" style="margin-bottom:.8rem;">{errorMsg}</div>{/if}

<form class="card" onsubmit={addRecord} style="margin-bottom:1rem;">
	<h2 style="margin:0 0 .7rem; font-size:1.05rem;">Log Item</h2>
	<div class="grid-2">
		<div>
			<label class="label" for="dp-name">Item Name</label>
			<input id="dp-name" class="input" bind:value={name} placeholder="Old toaster, red patio chairs..." required />
		</div>
		<div>
			<label class="label" for="dp-kind">Disposition</label>
			<select id="dp-kind" class="select" bind:value={disposition}>
				<option value="donated">Donated</option>
				<option value="sold">Sold</option>
				<option value="trashed">Trashed / Recycled</option>
				<option value="loose">Loose in Storage (unboxed)</option>
				<option value="with_us">Kept With Us</option>
			</select>
		</div>
		<div>
			<label class="label" for="dp-color">Color / Visual Details</label>
			<input id="dp-color" class="input" bind:value={colorDetails} placeholder="Stainless steel, blue trim..." />
		</div>
		<div>
			<label class="label" for="dp-who">Recipient / Buyer / Charity</label>
			<input id="dp-who" class="input" bind:value={recipient} placeholder="Goodwill, Marketplace..." />
		</div>
	</div>
	<div style="margin-top:.65rem;">
		<label class="label" for="dp-notes">Notes</label>
		<input id="dp-notes" class="input" bind:value={notes} placeholder="Optional notes..." />
	</div>
	<div style="margin-top:.75rem;">
		<button class="btn btn-primary btn-sm" type="submit" disabled={saving}>+ Log Item</button>
	</div>
</form>

<div class="row" style="margin-bottom:.85rem;">
	{#each ['', 'donated', 'sold', 'loose', 'with_us', 'trashed'] as kind (kind)}
		<button
			type="button"
			class="btn btn-sm"
			class:btn-primary={filter === kind}
			onclick={() => {
				filter = kind;
				load();
			}}
		>
			{kind ? kind.replace('_', ' ') : 'All'}
		</button>
	{/each}
</div>

{#if items.length === 0}
	<p class="muted">No items logged yet.</p>
{:else}
	<div class="grid-2">
		{#each items as it (it.id)}
			<div class="card">
				<div class="row">
					<strong>{it.name}</strong>
					<span class="badge badge-amber">{it.disposition.replace('_', ' ')}</span>
					<div class="spacer"></div>
					<button class="btn btn-sm btn-danger" type="button" onclick={() => removeRecord(it.id)}>×</button>
				</div>
				{#if it.color_details}
					<div class="muted" style="font-size:.86rem; margin-top:.25rem;">Details: {it.color_details}</div>
				{/if}
				{#if it.recipient_or_buyer || it.location_path}
					<div class="muted" style="font-size:.86rem; margin-top:.2rem;">
						{it.recipient_or_buyer || it.location_path}
					</div>
				{/if}
				{#if it.notes}
					<p class="muted" style="margin:.35rem 0 0; font-size:.86rem;">{it.notes}</p>
				{/if}
			</div>
		{/each}
	</div>
{/if}
