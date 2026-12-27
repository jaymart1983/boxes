import { apiFetch, type DispositionItem, type MediaAsset } from '$lib/api';

// Keep chunks well below Cloudflare's 100 MB single-request limit and fast to retry on mobile
export const CHUNK_THRESHOLD_BYTES = 15 * 1024 * 1024;
export const CHUNK_SIZE_BYTES = 16 * 1024 * 1024;
const MAX_CHUNK_RETRIES = 3;

export interface UploadProgress {
	phase: 'uploading' | 'processing';
	loaded: number;
	total: number;
	percent: number;
	chunkIndex?: number;
	totalChunks?: number;
}

export interface UploadMediaOptions {
	file: File;
	scope: 'inbox' | 'box' | 'location' | 'disposition';
	boxId?: number | null;
	boxRef?: string;
	locationId?: number | null;
	disposition?: 'donated' | 'sold' | 'trashed' | 'loose' | 'with_us';
	caption?: string;
	visualNotes?: string;
	autoAnalyze?: boolean;
	onProgress?: (progress: UploadProgress) => void;
}

export interface UploadMediaResult {
	media?: MediaAsset;
	disposition?: DispositionItem;
}

export function formatBytes(bytes: number): string {
	if (bytes < 1024 * 1024) {
		return `${Math.max(1, Math.round(bytes / 1024))} KB`;
	}
	return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

async function sleep(ms: number): Promise<void> {
	return new Promise((resolve) => setTimeout(resolve, ms));
}

async function putChunkWithRetry(
	uploadId: string,
	chunkIndex: number,
	blob: Blob
): Promise<void> {
	let lastErr: unknown = null;
	for (let attempt = 1; attempt <= MAX_CHUNK_RETRIES; attempt++) {
		try {
			await apiFetch(`/api/media/chunks/${encodeURIComponent(uploadId)}/${chunkIndex}`, {
				method: 'PUT',
				headers: { 'Content-Type': 'application/octet-stream' },
				body: blob
			});
			return;
		} catch (err) {
			lastErr = err;
			if (attempt < MAX_CHUNK_RETRIES) {
				await sleep(attempt * 1200);
			}
		}
	}
	throw lastErr instanceof Error ? lastErr : new Error(`Chunk ${chunkIndex + 1} failed to upload.`);
}

/**
 * Upload a photo, video, or audio clip of any size (up to 1 GB).
 * Files <= 15 MB use a single fast POST; larger files are sliced into 16 MB chunks
 * with automatic retry so they smoothly bypass Cloudflare's 100 MB request cap.
 */
export async function uploadMediaFile(opts: UploadMediaOptions): Promise<UploadMediaResult> {
	const { file, scope, onProgress } = opts;

	if (file.size <= CHUNK_THRESHOLD_BYTES) {
		onProgress?.({ phase: 'uploading', loaded: 0, total: file.size, percent: 15 });
		const fd = new FormData();
		fd.append('file', file);
		if (opts.disposition) {
			fd.append('disposition', opts.disposition);
			if (opts.caption?.trim()) fd.append('notes', opts.caption.trim());
			const res = await apiFetch<UploadMediaResult>('/api/dispositions/snap', {
				method: 'POST',
				body: fd
			});
			onProgress?.({ phase: 'processing', loaded: file.size, total: file.size, percent: 100 });
			return res;
		}
		fd.append('scope', opts.boxId ? 'box' : scope);
		fd.append('auto_analyze', opts.autoAnalyze === false ? 'false' : 'true');
		if (opts.boxId) {
			fd.append('box_id', String(opts.boxId));
		} else if (scope === 'box' && opts.boxRef?.trim()) {
			fd.append('box_ref', opts.boxRef.trim());
		}
		if (scope === 'location' && opts.locationId) fd.append('location_id', String(opts.locationId));
		if (opts.caption?.trim()) fd.append('caption', opts.caption.trim());
		if (opts.visualNotes?.trim()) fd.append('visual_notes', opts.visualNotes.trim());
		const res = await apiFetch<UploadMediaResult>('/api/media/upload', { method: 'POST', body: fd });
		onProgress?.({ phase: 'processing', loaded: file.size, total: file.size, percent: 100 });
		return res;
	}

	// Chunked path for large media (> 15 MB)
	const fallbackMime = file.type || (file.name.match(/\.(mp3|m4a|wav|ogg|aac|flac)$/i) ? 'audio/mp4' : 'video/mp4');
	const fallbackName = file.name || (fallbackMime.startsWith('audio/') ? 'audio.webm' : 'video.mp4');
	const initRes = await apiFetch<{
		upload_id: string;
		chunk_size: number;
		total_chunks: number;
	}>('/api/media/chunks/init', {
		method: 'POST',
		body: JSON.stringify({
			filename: fallbackName,
			mime_type: fallbackMime,
			total_size: file.size,
			chunk_size: CHUNK_SIZE_BYTES,
			scope: opts.disposition ? 'disposition' : opts.boxId ? 'box' : scope,
			box_id: opts.boxId ?? null,
			box_ref: !opts.boxId && scope === 'box' && opts.boxRef?.trim() ? opts.boxRef.trim() : null,
			location_id: scope === 'location' && opts.locationId ? opts.locationId : null,
			disposition: opts.disposition ?? null,
			caption: opts.caption?.trim() ?? '',
			visual_notes: opts.visualNotes?.trim() ?? '',
			auto_analyze: opts.autoAnalyze !== false
		})
	});

	const { upload_id, chunk_size, total_chunks } = initRes;
	let sentBytes = 0;

	try {
		for (let idx = 0; idx < total_chunks; idx++) {
			const start = idx * chunk_size;
			const end = Math.min(file.size, start + chunk_size);
			const slice = file.slice(start, end);

			onProgress?.({
				phase: 'uploading',
				loaded: sentBytes,
				total: file.size,
				percent: Math.min(98, Math.round((sentBytes / file.size) * 100)),
				chunkIndex: idx + 1,
				totalChunks: total_chunks
			});

			await putChunkWithRetry(upload_id, idx, slice);
			sentBytes = end;

			onProgress?.({
				phase: 'uploading',
				loaded: sentBytes,
				total: file.size,
				percent: Math.min(99, Math.round((sentBytes / file.size) * 100)),
				chunkIndex: idx + 1,
				totalChunks: total_chunks
			});
		}

		onProgress?.({
			phase: 'processing',
			loaded: file.size,
			total: file.size,
			percent: 100,
			chunkIndex: total_chunks,
			totalChunks: total_chunks
		});

		return await apiFetch<UploadMediaResult>(
			`/api/media/chunks/${encodeURIComponent(upload_id)}/complete`,
			{
				method: 'POST'
			}
		);
	} catch (err) {
		apiFetch(`/api/media/chunks/${encodeURIComponent(upload_id)}`, { method: 'DELETE' }).catch(
			() => {}
		);
		throw err;
	}
}
