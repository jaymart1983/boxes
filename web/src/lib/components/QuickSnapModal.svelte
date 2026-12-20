<script lang="ts">
	import { apiFetch, type AuthState, type StorageLocation } from '$lib/api';

	type SnapTarget = 'box' | 'location' | 'inbox' | 'donated' | 'sold';

	let {
		open = $bindable(false),
		defaultScope = 'inbox',
		defaultBoxRef = '',
		defaultLocationId = null,
		onUploaded
	}: {
		open: boolean;
		defaultScope?: SnapTarget;
		defaultBoxRef?: string;
		defaultLocationId?: number | null;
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
	let files = $state<FileList | null>(null);
	let uploading = $state(false);
	let errorMsg = $state('');
	let okMsg = $state('');

	$effect(() => {
		if (open) {
			scope = defaultScope;
			boxRef = defaultBoxRef;
			locationId = defaultLocationId ? String(defaultLocationId) : '';
			caption = '';
			visualNotes = '';
			files = null;
			errorMsg = '';
			okMsg = '';
			apiFetch<{ locations: StorageLocation[] }>('/api/locations')
				.then((r) => (locations = r.locations))
				.catch(() => {});
			apiFetch<AuthState>('/api/auth/me')
				.then((me) => {
					aiEnabled = Boolean(me.ai_enabled);
					autoAnalyze = Boolean(me.ai_auto_analyze ?? me.ai_enabled);
				})
				.catch(() => {});
		}
	});

	async function handleUpload(e: Event) {
		e.preventDefault();
		if (!files || files.length === 0) {
			errorMsg = 'Choose or capture at least one photo or video.';
			return;
		}
		uploading = true;
		errorMsg = '';
		okMsg = '';
		try {
			for (let i = 0; i < files.length; i++) {
				const fd = new FormData();
				fd.append('file', files[i]);
				if (scope === 'donated' || scope === 'sold') {
					fd.append('disposition', scope);
					if (caption.trim()) fd.append('notes', caption.trim());
					await apiFetch('/api/dispositions/snap', { method: 'POST', body: fd });
				} else {
					fd.append('scope', scope);
					fd.append('auto_analyze', autoAnalyze ? 'true' : 'false');
					if (scope === 'box' && boxRef.trim()) fd.append('box_ref', boxRef.trim());
					if (scope === 'location' && locationId) fd.append('location_id', locationId);
					if (caption.trim()) fd.append('caption', caption.trim());
					if (visualNotes.trim()) fd.append('visual_notes', visualNotes.trim());
					await apiFetch('/api/media/upload', { method: 'POST', body: fd });
				}
			}
			okMsg =
				aiEnabled && autoAnalyze
					? `Uploaded ${files.length} file${files.length > 1 ? 's' : ''} — AI is watching & cataloging in the background.`
					: `Uploaded ${files.length} file${files.length > 1 ? 's' : ''}.`;
			onUploaded?.();
			setTimeout(() => {
				open = false;
			}, 750);
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Upload failed.';
		} finally {
			uploading = false;
		}
	}
</script>

{#if open}
	<div class="backdrop" role="dialog" aria-modal="true" aria-label="Quick Snap Upload">
		<div class="modal card">
			<div class="row" style="margin-bottom:.75rem;">
				<h2 style="margin:0; font-size:1.15rem;">Quick Snap Photo / Video</h2>
				<div class="spacer"></div>
				<button class="btn btn-sm" type="button" onclick={() => (open = false)}>Close</button>
			</div>

			{#if errorMsg}
				<div class="error-banner" style="margin-bottom:.75rem;">{errorMsg}</div>
			{/if}
			{#if okMsg}
				<div class="ok-banner" style="margin-bottom:.75rem;">{okMsg}</div>
			{/if}

			<form onsubmit={handleUpload} class="stack">
				<div>
					<span class="label">Attach to</span>
					<div class="row">
						<button
							type="button"
							class="btn btn-sm"
							class:btn-primary={scope === 'inbox'}
							onclick={() => (scope = 'inbox')}
						>
							Quick Inbox
						</button>
						<button
							type="button"
							class="btn btn-sm"
							class:btn-primary={scope === 'box'}
							onclick={() => (scope = 'box')}
						>
							Box #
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

				<div>
					<label class="label" for="qs-file">Take Photo / Video or Pick from Camera Roll</label>
					<input
						id="qs-file"
						class="input"
						type="file"
						accept="image/*,video/*"
						multiple
						onchange={(e) => (files = (e.currentTarget as HTMLInputElement).files)}
					/>
					<div class="row" style="margin-top:.5rem;">
						<label class="btn btn-sm" style="cursor:pointer;">
							Camera Photo
							<input
								type="file"
								accept="image/*"
								capture="environment"
								style="display:none;"
								onchange={(e) => (files = (e.currentTarget as HTMLInputElement).files)}
							/>
						</label>
						<label class="btn btn-sm" style="cursor:pointer;">
							Record Video
							<input
								type="file"
								accept="video/*"
								capture="environment"
								style="display:none;"
								onchange={(e) => (files = (e.currentTarget as HTMLInputElement).files)}
							/>
						</label>
						{#if files && files.length > 0}
							<span class="badge badge-teal">{files.length} selected</span>
						{/if}
					</div>
				</div>

				<div>
					<label class="label" for="qs-caption">Optional Note</label>
					<input
						id="qs-caption"
						class="input"
						bind:value={caption}
						placeholder="Leave blank if the photo speaks for itself"
					/>
				</div>

				{#if scope !== 'donated' && scope !== 'sold'}
					<div>
						<label class="label" for="qs-notes">Quick Visual Notes (optional)</label>
						<textarea
							id="qs-notes"
							class="textarea"
							rows="2"
							bind:value={visualNotes}
							placeholder="Anything notable not obvious in the shot..."
						></textarea>
					</div>
				{/if}

				{#if aiEnabled && scope !== 'donated' && scope !== 'sold'}
					<label class="row" style="font-size:.88rem; cursor:pointer; gap:.45rem;">
						<input type="checkbox" bind:checked={autoAnalyze} />
						<span>Auto-analyze with AI (watches video, listens to narration &amp; catalogs items)</span>
					</label>
				{/if}

				<button class="btn btn-primary" type="submit" disabled={uploading}>
					{uploading ? 'Uploading & processing...' : 'Upload'}
				</button>
			</form>
		</div>
	</div>
{/if}

<style>
	.backdrop {
		position: fixed;
		inset: 0;
		background: rgba(15, 23, 42, 0.58);
		display: grid;
		place-items: center;
		padding: 1rem;
		z-index: 60;
	}
	.modal {
		width: 100%;
		max-width: 460px;
		max-height: 92vh;
		overflow-y: auto;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: 0.8rem;
	}
</style>
