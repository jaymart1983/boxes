<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import {
		apiFetch,
		formatBoxNumber,
		type BoxSummary,
		type MediaAsset,
		type StorageLocation
	} from '$lib/api';
	import { formatBytes } from '$lib/upload';
	import QuickSnapModal from '$lib/components/QuickSnapModal.svelte';
	import Dialog from '$lib/components/Dialog.svelte';
	import AssignBoxCard from '$lib/components/AssignBoxCard.svelte';

	interface ProgressItem extends MediaAsset {
		box_title?: string;
	}

	interface ProgressResponse {
		ai_enabled: boolean;
		ai_model: string;
		counts: {
			active: number;
			queued: number;
			processing: number;
			needs_box_assignment: number;
			done: number;
			error: number;
			pending: number;
			total: number;
		};
		items: ProgressItem[];
	}

	type FilterTab = 'all' | 'active' | 'needs_box_assignment' | 'done' | 'error' | 'pending';

	let data = $state<ProgressResponse | null>(null);
	let boxes = $state<BoxSummary[]>([]);
	let locations = $state<StorageLocation[]>([]);
	let assignDialogMedia = $state<MediaAsset | null>(null);
	let assignDialogOpen = $state(false);
	let filter = $state<FilterTab>('all');
	let busyId = $state<Record<number, boolean>>({});
	let retryingAll = $state(false);
	let snapOpen = $state(false);
	let statusMsg = $state('');
	let errorMsg = $state('');
	let pollTimer: ReturnType<typeof setInterval> | null = null;

	function syncPolling(activeCount: number) {
		if (pollTimer) {
			clearInterval(pollTimer);
			pollTimer = null;
		}
		const intervalMs = activeCount > 0 ? 2500 : 12000;
		pollTimer = setInterval(() => {
			load(true);
		}, intervalMs);
	}

	async function load(silent = false) {
		try {
			const res = await apiFetch<ProgressResponse>('/api/media/progress?limit=80');
			data = res;
			syncPolling(res.counts.active);
			if (!silent) errorMsg = '';
		} catch (err) {
			if (!silent) {
				errorMsg = err instanceof Error ? err.message : 'Failed to load AI progress.';
			}
		}
	}

	async function retryOne(id: number) {
		busyId = { ...busyId, [id]: true };
		errorMsg = '';
		statusMsg = '';
		try {
			await apiFetch(`/api/media/${id}/analyze`, { method: 'POST' });
			statusMsg = 'Queued for AI evaluation.';
			await load(true);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not queue AI analysis.';
		} finally {
			busyId = { ...busyId, [id]: false };
		}
	}

	async function retryAllPending() {
		retryingAll = true;
		errorMsg = '';
		statusMsg = '';
		try {
			const res = await apiFetch<{ queued_count: number }>('/api/media/analyze-pending', {
				method: 'POST'
			});
			statusMsg =
				res.queued_count > 0
					? `Queued ${res.queued_count} item${res.queued_count > 1 ? 's' : ''} for AI evaluation.`
					: 'Nothing pending or failed to re-run.';
			await load(true);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Could not queue pending items.';
		} finally {
			retryingAll = false;
		}
	}

	async function deleteItem(id: number) {
		if (!confirm('Delete this uploaded photo/video?')) return;
		await apiFetch(`/api/media/${id}`, { method: 'DELETE' });
		await load(true);
	}

	function formatDuration(sec: number | null): string {
		if (!sec || sec <= 0) return '';
		const total = Math.round(sec);
		const m = Math.floor(total / 60);
		const s = total % 60;
		return m > 0 ? `${m}m ${s}s` : `${s}s`;
	}

	function formatTime(iso: string | null): string {
		if (!iso) return '';
		try {
			return new Date(iso).toLocaleString([], {
				month: 'short',
				day: 'numeric',
				hour: 'numeric',
				minute: '2-digit'
			});
		} catch {
			return '';
		}
	}

	async function openAssignDialog(m: MediaAsset) {
		assignDialogMedia = m;
		assignDialogOpen = true;
		try {
			const [bRes, lRes] = await Promise.all([
				apiFetch<{ boxes: BoxSummary[] }>('/api/boxes?limit=300'),
				apiFetch<{ locations: StorageLocation[] }>('/api/locations')
			]);
			boxes = bRes.boxes;
			locations = lRes.locations;
		} catch {
			// ignore
		}
	}

	let filteredItems = $derived.by(() => {
		const list = data?.items ?? [];
		if (filter === 'all') return list;
		if (filter === 'active') {
			return list.filter((m) => m.ai_status === 'queued' || m.ai_status === 'processing');
		}
		if (filter === 'needs_box_assignment') {
			return list.filter((m) => m.ai_status === 'needs_box_assignment');
		}
		if (filter === 'done') return list.filter((m) => m.ai_status === 'done');
		if (filter === 'error') return list.filter((m) => m.ai_status === 'error');
		return list.filter((m) => !m.ai_status || m.ai_status === 'none');
	});

	let needsRetryCount = $derived((data?.counts.error ?? 0) + (data?.counts.pending ?? 0));

	onMount(() => {
		load();
	});

	onDestroy(() => {
		if (pollTimer) {
			clearInterval(pollTimer);
			pollTimer = null;
		}
	});
</script>

<div class="row" style="margin-bottom:.35rem;">
	<h1 style="margin:0; font-size:1.45rem;">AI Evaluation Progress</h1>
	{#if data?.ai_enabled && data.ai_model}
		<span class="badge badge-teal">{data.ai_model}</span>
	{/if}
	<div class="spacer"></div>
	{#if data?.ai_enabled && needsRetryCount > 0}
		<button class="btn btn-primary btn-sm" type="button" disabled={retryingAll} onclick={retryAllPending}>
			{retryingAll ? 'Queueing...' : `Evaluate / Retry All (${needsRetryCount})`}
		</button>
	{/if}
	<button class="btn btn-amber btn-sm" type="button" onclick={() => (snapOpen = true)}>
		+ Capture / Audio
	</button>
</div>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	Live status of uploaded photos, videos, and audio clips being analyzed, transcribed, and cataloged into boxes.
</p>

{#if errorMsg}<div class="error-banner" style="margin-bottom:.8rem;">{errorMsg}</div>{/if}
{#if statusMsg}<div class="ok-banner" style="margin-bottom:.8rem;">{statusMsg}</div>{/if}

{#if data && !data.ai_enabled}
	<div class="error-banner" style="margin-bottom:1rem;">
		Server-side AI evaluation is not enabled yet (configure <code>AI_PROVIDER=agy</code> with <code>AI_BRIDGE_URL</code>/<code>AI_BRIDGE_TOKEN</code>, or set <code>GEMINI_API_KEY</code> in your environment).
	</div>
{/if}

{#if data}
	<div class="stat-grid" style="margin-bottom:1rem;">
		<div class="card stat-card">
			<div class="stat-val" style="color:var(--amber);">{data.counts.active}</div>
			<div class="muted stat-lbl">Evaluating Now</div>
		</div>
		<div class="card stat-card">
			<div class="stat-val" style="color:var(--warn);">{data.counts.needs_box_assignment ?? 0}</div>
			<div class="muted stat-lbl">Needs Box</div>
		</div>
		<div class="card stat-card">
			<div class="stat-val" style="color:var(--accent);">{data.counts.done}</div>
			<div class="muted stat-lbl">Cataloged</div>
		</div>
		<div class="card stat-card">
			<div class="stat-val" style="color:var(--danger);">{data.counts.error}</div>
			<div class="muted stat-lbl">Errors</div>
		</div>
	</div>

	<div class="row" style="margin-bottom:1rem; gap:.45rem;">
		<button class="btn btn-sm" class:btn-primary={filter === 'all'} type="button" onclick={() => (filter = 'all')}>
			All ({data.counts.total})
		</button>
		<button class="btn btn-sm" class:btn-primary={filter === 'active'} type="button" onclick={() => (filter = 'active')}>
			Evaluating ({data.counts.active})
		</button>
		<button
			class="btn btn-sm"
			class:btn-primary={filter === 'needs_box_assignment'}
			type="button"
			onclick={() => (filter = 'needs_box_assignment')}
		>
			Needs Box ({data.counts.needs_box_assignment ?? 0})
		</button>
		<button class="btn btn-sm" class:btn-primary={filter === 'done'} type="button" onclick={() => (filter = 'done')}>
			Cataloged ({data.counts.done})
		</button>
		<button class="btn btn-sm" class:btn-primary={filter === 'error'} type="button" onclick={() => (filter = 'error')}>
			Errors ({data.counts.error})
		</button>
		<button class="btn btn-sm" class:btn-primary={filter === 'pending'} type="button" onclick={() => (filter = 'pending')}>
			Not Evaluated ({data.counts.pending})
		</button>
	</div>

	{#if filteredItems.length === 0}
		<div class="card" style="text-align:center; padding:2rem 1rem;">
			<p class="muted" style="margin:0;">
				{filter === 'all'
					? 'No uploaded photos or videos yet. Tap + Snap / Video to upload a walkthrough.'
					: 'No items in this category.'}
			</p>
		</div>
	{:else}
		<div class="stack">
			{#each filteredItems as m (m.id)}
				<div class="card job-card">
					<div class="job-top">
						{#if m.thumb_url}
							<img src={m.thumb_url} alt={m.caption || 'Media'} class="job-thumb" />
						{:else}
							<div class="job-thumb job-placeholder">{m.media_kind}</div>
						{/if}

						<div class="job-main">
							<div class="row" style="gap:.4rem;">
								{#if m.ai_status === 'processing'}
									<span class="badge badge-amber">AI Evaluating...</span>
								{:else if m.ai_status === 'queued'}
									<span class="badge badge-amber">Queued</span>
								{:else if m.ai_status === 'needs_box_assignment'}
									<span class="badge badge-amber">Needs Box</span>
								{:else if m.ai_status === 'done'}
									<span class="badge badge-teal">Cataloged</span>
								{:else if m.ai_status === 'error'}
									<span class="badge badge-danger">Failed</span>
								{:else}
									<span class="badge">Not Evaluated</span>
								{/if}

								<span class="badge">{m.media_kind}</span>
								{#if m.byte_size > 0}
									<span class="muted" style="font-size:.82rem;">{formatBytes(m.byte_size)}</span>
								{/if}
								{#if m.duration_sec}
									<span class="muted" style="font-size:.82rem;">· {formatDuration(m.duration_sec)}</span>
								{/if}
								{#if m.created_at}
									<span class="muted" style="font-size:.8rem;">· {formatTime(m.created_at)}</span>
								{/if}
							</div>

							{#if m.ai_status === 'queued' || m.ai_status === 'processing'}
								<div class="live-stage">
									<div class="stage-label">
										{m.ai_summary || (m.ai_status === 'processing' ? 'AI is analyzing media...' : 'Waiting in queue...')}
									</div>
									<div class="indeterminate-track">
										<div class="indeterminate-bar"></div>
									</div>
								</div>
							{:else if m.ai_status === 'needs_box_assignment'}
								<p class="stage-label" style="margin:.4rem 0 0;">
									{m.ai_summary || 'Extracted items ready — choose an existing box or create a new box.'}
								</p>
							{:else if m.ai_status === 'done'}
								<p class="stage-done">{m.ai_summary || 'Evaluation complete.'}</p>
							{:else if m.ai_status === 'error'}
								<p class="stage-err">{m.ai_error || 'AI evaluation failed.'}</p>
							{/if}

							{#if m.media_kind === 'audio' && m.file_url}
								<audio controls src={m.file_url} style="width:100%; margin-top:.45rem;"></audio>
							{/if}

							{#if m.caption}
								<p style="margin:.3rem 0 0; font-weight:600; font-size:.92rem;">{m.caption}</p>
							{/if}

							{#if m.transcript}
								<p class="muted" style="margin:.35rem 0 0; font-size:.84rem;">
									<strong>Transcript:</strong> {m.transcript}
								</p>
							{/if}

							{#if m.visual_notes}
								<p class="muted" style="margin:.3rem 0 0; font-size:.84rem;">
									<strong>Visual notes:</strong> {m.visual_notes}
								</p>
							{/if}

							<div class="row" style="margin-top:.6rem; gap:.45rem;">
								{#if m.ai_status === 'needs_box_assignment'}
									<button class="btn btn-amber btn-sm" type="button" onclick={() => openAssignDialog(m)}>
										Assign Box →
									</button>
								{:else if m.box_number || m.box_short_code}
									<a class="btn btn-primary btn-sm" href="/b/{m.box_number ?? m.box_short_code}">
										Open {formatBoxNumber(m.box_number ?? null, m.box_short_code ?? '')}
										{#if m.box_title}· {m.box_title}{/if} →
									</a>
								{:else if m.scope === 'disposition'}
									<a class="btn btn-primary btn-sm" href="/dispositions">View Donated / Sold →</a>
								{:else if m.scope === 'location'}
									<a class="btn btn-primary btn-sm" href="/locations">View Location →</a>
								{:else if m.scope === 'inbox'}
									<a class="btn btn-sm" href="/inbox">Open in Inbox →</a>
								{/if}

								{#if data.ai_enabled}
									<button
										class="btn btn-sm"
										type="button"
										disabled={busyId[m.id] || m.ai_status === 'queued' || m.ai_status === 'processing'}
										onclick={() => retryOne(m.id)}
									>
										{m.ai_status === 'error'
											? 'Retry AI'
											: m.ai_status === 'done'
												? 'Re-analyze'
												: 'Analyze Now'}
									</button>
								{/if}

								<button class="btn btn-sm btn-danger" type="button" onclick={() => deleteItem(m.id)}>
									Delete
								</button>
							</div>
						</div>
					</div>
				</div>
			{/each}
		</div>
	{/if}
{:else}
	<p class="muted">Loading progress...</p>
{/if}

<QuickSnapModal bind:open={snapOpen} onUploaded={() => load(true)} />

<Dialog bind:open={assignDialogOpen} title="Assign Box for AI Import">
	{#if assignDialogMedia}
		<AssignBoxCard
			media={assignDialogMedia}
			{boxes}
			{locations}
			onAssigned={(res) => {
				assignDialogOpen = false;
				assignDialogMedia = null;
				statusMsg = `Assigned to Box ${formatBoxNumber(
					res.box.box_number,
					res.box.short_code
				)}.`;
				load(true);
			}}
			onDismissed={() => {
				assignDialogOpen = false;
				assignDialogMedia = null;
				load(true);
			}}
		/>
	{/if}
</Dialog>

<style>
	.stat-grid {
		display: grid;
		grid-template-columns: repeat(4, minmax(0, 1fr));
		gap: 0.7rem;
	}
	@media (max-width: 640px) {
		.stat-grid {
			grid-template-columns: repeat(2, minmax(0, 1fr));
		}
	}
	.stat-card {
		text-align: center;
		padding: 0.85rem 0.6rem;
	}
	.stat-val {
		font-size: 1.55rem;
		font-weight: 800;
		line-height: 1.1;
	}
	.stat-lbl {
		font-size: 0.8rem;
		margin-top: 0.25rem;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: 0.8rem;
	}
	.job-top {
		display: flex;
		gap: 0.9rem;
		align-items: flex-start;
	}
	@media (max-width: 560px) {
		.job-top {
			flex-direction: column;
		}
	}
	.job-thumb {
		width: 112px;
		height: 84px;
		object-fit: cover;
		border-radius: 8px;
		flex-shrink: 0;
		background: #0f172a;
	}
	.job-placeholder {
		display: grid;
		place-items: center;
		color: #cbd5e1;
		font-size: 0.82rem;
		text-transform: uppercase;
		font-weight: 700;
	}
	.job-main {
		flex: 1;
		min-width: 0;
	}
	.live-stage {
		margin-top: 0.45rem;
	}
	.stage-label {
		font-size: 0.88rem;
		font-weight: 600;
		color: var(--amber);
		margin-bottom: 0.35rem;
	}
	.stage-done {
		margin: 0.4rem 0 0;
		font-size: 0.9rem;
		font-weight: 600;
		color: var(--teal);
	}
	.stage-err {
		margin: 0.4rem 0 0;
		font-size: 0.86rem;
		color: #b91c1c;
		font-weight: 600;
	}
	.indeterminate-track {
		position: relative;
		height: 7px;
		border-radius: 999px;
		background: var(--border);
		overflow: hidden;
	}
	.indeterminate-bar {
		position: absolute;
		top: 0;
		bottom: 0;
		width: 38%;
		border-radius: 999px;
		background: var(--amber);
		animation: slide-progress 1.4s ease-in-out infinite;
	}
	@keyframes slide-progress {
		0% {
			left: -40%;
		}
		100% {
			left: 100%;
		}
	}
</style>
