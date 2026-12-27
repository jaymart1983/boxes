<script lang="ts">
	import { onDestroy } from 'svelte';
	import {
		apiFetch,
		fetchAuthState,
		formatBoxNumber,
		type BoxDetail,
		type BoxSummary,
		type MediaAsset,
		type StorageLocation
	} from '$lib/api';
	import Dialog from '$lib/components/Dialog.svelte';
	import AudioRecorder from '$lib/components/AudioRecorder.svelte';
	import AssignBoxCard from '$lib/components/AssignBoxCard.svelte';
	import { formatBytes, uploadMediaFile, type UploadProgress } from '$lib/upload';

	type SnapTarget = 'box' | 'location' | 'inbox' | 'donated' | 'sold';

	let {
		open = $bindable(false),
		defaultScope = 'inbox',
		defaultBoxRef = '',
		defaultLocationId = null,
		lockedBoxId = null,
		lockedBoxLabel = '',
		onUploaded
	}: {
		open: boolean;
		defaultScope?: SnapTarget;
		defaultBoxRef?: string;
		defaultLocationId?: number | null;
		lockedBoxId?: number | null;
		lockedBoxLabel?: string;
		onUploaded?: () => void;
	} = $props();

	let scope = $state<SnapTarget>('inbox');
	let boxRef = $state('');
	let locationId = $state<string>('');
	let caption = $state('');
	let visualNotes = $state('');
	let autoAnalyze = $state(true);
	let aiEnabled = $state(false);
	let locations = $state<StorageLocation[]>([]);
	let boxes = $state<BoxSummary[]>([]);
	let selectedFiles = $state<File[]>([]);
	let recordedAudio = $state<File | null>(null);
	let uploading = $state(false);
	let progressLabel = $state('');
	let progressPct = $state(0);
	let errorMsg = $state('');
	let okMsg = $state('');

	// Live AI follow-up state for immediate Assign Box prompt
	let awaitingMediaId = $state<number | null>(null);
	let awaitingStage = $state('');
	let pendingAssignMedia = $state<MediaAsset | null>(null);
	let completedMedia = $state<MediaAsset | null>(null);
	let assignedResultBox = $state<BoxDetail | null>(null);
	let pollTimer: ReturnType<typeof setInterval> | null = null;

	function stopPoll() {
		if (pollTimer) {
			clearInterval(pollTimer);
			pollTimer = null;
		}
	}

	function resetModalState() {
		stopPoll();
		scope = lockedBoxId ? 'box' : defaultScope;
		boxRef = defaultBoxRef;
		locationId = defaultLocationId ? String(defaultLocationId) : '';
		caption = '';
		visualNotes = '';
		selectedFiles = [];
		recordedAudio = null;
		progressLabel = '';
		progressPct = 0;
		errorMsg = '';
		okMsg = '';
		awaitingMediaId = null;
		awaitingStage = '';
		pendingAssignMedia = null;
		completedMedia = null;
		assignedResultBox = null;
	}

	$effect(() => {
		if (open) {
			resetModalState();
			apiFetch<{ locations: StorageLocation[] }>('/api/locations')
				.then((r) => (locations = r.locations))
				.catch(() => {});
			if (!lockedBoxId) {
				apiFetch<{ boxes: BoxSummary[] }>('/api/boxes?limit=300')
					.then((r) => (boxes = r.boxes))
					.catch(() => {});
			}
			fetchAuthState()
				.then((me) => {
					aiEnabled = Boolean(me.ai_enabled);
					autoAnalyze = Boolean(me.ai_auto_analyze ?? me.ai_enabled);
				})
				.catch(() => {});
		} else {
			stopPoll();
		}
	});

	onDestroy(() => {
		stopPoll();
	});

	function handleFileList(list: FileList | null) {
		if (!list || list.length === 0) return;
		selectedFiles = [...selectedFiles, ...Array.from(list)];
	}

	function removeSelectedFile(idx: number) {
		selectedFiles = selectedFiles.filter((_, i) => i !== idx);
	}

	function startPollingUploadedMedia(mediaId: number) {
		stopPoll();
		awaitingMediaId = mediaId;
		awaitingStage = 'AI is analyzing your photo / video / audio...';
		const pollOnce = async () => {
			if (!open || awaitingMediaId !== mediaId) {
				stopPoll();
				return;
			}
			try {
				const res = await apiFetch<{ media: MediaAsset }>(`/api/media/${mediaId}`);
				const m = res.media;
				if (m.ai_status === 'queued' || m.ai_status === 'processing') {
					awaitingStage = m.ai_summary || 'AI is analyzing your upload...';
					return;
				}
				stopPoll();
				awaitingMediaId = null;
				if (typeof window !== 'undefined') {
					window.dispatchEvent(new CustomEvent('boxes:pending-updated'));
				}
				onUploaded?.();
				if (m.ai_status === 'needs_box_assignment') {
					pendingAssignMedia = m;
				} else if (m.ai_status === 'error') {
					errorMsg = m.ai_error || 'AI analysis encountered an error.';
				} else {
					completedMedia = m;
				}
			} catch {
				// retry on next tick
			}
		};
		pollTimer = setInterval(pollOnce, 1400);
		pollOnce();
	}

	let allFilesToUpload = $derived.by(() => {
		const list = [...selectedFiles];
		if (recordedAudio) list.push(recordedAudio);
		return list;
	});

	async function handleUpload(e: Event) {
		e.preventDefault();
		const queue = allFilesToUpload;
		if (queue.length === 0) {
			errorMsg = 'Choose a photo, video, or audio file — or record an audio clip.';
			return;
		}
		uploading = true;
		progressLabel = '';
		progressPct = 0;
		errorMsg = '';
		okMsg = '';
		try {
			const uploadedMedia: MediaAsset[] = [];
			const totalFiles = queue.length;
			for (let i = 0; i < totalFiles; i++) {
				const f = queue[i];
				const prefix = totalFiles > 1 ? `File ${i + 1}/${totalFiles}: ` : '';
				const onProgress = (p: UploadProgress) => {
					progressPct = p.percent;
					if (p.phase === 'processing') {
						progressLabel = `${prefix}Saving & preparing media on server...`;
					} else if (p.totalChunks && p.totalChunks > 1) {
						progressLabel = `${prefix}Uploading ${formatBytes(p.loaded)} / ${formatBytes(p.total)} (${p.percent}% · chunk ${p.chunkIndex}/${p.totalChunks})`;
					} else {
						progressLabel = `${prefix}Uploading ${formatBytes(p.total)}...`;
					}
				};
				if (!lockedBoxId && (scope === 'donated' || scope === 'sold')) {
					const res = await uploadMediaFile({
						file: f,
						scope: 'disposition',
						disposition: scope,
						caption,
						autoAnalyze,
						onProgress
					});
					if (res.media) uploadedMedia.push(res.media);
				} else {
					const uploadScope: 'inbox' | 'box' | 'location' = lockedBoxId
						? 'box'
						: scope === 'donated' || scope === 'sold'
							? 'inbox'
							: scope;
					const res = await uploadMediaFile({
						file: f,
						scope: uploadScope,
						boxId: lockedBoxId,
						boxRef: lockedBoxId ? '' : boxRef,
						locationId: !lockedBoxId && locationId ? Number(locationId) : null,
						caption,
						visualNotes,
						autoAnalyze,
						onProgress
					});
					if (res.media) uploadedMedia.push(res.media);
				}
			}

			if (typeof window !== 'undefined') {
				window.dispatchEvent(new CustomEvent('boxes:pending-updated'));
			}
			onUploaded?.();

			// If this was a single unassigned inbox upload with AI enabled, wait cleanly for AI result
			// so we can immediately show the Assign Box prompt if AI didn't match an existing box.
			const singleInbox =
				!lockedBoxId &&
				scope === 'inbox' &&
				aiEnabled &&
				autoAnalyze &&
				uploadedMedia.length === 1;

			if (singleInbox) {
				const m = uploadedMedia[0];
				if (m.ai_status === 'needs_box_assignment') {
					pendingAssignMedia = m;
				} else if (m.ai_status === 'queued' || m.ai_status === 'processing') {
					startPollingUploadedMedia(m.id);
				} else {
					completedMedia = m;
				}
				return;
			}

			okMsg =
				lockedBoxId
					? `Added ${queue.length} file${queue.length > 1 ? 's' : ''} directly to ${lockedBoxLabel || 'this box'}${aiEnabled && autoAnalyze ? ' — AI is extracting items now.' : '.'}`
					: aiEnabled && autoAnalyze
						? `Uploaded ${queue.length} file${queue.length > 1 ? 's' : ''} — AI is analyzing in the background.`
						: `Uploaded ${queue.length} file${queue.length > 1 ? 's' : ''}.`;

			setTimeout(() => {
				open = false;
			}, 750);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Upload failed.';
		} finally {
			uploading = false;
			progressLabel = '';
		}
	}

	let dialogTitle = $derived(
		lockedBoxId
			? `Add Media / AI Import to ${lockedBoxLabel || 'This Box'}`
			: pendingAssignMedia
				? 'Assign Box for AI Import'
				: 'Quick Capture & AI Import'
	);
</script>

<Dialog bind:open title={dialogTitle}>
	{#if errorMsg}
		<div class="error-banner" style="margin-bottom:.75rem;">{errorMsg}</div>
	{/if}
	{#if okMsg}
		<div class="ok-banner" style="margin-bottom:.75rem;">{okMsg}</div>
	{/if}

	{#if assignedResultBox}
		<div class="stack">
			<div class="ok-banner">
				Saved media &amp; items to Box {formatBoxNumber(
					assignedResultBox.box_number,
					assignedResultBox.short_code
				)}{assignedResultBox.title ? ` — ${assignedResultBox.title}` : ''}.
			</div>
			<div class="row">
				<a
					class="btn btn-primary"
					href="/b/{assignedResultBox.box_number ?? assignedResultBox.short_code}"
					onclick={() => (open = false)}
				>
					Open Box {formatBoxNumber(
						assignedResultBox.box_number,
						assignedResultBox.short_code
					)} →
				</a>
				<button class="btn" type="button" onclick={() => (open = false)}>Done</button>
			</div>
		</div>
	{:else if pendingAssignMedia}
		<AssignBoxCard
			media={pendingAssignMedia}
			{boxes}
			{locations}
			onAssigned={(res) => {
				assignedResultBox = res.box;
				pendingAssignMedia = null;
				onUploaded?.();
			}}
			onDismissed={() => {
				pendingAssignMedia = null;
				open = false;
				onUploaded?.();
			}}
		/>
		<div class="row" style="margin-top:.65rem;">
			<button class="btn btn-sm" type="button" onclick={() => (open = false)}>
				Assign Later (Saved in Needs Box Queue)
			</button>
		</div>
	{:else if awaitingMediaId !== null}
		<div class="stack">
			<div class="card" style="background:var(--surface-subtle);">
				<div style="font-weight:700; margin-bottom:.4rem;">{awaitingStage}</div>
				<div class="progress-track">
					<div class="progress-fill" style="width: 65%;"></div>
				</div>
				<p class="muted" style="margin:.5rem 0 0; font-size:.84rem;">
					If AI doesn't recognize an existing box, we'll prompt you right here to add to an existing box or create a new one.
				</p>
			</div>
			<div class="row">
				<button class="btn btn-sm" type="button" onclick={() => (open = false)}>
					Continue in Background
				</button>
			</div>
		</div>
	{:else if completedMedia}
		<div class="stack">
			<div class="ok-banner">
				{completedMedia.ai_summary || 'AI import completed.'}
			</div>
			<div class="row">
				{#if completedMedia.box_number || completedMedia.box_short_code}
					<a
						class="btn btn-primary"
						href="/b/{completedMedia.box_number ?? completedMedia.box_short_code}"
						onclick={() => (open = false)}
					>
						Open Box {formatBoxNumber(
							completedMedia.box_number ?? null,
							completedMedia.box_short_code ?? ''
						)} →
					</a>
				{:else if completedMedia.scope === 'disposition'}
					<a class="btn btn-primary" href="/dispositions" onclick={() => (open = false)}>
						View Donated / Sold →
					</a>
				{:else if completedMedia.scope === 'location'}
					<a class="btn btn-primary" href="/locations" onclick={() => (open = false)}>
						View Location →
					</a>
				{/if}
				<button class="btn" type="button" onclick={() => (open = false)}>Close</button>
			</div>
		</div>
	{:else}
		<form onsubmit={handleUpload} class="stack">
			{#if lockedBoxId}
				<div class="locked-banner">
					<strong>Direct import to {lockedBoxLabel || 'this box'}</strong>
					<div class="muted" style="font-size:.82rem;">
						Media &amp; AI-extracted items will attach straight to this box (no duplicate box created).
					</div>
				</div>
			{:else}
				<div>
					<span class="label">Attach to</span>
					<div class="row">
						<button
							type="button"
							class="btn btn-sm"
							class:btn-primary={scope === 'inbox'}
							onclick={() => (scope = 'inbox')}
						>
							Smart AI Import
						</button>
						<button
							type="button"
							class="btn btn-sm"
							class:btn-primary={scope === 'box'}
							onclick={() => (scope = 'box')}
						>
							Specific Box
						</button>
						<button
							type="button"
							class="btn btn-sm"
							class:btn-primary={scope === 'location'}
							onclick={() => (scope = 'location')}
						>
							Storage Wall
						</button>
						<button
							type="button"
							class="btn btn-sm"
							class:btn-primary={scope === 'donated'}
							onclick={() => (scope = 'donated')}
						>
							Donated
						</button>
						<button
							type="button"
							class="btn btn-sm"
							class:btn-primary={scope === 'sold'}
							onclick={() => (scope = 'sold')}
						>
							Sold
						</button>
					</div>
				</div>

				{#if scope === 'box'}
					<div>
						<label class="label" for="qs-box">Box Number or Tag Code</label>
						<input id="qs-box" class="input" bind:value={boxRef} placeholder="e.g. 42" required />
					</div>
				{/if}

				{#if scope === 'location'}
					<div>
						<label class="label" for="qs-loc">Storage Location</label>
						<select id="qs-loc" class="select" bind:value={locationId}>
							<option value="">Select location...</option>
							{#each locations as loc (loc.id)}
								<option value={String(loc.id)}>{loc.path}</option>
							{/each}
						</select>
					</div>
				{/if}
			{/if}

			<div>
				<label class="label" for="qs-file">Photo, Video, or Audio File</label>
				<input
					id="qs-file"
					class="input"
					type="file"
					accept="image/*,video/*,audio/*"
					multiple
					onchange={(e) => {
						handleFileList((e.currentTarget as HTMLInputElement).files);
						(e.currentTarget as HTMLInputElement).value = '';
					}}
				/>
				<div class="row" style="margin-top:.5rem;">
					<label class="btn btn-sm" style="cursor:pointer;">
						Camera Photo
						<input
							type="file"
							accept="image/*"
							capture="environment"
							style="display:none;"
							onchange={(e) => {
								handleFileList((e.currentTarget as HTMLInputElement).files);
								(e.currentTarget as HTMLInputElement).value = '';
							}}
						/>
					</label>
					<label class="btn btn-sm" style="cursor:pointer;">
						Record Video
						<input
							type="file"
							accept="video/*"
							capture="environment"
							style="display:none;"
							onchange={(e) => {
								handleFileList((e.currentTarget as HTMLInputElement).files);
								(e.currentTarget as HTMLInputElement).value = '';
							}}
						/>
					</label>
					<label class="btn btn-sm" style="cursor:pointer;">
						Audio File
						<input
							type="file"
							accept="audio/*"
							style="display:none;"
							onchange={(e) => {
								handleFileList((e.currentTarget as HTMLInputElement).files);
								(e.currentTarget as HTMLInputElement).value = '';
							}}
						/>
					</label>
				</div>
			</div>

			<AudioRecorder
				disabled={uploading}
				onRecorded={(file) => (recordedAudio = file)}
			/>

			{#if selectedFiles.length > 0}
				<div class="file-chips">
					{#each selectedFiles as f, idx (f.name + '-' + idx)}
						<div class="file-chip">
							<span>{f.name} ({formatBytes(f.size)})</span>
							<button
								type="button"
								class="chip-remove"
								aria-label="Remove {f.name}"
								onclick={() => removeSelectedFile(idx)}
							>
								×
							</button>
						</div>
					{/each}
				</div>
			{/if}

			<div>
				<label class="label" for="qs-caption">Optional Note</label>
				<input
					id="qs-caption"
					class="input"
					bind:value={caption}
					placeholder="Leave blank if the photo, video, or audio speaks for itself"
				/>
			</div>

			{#if lockedBoxId || (scope !== 'donated' && scope !== 'sold')}
				<div>
					<label class="label" for="qs-notes">Quick Visual / Packing Notes (optional)</label>
					<textarea
						id="qs-notes"
						class="textarea"
						rows="2"
						bind:value={visualNotes}
						placeholder="Anything notable not obvious in the shot..."
					></textarea>
				</div>
			{/if}

			{#if aiEnabled && (lockedBoxId || (scope !== 'donated' && scope !== 'sold'))}
				<label class="row" style="font-size:.88rem; cursor:pointer; gap:.45rem;">
					<input type="checkbox" bind:checked={autoAnalyze} />
					<span>Auto-analyze with AI (inspects photos/video, transcribes audio &amp; extracts items)</span>
				</label>
			{/if}

			{#if uploading && progressLabel}
				<div class="progress-wrap">
					<div class="progress-text">{progressLabel}</div>
					<div class="progress-track">
						<div class="progress-fill" style="width: {progressPct}%;"></div>
					</div>
				</div>
			{/if}

			<button class="btn btn-primary" type="submit" disabled={uploading || allFilesToUpload.length === 0}>
				{uploading
					? 'Uploading...'
					: lockedBoxId
						? `Upload & Import to ${lockedBoxLabel || 'This Box'}`
						: 'Upload & Import'}
			</button>
		</form>
	{/if}
</Dialog>

<style>
	.stack {
		display: flex;
		flex-direction: column;
		gap: 0.8rem;
	}
	.locked-banner {
		padding: 0.6rem 0.75rem;
		border-radius: var(--r-md);
		background: var(--accent-soft);
		border: 1px solid var(--accent);
	}
	.file-chips {
		display: flex;
		flex-wrap: wrap;
		gap: 0.4rem;
	}
	.file-chip {
		display: inline-flex;
		align-items: center;
		gap: 0.35rem;
		padding: 0.25rem 0.55rem;
		border-radius: var(--r-pill);
		background: var(--surface-subtle);
		border: 1px solid var(--border);
		font-size: 0.8rem;
	}
	.chip-remove {
		border: none;
		background: transparent;
		color: var(--danger);
		font-weight: 800;
		cursor: pointer;
		padding: 0 0.15rem;
	}
	.progress-wrap {
		display: flex;
		flex-direction: column;
		gap: 0.35rem;
	}
	.progress-text {
		font-size: 0.84rem;
		color: var(--muted);
		font-weight: 600;
	}
	.progress-track {
		height: 8px;
		border-radius: 999px;
		background: var(--border-subtle);
		overflow: hidden;
	}
	.progress-fill {
		height: 100%;
		background: var(--accent);
		transition: width 0.2s ease;
	}
</style>
