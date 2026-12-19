<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/stores';
	import { apiFetch, type BoxSummary } from '$lib/api';
	import { boxShareUrl } from '$lib/qr';
	import QrSvg from '$lib/components/QrSvg.svelte';

	let boxes = $state<BoxSummary[]>([]);
	let mode = $state<'signs' | 'stickers'>('signs');
	let batchCount = $state(8);
	let batchNumbered = $state(true);
	let busy = $state(false);
	let errorMsg = $state('');

	let filterBox = $derived($page.url.searchParams.get('box') || '');
	let origin = $derived(typeof window !== 'undefined' ? window.location.origin : '');

	async function load() {
		try {
			const res = await apiFetch<{ boxes: BoxSummary[] }>('/api/boxes?include_unassigned=true&limit=200');
			boxes = res.boxes;
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load boxes.';
		}
	}

	async function generateBatch() {
		busy = true;
		errorMsg = '';
		try {
			await apiFetch('/api/boxes/tags/batch', {
				method: 'POST',
				body: JSON.stringify({ count: batchCount, assign_numbers: batchNumbered })
			});
			await load();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not mint label batch.';
		} finally {
			busy = false;
		}
	}

	let visibleBoxes = $derived(
		filterBox
			? boxes.filter((b) => String(b.box_number) === filterBox || b.short_code === filterBox)
			: boxes
	);

	onMount(load);
</script>

<div class="no-print" style="margin-bottom:1.25rem;">
	<div class="row" style="margin-bottom:.75rem;">
		<div>
			<h1 style="margin:0; font-size:1.45rem;">Printable Giant-Number Signs & QR Stickers</h1>
			<p class="muted" style="margin:.15rem 0 0; font-size:.9rem;">
				Giant numbers stay readable across a storage unit in wide photos; QR codes let your phone jump straight to the box.
			</p>
		</div>
		<div class="spacer"></div>
		<button class="btn btn-primary" type="button" onclick={() => window.print()}>Print Page</button>
	</div>

	{#if errorMsg}<div class="error-banner" style="margin-bottom:.75rem;">{errorMsg}</div>{/if}

	<div class="card row">
		<button class="btn btn-sm" class:btn-primary={mode === 'signs'} type="button" onclick={() => (mode = 'signs')}>
			Giant Box Signs (2/page)
		</button>
		<button class="btn btn-sm" class:btn-primary={mode === 'stickers'} type="button" onclick={() => (mode = 'stickers')}>
			Compact QR Stickers (grid)
		</button>
		<div class="spacer"></div>
		<input class="input" style="width:76px; padding:.4rem .55rem;" type="number" min="1" max="40" bind:value={batchCount} />
		<label class="row" style="font-size:.85rem; cursor:pointer;">
			<input type="checkbox" bind:checked={batchNumbered} /> Pre-assign #s
		</label>
		<button class="btn btn-amber btn-sm" type="button" disabled={busy} onclick={generateBatch}>
			{busy ? 'Minting...' : '+ Mint Batch'}
		</button>
	</div>
</div>

{#if visibleBoxes.length === 0}
	<p class="muted no-print">No boxes or tags yet. Click <strong>+ Mint Batch</strong> to create a sheet of giant-number labels.</p>
{:else if mode === 'signs'}
	<div class="signs-grid">
		{#each visibleBoxes as b (b.id)}
			<div class="sign-card">
				<div class="sign-left">
					<div class="sign-kicker">BOX</div>
					<div class="sign-number">{b.box_number ?? b.short_code}</div>
					<div class="sign-meta">
						{#if b.category_room}<span class="sign-room">{b.category_room}</span>{/if}
						{#if b.is_fragile}<span class="sign-fragile">FRAGILE</span>{/if}
						{#if b.is_priority}<span class="sign-priority">OPEN FIRST</span>{/if}
					</div>
					{#if b.title}<div class="sign-title">{b.title}</div>{/if}
				</div>
				<div class="sign-right">
					{#if origin}
						<QrSvg value={boxShareUrl(origin, b.box_number, b.short_code)} size={132} />
					{/if}
					<div class="sign-code">{b.short_code}</div>
				</div>
			</div>
		{/each}
	</div>
{:else}
	<div class="stickers-grid">
		{#each visibleBoxes as b (b.id)}
			<div class="sticker-card">
				{#if origin}
					<QrSvg value={boxShareUrl(origin, b.box_number, b.short_code)} size={110} />
				{/if}
				<div class="sticker-num">{b.box_number !== null ? `#${b.box_number}` : b.short_code}</div>
				<div class="sticker-sub">{b.category_room || b.short_code}</div>
			</div>
		{/each}
	</div>
{/if}

<style>
	.signs-grid {
		display: flex;
		flex-direction: column;
		gap: 1rem;
	}
	.sign-card {
		background: #ffffff;
		border: 3px solid #0f172a;
		border-radius: 14px;
		padding: 1.25rem 1.5rem;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 1.25rem;
		break-inside: avoid;
	}
	.sign-kicker {
		font-size: 0.95rem;
		font-weight: 800;
		letter-spacing: 0.18em;
		color: #475569;
	}
	.sign-number {
		font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
		font-size: 5.5rem;
		line-height: 0.95;
		font-weight: 900;
		color: #000000;
		letter-spacing: -0.02em;
	}
	.sign-meta {
		display: flex;
		gap: 0.5rem;
		margin-top: 0.5rem;
		flex-wrap: wrap;
	}
	.sign-room {
		background: #0f172a;
		color: #ffffff;
		padding: 0.25rem 0.65rem;
		border-radius: 6px;
		font-weight: 800;
		text-transform: uppercase;
		font-size: 0.9rem;
	}
	.sign-fragile {
		border: 2px solid #dc2626;
		color: #dc2626;
		padding: 0.2rem 0.6rem;
		border-radius: 6px;
		font-weight: 900;
		font-size: 0.9rem;
	}
	.sign-priority {
		background: #fef3c7;
		border: 2px solid #d97706;
		color: #92400e;
		padding: 0.2rem 0.6rem;
		border-radius: 6px;
		font-weight: 900;
		font-size: 0.9rem;
	}
	.sign-title {
		margin-top: 0.45rem;
		font-size: 1.1rem;
		font-weight: 600;
	}
	.sign-right {
		text-align: center;
		flex-shrink: 0;
	}
	.sign-code {
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 0.8rem;
		font-weight: 700;
		margin-top: 0.25rem;
		color: #475569;
	}
	.stickers-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(170px, 1fr));
		gap: 0.75rem;
	}
	.sticker-card {
		background: #ffffff;
		border: 2px solid #0f172a;
		border-radius: 10px;
		padding: 0.75rem;
		display: flex;
		flex-direction: column;
		align-items: center;
		break-inside: avoid;
	}
	.sticker-num {
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 1.65rem;
		font-weight: 900;
		margin-top: 0.35rem;
	}
	.sticker-sub {
		font-size: 0.8rem;
		color: #475569;
		font-weight: 700;
	}
	@media print {
		.sign-card {
			min-height: 4.5in;
		}
	}
</style>
