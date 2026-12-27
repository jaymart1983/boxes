<script lang="ts">
	import { onDestroy } from 'svelte';

	let {
		disabled = false,
		importLabel = '',
		onRecorded,
		onImport
	}: {
		disabled?: boolean;
		importLabel?: string;
		onRecorded?: (file: File | null) => void;
		onImport?: (file: File) => void;
	} = $props();

	let recording = $state(false);
	let elapsedSec = $state(0);
	let recordedFile = $state<File | null>(null);
	let previewUrl = $state<string | null>(null);
	let errorMsg = $state('');

	let mediaRecorder: MediaRecorder | null = null;
	let mediaStream: MediaStream | null = null;
	let chunks: Blob[] = [];
	let timer: ReturnType<typeof setInterval> | null = null;
	let discarded = false;

	function pickSupportedMime(): { mimeType: string; ext: string } {
		if (typeof MediaRecorder === 'undefined') {
			return { mimeType: 'audio/webm', ext: 'webm' };
		}
		const candidates = [
			{ mimeType: 'audio/webm;codecs=opus', ext: 'webm' },
			{ mimeType: 'audio/webm', ext: 'webm' },
			{ mimeType: 'audio/mp4', ext: 'm4a' },
			{ mimeType: 'audio/ogg;codecs=opus', ext: 'ogg' },
			{ mimeType: 'audio/ogg', ext: 'ogg' }
		];
		for (const c of candidates) {
			if (MediaRecorder.isTypeSupported(c.mimeType)) {
				return c;
			}
		}
		return { mimeType: '', ext: 'webm' };
	}

	function formatTimer(sec: number): string {
		const m = Math.floor(sec / 60);
		const s = sec % 60;
		return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
	}

	function stopStream() {
		if (timer) {
			clearInterval(timer);
			timer = null;
		}
		if (mediaStream) {
			for (const track of mediaStream.getTracks()) {
				track.stop();
			}
			mediaStream = null;
		}
		mediaRecorder = null;
	}

	function clearRecording() {
		if (previewUrl) {
			URL.revokeObjectURL(previewUrl);
			previewUrl = null;
		}
		recordedFile = null;
		elapsedSec = 0;
		errorMsg = '';
		onRecorded?.(null);
	}

	async function startRecording() {
		if (disabled || recording) return;
		errorMsg = '';
		if (typeof navigator === 'undefined' || !navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === 'undefined') {
			errorMsg = 'In-browser audio recording is not supported on this device. Upload an audio file instead.';
			return;
		}
		clearRecording();
		discarded = false;
		try {
			const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
			mediaStream = stream;
			const picked = pickSupportedMime();
			const recorder = picked.mimeType
				? new MediaRecorder(stream, { mimeType: picked.mimeType })
				: new MediaRecorder(stream);
			mediaRecorder = recorder;
			chunks = [];

			recorder.ondataavailable = (ev) => {
				if (ev.data && ev.data.size > 0) {
					chunks.push(ev.data);
				}
			};

			recorder.onstop = () => {
				recording = false;
				const usedMime = recorder.mimeType || picked.mimeType || 'audio/webm';
				const baseMime = usedMime.split(';')[0].trim() || 'audio/webm';
				const ext = baseMime.includes('mp4')
					? 'm4a'
					: baseMime.includes('ogg')
						? 'ogg'
						: baseMime.includes('wav')
							? 'wav'
							: 'webm';
				stopStream();
				if (discarded || chunks.length === 0) {
					chunks = [];
					return;
				}
				const blob = new Blob(chunks, { type: baseMime });
				chunks = [];
				const stamp = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19);
				const file = new File([blob], `voice-note-${stamp}.${ext}`, { type: baseMime });
				recordedFile = file;
				previewUrl = URL.createObjectURL(blob);
				onRecorded?.(file);
			};

			recorder.start(250);
			recording = true;
			elapsedSec = 0;
			timer = setInterval(() => {
				elapsedSec += 1;
			}, 1000);
		} catch (err) {
			stopStream();
			recording = false;
			errorMsg =
				err instanceof Error && err.name === 'NotAllowedError'
					? 'Microphone access was denied. Allow mic permission or upload an audio file instead.'
					: 'Could not start audio recording. Check microphone permissions.';
		}
	}

	function stopRecording() {
		if (mediaRecorder && mediaRecorder.state !== 'inactive') {
			mediaRecorder.stop();
		}
	}

	function cancelRecording() {
		discarded = true;
		if (mediaRecorder && mediaRecorder.state !== 'inactive') {
			mediaRecorder.stop();
		} else {
			stopStream();
			recording = false;
		}
		clearRecording();
	}

	onDestroy(() => {
		discarded = true;
		if (mediaRecorder && mediaRecorder.state !== 'inactive') {
			try {
				mediaRecorder.stop();
			} catch {
				// ignore
			}
		}
		stopStream();
		if (previewUrl) {
			URL.revokeObjectURL(previewUrl);
		}
	});
</script>

<div class="recorder-box">
	{#if errorMsg}
		<div class="error-banner" style="margin-bottom:.5rem; font-size:.84rem;">{errorMsg}</div>
	{/if}

	{#if recording}
		<div class="row recorder-active">
			<span class="rec-dot" aria-hidden="true"></span>
			<strong class="rec-timer">{formatTimer(elapsedSec)}</strong>
			<span class="muted" style="font-size:.84rem;">Recording spoken inventory...</span>
			<div class="spacer"></div>
			<button class="btn btn-primary btn-sm" type="button" onclick={stopRecording}>
				Stop Recording
			</button>
			<button class="btn btn-sm" type="button" onclick={cancelRecording}>Cancel</button>
		</div>
	{:else if recordedFile && previewUrl}
		<div class="stack-sm">
			<div class="row">
				<span class="badge badge-teal">Audio Ready · {formatTimer(elapsedSec)}</span>
				<span class="muted" style="font-size:.8rem;">{recordedFile.name}</span>
				<div class="spacer"></div>
				<button class="btn btn-sm" type="button" {disabled} onclick={startRecording}>
					Retake
				</button>
				<button class="btn btn-sm btn-danger" type="button" {disabled} onclick={clearRecording}>
					Discard
				</button>
			</div>
			<audio controls src={previewUrl} style="width:100%;"></audio>
			{#if onImport}
				<button
					class="btn btn-primary btn-sm"
					type="button"
					{disabled}
					onclick={() => recordedFile && onImport(recordedFile)}
				>
					{importLabel || 'Import Audio Recording'}
				</button>
			{/if}
		</div>
	{:else}
		<div class="row">
			<button class="btn btn-sm" type="button" {disabled} onclick={startRecording}>
				● Record Audio
			</button>
			<span class="muted" style="font-size:.8rem;">
				Speak items aloud — AI transcribes &amp; catalogs quantities, colors, and notes.
			</span>
		</div>
	{/if}
</div>

<style>
	.recorder-box {
		border: 1px dashed var(--border);
		border-radius: var(--r-md);
		padding: 0.65rem 0.75rem;
		background: var(--surface-subtle);
	}
	.stack-sm {
		display: flex;
		flex-direction: column;
		gap: 0.5rem;
	}
	.recorder-active {
		align-items: center;
	}
	.rec-dot {
		width: 10px;
		height: 10px;
		border-radius: 999px;
		background: var(--danger);
		animation: rec-pulse 1s ease-in-out infinite;
		flex-shrink: 0;
	}
	.rec-timer {
		font-family: var(--font-mono);
		font-size: 0.95rem;
	}
	@keyframes rec-pulse {
		0%,
		100% {
			opacity: 1;
		}
		50% {
			opacity: 0.3;
		}
	}
</style>
