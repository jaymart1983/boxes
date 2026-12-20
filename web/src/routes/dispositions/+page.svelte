<script lang="ts">
	import { onMount } from 'svelte';
	import { apiFetch, type DispositionItem } from '$lib/api';
	import { formatBytes, uploadMediaFile } from '$lib/upload';

	type Kind = 'donated' | 'sold' | 'trashed' | 'loose';

	let items = $state<DispositionItem[]>([]);
	let filter = $state('');
	let rollKind = $state<Kind>('donated');
	let uploading = $state(false);
	let uploadStatus = $state('');
	let errorMsg = $state('');

	async function load() {
		try {
			const qs = filter ? `?disposition=${encodeURIComponent(filter)}` : '';
			const res = await apiFetch<{ dispositions: DispositionItem[] }>(`/api/dispositions${qs}`);
			items = res.dispositions;
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load donated/sold photos.';
		}
	}

	async function uploadFiles(fileList: FileList | null, kind: Kind) {
		if (!fileList || fileList.length === 0) return;
		uploading = true;
		errorMsg = '';
		uploadStatus = `Uploading ${fileList.length} ${kind} file${fileList.length > 1 ? 's' : ''}...`;
		try {
			for (let i = 0; i < fileList.length; i++) {
				await uploadMediaFile({
					file: fileList[i],
					scope: 'disposition',
					disposition: kind,
					autoAnalyze: true,
					onProgress: (p) => {
						if (p.phase === 'processing') {
							uploadStatus = `Processing ${kind} video on server...`;
						} else if (p.totalChunks && p.totalChunks > 1) {
							uploadStatus = `Uploading ${formatBytes(p.loaded)} / ${formatBytes(p.total)} (${p.percent}% · chunk ${p.chunkIndex}/${p.totalChunks})`;
						}
					}
				});
			}
			uploadStatus = `Saved ${fileList.length} ${kind} file${fileList.length > 1 ? 's' : ''}.`;
			await load();
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Upload failed.';
			uploadStatus = '';
		} finally {
			uploading = false;
		}
	}

	async function removeRecord(id: number) {
		await apiFetch(`/api/dispositions/${id}`, { method: 'DELETE' });
		await load();
	}

	function formatDate(iso: string): string {
		try {
			return new Date(iso).toLocaleDateString();
		} catch {
			return '';
		}
	}

	onMount(load);
</script>

<h1 style="margin:0 0 .35rem; font-size:1.45rem;">Donated &amp; Sold Photos</h1>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	Just snap a photo of what you're donating or selling—no typing needed. Gemini and Antigravity can scan these photos later so you never dig through boxes for something you already let go.
</p>

{#if errorMsg}<div class="error-banner" style="margin-bottom:.8rem;">{errorMsg}</div>{/if}
{#if uploadStatus}<div class="ok-banner" style="margin-bottom:.8rem;">{uploadStatus}</div>{/if}

<div class="card" style="margin-bottom:1rem;">
	<div class="snap-grid">
		<label class="snap-btn snap-donated" class:disabled={uploading}>
			<span class="snap-title">Snap Donated</span>
			<span class="snap-sub">Opens camera · saves instantly</span>
			<input
				type="file"
				accept="image/*,video/*"
				capture="environment"
				disabled={uploading}
				style="display:none;"
				onchange={(e) => {
					const el = e.currentTarget as HTMLInputElement;
					uploadFiles(el.files, 'donated');
					el.value = '';
				}}
			/>
		</label>

		<label class="snap-btn snap-sold" class:disabled={uploading}>
			<span class="snap-title">Snap Sold</span>
			<span class="snap-sub">Opens camera · saves instantly</span>
			<input
				type="file"
				accept="image/*,video/*"
				capture="environment"
				disabled={uploading}
				style="display:none;"
				onchange={(e) => {
					const el = e.currentTarget as HTMLInputElement;
					uploadFiles(el.files, 'sold');
					el.value = '';
				}}
			/>
		</label>
	</div>

	<div class="row" style="margin-top:.8rem; padding-top:.75rem; border-top:1px solid var(--border);">
		<span class="muted" style="font-size:.86rem; font-weight:600;">Or pick from Camera Roll:</span>
		<select class="select" style="width:auto; padding:.4rem .65rem;" bind:value={rollKind}>
			<option value="donated">Donated</option>
			<option value="sold">Sold</option>
			<option value="loose">Loose in Storage</option>
			<option value="trashed">Trashed</option>
		</select>
		<label class="btn btn-sm" style="cursor:pointer;">
			Choose Photos / Videos
			<input
				type="file"
				accept="image/*,video/*"
				multiple
				disabled={uploading}
				style="display:none;"
				onchange={(e) => {
					const el = e.currentTarget as HTMLInputElement;
					uploadFiles(el.files, rollKind);
					el.value = '';
				}}
			/>
		</label>
	</div>
</div>

<div class="row" style="margin-bottom:.85rem;">
	{#each ['', 'donated', 'sold', 'loose', 'trashed'] as kind (kind)}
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
	<div class="card" style="text-align:center; padding:2rem 1rem;">
		<p class="muted" style="margin:0;">
			No donated or sold photos yet. Tap <strong>Snap Donated</strong> or <strong>Snap Sold</strong> above.
		</p>
	</div>
{:else}
	<div class="grid-3">
		{#each items as it (it.id)}
			{@const primaryMedia = it.media && it.media.length > 0 ? it.media[0] : null}
			<div class="card photo-card">
				{#if primaryMedia?.media_kind === 'video' && primaryMedia.file_url}
					<!-- svelte-ignore a11y_media_has_caption -->
					<video controls playsinline poster={primaryMedia.thumb_url ?? undefined} src={primaryMedia.file_url} class="card-media"></video>
				{:else if primaryMedia?.medium_url || primaryMedia?.file_url || it.thumb_url}
					<a href={primaryMedia?.file_url || primaryMedia?.medium_url || it.thumb_url || '#'} target="_blank" rel="noopener">
						<img
							src={primaryMedia?.medium_url || it.thumb_url || primaryMedia?.file_url || ''}
							alt={it.name}
							class="card-media"
						/>
					</a>
				{/if}

				<div class="row" style="margin-top:.55rem;">
					<span class="badge" class:badge-teal={it.disposition === 'donated'} class:badge-amber={it.disposition === 'sold'}>
						{it.disposition.replace('_', ' ')}
					</span>
					{#if it.source === 'ai'}<span class="badge">AI cataloged</span>{/if}
					<span class="muted" style="font-size:.78rem;">{formatDate(it.occurred_at)}</span>
					<div class="spacer"></div>
					<button class="btn btn-sm btn-danger" type="button" onclick={() => removeRecord(it.id)}>×</button>
				</div>

				<div style="font-weight:700; margin-top:.35rem;">{it.name}</div>
				{#if it.notes}
					<p class="muted" style="margin:.2rem 0 0; font-size:.84rem;">{it.notes}</p>
				{/if}
			</div>
		{/each}
	</div>
{/if}

<style>
	.snap-grid {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: 0.75rem;
	}
	.snap-btn {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		text-align: center;
		padding: 1.15rem 0.75rem;
		border-radius: 12px;
		cursor: pointer;
		color: #ffffff;
		transition: transform 0.08s ease, opacity 0.12s ease;
	}
	.snap-btn:active {
		transform: scale(0.98);
	}
	.snap-btn.disabled {
		opacity: 0.6;
		pointer-events: none;
	}
	.snap-donated {
		background: var(--accent);
	}
	.snap-sold {
		background: var(--amber);
	}
	.snap-title {
		font-size: 1.1rem;
		font-weight: 800;
	}
	.snap-sub {
		font-size: 0.78rem;
		opacity: 0.9;
		margin-top: 0.2rem;
	}
	.photo-card {
		display: flex;
		flex-direction: column;
	}
	.card-media {
		width: 100%;
		height: 190px;
		object-fit: cover;
		border-radius: 10px;
		background: #0f172a;
	}
</style>
