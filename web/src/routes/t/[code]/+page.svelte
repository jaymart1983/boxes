<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/stores';
	import { goto } from '$app/navigation';
	import { apiFetch, type BoxDetail } from '$lib/api';

	let code = $derived(($page.params.code ?? '').toUpperCase());
	let loading = $state(true);
	let tagBox = $state<BoxDetail | null>(null);
	let notFound = $state(false);
	let errorMsg = $state('');

	let claimNumber = $state('');
	let claimTitle = $state('');
	let claimRoom = $state('');
	let saving = $state(false);

	onMount(async () => {
		try {
			const res = await apiFetch<BoxDetail>(`/api/boxes/${encodeURIComponent(code)}`);
			if (res.box_number !== null && res.status !== 'unassigned') {
				goto(`/b/${res.box_number}`, { replaceState: true });
				return;
			}
			tagBox = res;
		} catch {
			notFound = true;
		} finally {
			loading = false;
		}
	});

	async function claimTag(e: Event) {
		e.preventDefault();
		saving = true;
		errorMsg = '';
		try {
			const payload: Record<string, unknown> = {
				title: claimTitle.trim(),
				category_room: claimRoom.trim(),
				status: 'packing'
			};
			if (claimNumber.trim()) payload.box_number = Number(claimNumber.trim());

			if (tagBox) {
				const updated = await apiFetch<BoxDetail>(`/api/boxes/${encodeURIComponent(code)}`, {
					method: 'PATCH',
					body: JSON.stringify(payload)
				});
				goto(`/b/${updated.box_number ?? updated.short_code}`, { replaceState: true });
			} else {
				const created = await apiFetch<BoxDetail>('/api/boxes', {
					method: 'POST',
					body: JSON.stringify({ ...payload, short_code: code })
				});
				goto(`/b/${created.box_number ?? created.short_code}`, { replaceState: true });
			}
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to claim tag.';
		} finally {
			saving = false;
		}
	}
</script>

{#if loading}
	<p class="muted">Resolving tag {code}...</p>
{:else}
	<div class="card" style="max-width:440px; margin:1.5rem auto;">
		<span class="badge badge-amber">Tag {code}</span>
		<h1 style="margin:.5rem 0 .25rem; font-size:1.35rem;">
			{notFound ? 'Register New Tag Sticker' : 'Claim Pre-Printed Sticker'}
		</h1>
		<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
			Assign this QR / NFC sticker to a box number to start packing.
		</p>

		{#if errorMsg}<div class="error-banner" style="margin-bottom:.75rem;">{errorMsg}</div>{/if}

		<form onsubmit={claimTag} style="display:flex; flex-direction:column; gap:.75rem;">
			<div>
				<label class="label" for="cl-num">Box Number (leave blank for next sequential #)</label>
				<input id="cl-num" class="input" type="number" min="1" bind:value={claimNumber} placeholder="e.g. 42" />
			</div>
			<div>
				<label class="label" for="cl-room">Room / Category</label>
				<input id="cl-room" class="input" bind:value={claimRoom} placeholder="Kitchen, Bedroom..." />
			</div>
			<div>
				<label class="label" for="cl-title">Title</label>
				<input id="cl-title" class="input" bind:value={claimTitle} placeholder="Dishes & glassware" />
			</div>
			<button class="btn btn-primary" type="submit" disabled={saving}>
				{saving ? 'Claiming...' : 'Claim & Open Box'}
			</button>
		</form>
	</div>
{/if}
