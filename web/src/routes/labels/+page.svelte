<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/stores';
	import { apiFetch, type BoxSummary } from '$lib/api';
	import { boxShareUrl } from '$lib/qr';
	import QrSvg from '$lib/components/QrSvg.svelte';

	interface AveryTemplate {
		id: string;
		name: string;
		subtitle: string;
		pageWIn: number;
		pageHIn: number;
		cols: number;
		rows: number;
		labelWIn: number;
		labelHIn: number;
		marginTopIn: number;
		marginLeftIn: number;
		gapXIn: number;
		gapYIn: number;
		/** Base number font size in pt for 1-2 digit box numbers (scales proportionally with sticker size!). */
		numberPt: number;
		qrPx: number;
		layout: 'side' | 'stacked';
		showTitle: boolean;
		showBadges: boolean;
		padIn: number;
	}

	const TEMPLATES: AveryTemplate[] = [
		{
			id: 'avery-5165',
			name: 'Avery 5165 / 8165 — Full Sheet (8.5" × 11")',
			subtitle: '1 per sheet · Maximum distance visibility across a storage unit',
			pageWIn: 8.5,
			pageHIn: 11,
			cols: 1,
			rows: 1,
			labelWIn: 8.0,
			labelHIn: 10.5,
			marginTopIn: 0.25,
			marginLeftIn: 0.25,
			gapXIn: 0,
			gapYIn: 0,
			numberPt: 230,
			qrPx: 210,
			layout: 'stacked',
			showTitle: true,
			showBadges: true,
			padIn: 0.35
		},
		{
			id: 'avery-5126',
			name: 'Avery 5126 / 8126 — Half Sheet (8.5" × 5.5")',
			subtitle: '2 per sheet · Huge shipping / moving box sign',
			pageWIn: 8.5,
			pageHIn: 11,
			cols: 1,
			rows: 2,
			labelWIn: 8.0,
			labelHIn: 5.1,
			marginTopIn: 0.25,
			marginLeftIn: 0.25,
			gapXIn: 0,
			gapYIn: 0.3,
			numberPt: 165,
			qrPx: 160,
			layout: 'side',
			showTitle: true,
			showBadges: true,
			padIn: 0.28
		},
		{
			id: 'thermal-4x6',
			name: 'Thermal 4" × 6" Shipping Label (Landscape)',
			subtitle: '1 per label · Rollo / Dymo / Zebra 4×6 rolls',
			pageWIn: 6.0,
			pageHIn: 4.0,
			cols: 1,
			rows: 1,
			labelWIn: 5.7,
			labelHIn: 3.7,
			marginTopIn: 0.15,
			marginLeftIn: 0.15,
			gapXIn: 0,
			gapYIn: 0,
			numberPt: 138,
			qrPx: 132,
			layout: 'side',
			showTitle: true,
			showBadges: true,
			padIn: 0.2
		},
		{
			id: 'avery-5168',
			name: 'Avery 5168 / 8168 — Large Shipping (3.5" × 5")',
			subtitle: '4 per sheet (2 × 2) · Tall bold box label',
			pageWIn: 8.5,
			pageHIn: 11,
			cols: 2,
			rows: 2,
			labelWIn: 3.5,
			labelHIn: 5.0,
			marginTopIn: 0.5,
			marginLeftIn: 0.5,
			gapXIn: 0.5,
			gapYIn: 0,
			numberPt: 128,
			qrPx: 122,
			layout: 'stacked',
			showTitle: true,
			showBadges: true,
			padIn: 0.18
		},
		{
			id: 'avery-5164',
			name: 'Avery 5164 / 8164 — Shipping (4" × 3.33")',
			subtitle: '6 per sheet (2 × 3) · Popular moving box sticker',
			pageWIn: 8.5,
			pageHIn: 11,
			cols: 2,
			rows: 3,
			labelWIn: 4.0,
			labelHIn: 3.333,
			marginTopIn: 0.5,
			marginLeftIn: 0.156,
			gapXIn: 0.188,
			gapYIn: 0,
			numberPt: 102,
			qrPx: 104,
			layout: 'side',
			showTitle: true,
			showBadges: true,
			padIn: 0.16
		},
		{
			id: 'avery-5163',
			name: 'Avery 5163 / 8163 — Shipping (4" × 2")',
			subtitle: '10 per sheet (2 × 5) · Wide medium box label',
			pageWIn: 8.5,
			pageHIn: 11,
			cols: 2,
			rows: 5,
			labelWIn: 4.0,
			labelHIn: 2.0,
			marginTopIn: 0.5,
			marginLeftIn: 0.156,
			gapXIn: 0.188,
			gapYIn: 0,
			numberPt: 78,
			qrPx: 84,
			layout: 'side',
			showTitle: false,
			showBadges: true,
			padIn: 0.12
		},
		{
			id: 'avery-22806',
			name: 'Avery 22806 / 22816 — Square (2" × 2")',
			subtitle: '12 per sheet (3 × 4) · Compact square sticker',
			pageWIn: 8.5,
			pageHIn: 11,
			cols: 3,
			rows: 4,
			labelWIn: 2.0,
			labelHIn: 2.0,
			marginTopIn: 0.75,
			marginLeftIn: 0.625,
			gapXIn: 0.625,
			gapYIn: 0.5,
			numberPt: 58,
			qrPx: 66,
			layout: 'stacked',
			showTitle: false,
			showBadges: false,
			padIn: 0.08
		},
		{
			id: 'avery-5160',
			name: 'Avery 5160 / 8160 — Address (2.625" × 1")',
			subtitle: '30 per sheet (3 × 10) · Small tote / bin tag',
			pageWIn: 8.5,
			pageHIn: 11,
			cols: 3,
			rows: 10,
			labelWIn: 2.625,
			labelHIn: 1.0,
			marginTopIn: 0.5,
			marginLeftIn: 0.1875,
			gapXIn: 0.125,
			gapYIn: 0,
			numberPt: 38,
			qrPx: 54,
			layout: 'side',
			showTitle: false,
			showBadges: false,
			padIn: 0.06
		}
	];

	let boxes = $state<BoxSummary[]>([]);
	let templateId = $state('avery-5164');
	let skipSlots = $state(0);
	let showBorders = $state(false);
	let rangeFrom = $state('');
	let rangeTo = $state('');
	let batchCount = $state(6);
	let batchNumbered = $state(true);
	let busy = $state(false);
	let errorMsg = $state('');

	let filterBox = $derived($page.url.searchParams.get('box') || '');
	let origin = $derived(typeof window !== 'undefined' ? window.location.origin : '');
	let tpl = $derived(TEMPLATES.find((t) => t.id === templateId) ?? TEMPLATES[4]);

	async function load() {
		try {
			const res = await apiFetch<{ boxes: BoxSummary[] }>('/api/boxes?include_unassigned=true&limit=300');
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

	let visibleBoxes = $derived.by(() => {
		let list = boxes;
		if (filterBox) {
			return list.filter((b) => String(b.box_number) === filterBox || b.short_code === filterBox);
		}
		const lo = rangeFrom.trim() ? Number(rangeFrom.trim()) : null;
		const hi = rangeTo.trim() ? Number(rangeTo.trim()) : null;
		if (lo !== null || hi !== null) {
			list = list.filter((b) => {
				if (b.box_number === null) return false;
				if (lo !== null && b.box_number < lo) return false;
				if (hi !== null && b.box_number > hi) return false;
				return true;
			});
		}
		return list;
	});

	let pages = $derived.by(() => {
		const perPage = tpl.cols * tpl.rows;
		const slots: (BoxSummary | null)[] = [
			...Array.from({ length: Math.max(0, Math.min(skipSlots, perPage - 1)) }, () => null),
			...visibleBoxes
		];
		const out: (BoxSummary | null)[][] = [];
		for (let i = 0; i < slots.length; i += perPage) {
			out.push(slots.slice(i, i + perPage));
		}
		return out;
	});

	function scaledNumberPt(t: AveryTemplate, text: string): number {
		const len = text.length;
		if (len <= 2) return t.numberPt;
		if (len === 3) return Math.round(t.numberPt * 0.78);
		if (len === 4) return Math.round(t.numberPt * 0.62);
		return Math.round(t.numberPt * 0.45);
	}

	onMount(load);
</script>

<div class="no-print" style="margin-bottom:1.25rem;">
	<div class="row" style="margin-bottom:.75rem;">
		<div>
			<h1 style="margin:0; font-size:1.45rem;">Avery Box Labels &amp; Giant Signs</h1>
			<p class="muted" style="margin:.15rem 0 0; font-size:.9rem;">
				Pick your Avery sheet or thermal size—the box number scales up automatically to fill the sticker. Print at <strong>100% scale / No margins</strong>.
			</p>
		</div>
		<div class="spacer"></div>
		<button class="btn btn-primary" type="button" onclick={() => window.print()}>Print Labels</button>
	</div>

	{#if errorMsg}<div class="error-banner" style="margin-bottom:.75rem;">{errorMsg}</div>{/if}

	<div class="card" style="display:flex; flex-direction:column; gap:.8rem;">
		<div class="grid-2">
			<div>
				<label class="label" for="lbl-tpl">Avery / Label Template</label>
				<select id="lbl-tpl" class="select" bind:value={templateId}>
					{#each TEMPLATES as t (t.id)}
						<option value={t.id}>{t.name}</option>
					{/each}
				</select>
				<div class="muted" style="font-size:.82rem; margin-top:.25rem;">{tpl.subtitle}</div>
			</div>

			<div class="row" style="align-items:flex-end;">
				<div style="flex:1; min-width:80px;">
					<label class="label" for="lbl-from">Box # From</label>
					<input id="lbl-from" class="input" type="number" min="1" bind:value={rangeFrom} placeholder="All" />
				</div>
				<div style="flex:1; min-width:80px;">
					<label class="label" for="lbl-to">Box # To</label>
					<input id="lbl-to" class="input" type="number" min="1" bind:value={rangeTo} placeholder="All" />
				</div>
				<div style="flex:1; min-width:95px;">
					<label class="label" for="lbl-skip">Skip Used Slots</label>
					<input id="lbl-skip" class="input" type="number" min="0" max={tpl.cols * tpl.rows - 1} bind:value={skipSlots} />
				</div>
			</div>
		</div>

		<div class="row">
			<label class="row" style="font-size:.86rem; cursor:pointer;">
				<input type="checkbox" bind:checked={showBorders} /> Print outline borders (helpful on plain paper; off for Avery sheets)
			</label>
			<div class="spacer"></div>
			<input class="input" style="width:72px; padding:.4rem .55rem;" type="number" min="1" max="40" bind:value={batchCount} />
			<label class="row" style="font-size:.85rem; cursor:pointer;">
				<input type="checkbox" bind:checked={batchNumbered} /> Pre-number
			</label>
			<button class="btn btn-amber btn-sm" type="button" disabled={busy} onclick={generateBatch}>
				{busy ? 'Minting...' : '+ Mint New Boxes'}
			</button>
		</div>
	</div>
</div>

{#if visibleBoxes.length === 0}
	<p class="muted no-print">No boxes match this filter. Click <strong>+ Mint New Boxes</strong> to generate a batch of labels.</p>
{:else}
	<div class="sheets-wrap">
		{#each pages as pageSlots, pIdx (pIdx)}
			<section
				class="avery-sheet"
				style="
					width:{tpl.pageWIn}in;
					height:{tpl.pageHIn}in;
					padding-top:{tpl.marginTopIn}in;
					padding-left:{tpl.marginLeftIn}in;
				"
			>
				<div
					class="avery-grid"
					style="
						grid-template-columns: repeat({tpl.cols}, {tpl.labelWIn}in);
						grid-template-rows: repeat({tpl.rows}, {tpl.labelHIn}in);
						column-gap: {tpl.gapXIn}in;
						row-gap: {tpl.gapYIn}in;
					"
				>
					{#each pageSlots as b, idx (b ? b.id : `skip-${pIdx}-${idx}`)}
						{#if b === null}
							<div class="avery-cell empty-slot"></div>
						{:else}
							{@const displayNum = b.box_number !== null ? String(b.box_number) : b.short_code}
							{@const fontPt = scaledNumberPt(tpl, displayNum)}
							<div
								class="avery-cell"
								class:print-border={showBorders}
								class:stacked={tpl.layout === 'stacked'}
								style="padding:{tpl.padIn}in;"
							>
								<div class="num-col">
									<div class="giant-num" style="font-size:{fontPt}pt;">{displayNum}</div>
									{#if tpl.showBadges && (b.category_room || b.is_fragile || b.is_priority)}
										<div class="lbl-badges">
											{#if b.category_room}<span class="lbl-room">{b.category_room}</span>{/if}
											{#if b.is_fragile}<span class="lbl-fragile">FRAGILE</span>{/if}
											{#if b.is_priority}<span class="lbl-priority">OPEN FIRST</span>{/if}
										</div>
									{/if}
									{#if tpl.showTitle && b.title}
										<div class="lbl-title">{b.title}</div>
									{/if}
								</div>

								<div class="qr-col">
									{#if origin}
										<QrSvg value={boxShareUrl(origin, b.box_number, b.short_code)} size={tpl.qrPx} />
									{/if}
									<div class="lbl-code">{b.short_code}</div>
								</div>
							</div>
						{/if}
					{/each}
				</div>
			</section>
		{/each}
	</div>
{/if}

<style>
	.sheets-wrap {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 1.5rem;
		overflow-x: auto;
	}
	.avery-sheet {
		background: #ffffff;
		box-shadow: 0 4px 20px rgba(15, 23, 42, 0.14);
		flex-shrink: 0;
		overflow: hidden;
	}
	.avery-grid {
		display: grid;
	}
	.avery-cell {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.14in;
		border: 1px dashed #cbd5e1;
		border-radius: 6px;
		overflow: hidden;
		background: #ffffff;
	}
	.avery-cell.stacked {
		flex-direction: column;
		justify-content: space-between;
		text-align: center;
	}
	.avery-cell.empty-slot {
		border: 1px dotted #e2e8f0;
		background: #f8fafc;
	}
	.num-col {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		justify-content: center;
	}
	.avery-cell.stacked .num-col {
		align-items: center;
	}
	.giant-num {
		font-family: 'Arial Black', Impact, ui-sans-serif, system-ui, -apple-system, sans-serif;
		font-weight: 900;
		line-height: 0.86;
		letter-spacing: -0.03em;
		color: #000000;
		white-space: nowrap;
	}
	.lbl-badges {
		display: flex;
		gap: 4px;
		flex-wrap: wrap;
		margin-top: 6px;
	}
	.avery-cell.stacked .lbl-badges {
		justify-content: center;
	}
	.lbl-room {
		background: #000000;
		color: #ffffff;
		padding: 2px 7px;
		border-radius: 4px;
		font-weight: 800;
		text-transform: uppercase;
		font-size: 9pt;
	}
	.lbl-fragile {
		border: 2px solid #dc2626;
		color: #dc2626;
		padding: 1px 6px;
		border-radius: 4px;
		font-weight: 900;
		font-size: 9pt;
	}
	.lbl-priority {
		border: 2px solid #d97706;
		color: #92400e;
		padding: 1px 6px;
		border-radius: 4px;
		font-weight: 900;
		font-size: 9pt;
	}
	.lbl-title {
		margin-top: 4px;
		font-size: 10pt;
		font-weight: 700;
		color: #1e293b;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.qr-col {
		flex-shrink: 0;
		display: flex;
		flex-direction: column;
		align-items: center;
	}
	.lbl-code {
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 7.5pt;
		font-weight: 700;
		color: #475569;
		margin-top: 2px;
	}

	@page {
		margin: 0;
	}

	@media print {
		.sheets-wrap {
			gap: 0;
			overflow: visible;
			display: block;
		}
		.avery-sheet {
			box-shadow: none;
			page-break-after: always;
			break-after: page;
		}
		.avery-sheet:last-child {
			page-break-after: auto;
			break-after: auto;
		}
		.avery-cell {
			border: 0;
			border-radius: 0;
		}
		.avery-cell.print-border {
			border: 2px solid #000000;
			border-radius: 8px;
		}
		.avery-cell.empty-slot {
			border: 0;
			background: transparent;
		}
	}
</style>
