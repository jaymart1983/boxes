<script lang="ts">
	import { onDestroy } from 'svelte';
	import { goto } from '$app/navigation';
	import jsQR from 'jsqr';
	import Dialog from '$lib/components/Dialog.svelte';
	import { parseScannedTarget } from '$lib/qr';

	let { open = $bindable(false) }: { open: boolean } = $props();

	let videoEl = $state<HTMLVideoElement | null>(null);
	let canvasEl = $state<HTMLCanvasElement | null>(null);
	let stream: MediaStream | null = null;
	let rafId = 0;

	let cameraActive = $state(false);
	let cameraError = $state('');
	let manualInput = $state('');
	let lastRaw = $state('');

	function stopCamera() {
		if (rafId) cancelAnimationFrame(rafId);
		rafId = 0;
		if (stream) {
			for (const t of stream.getTracks()) t.stop();
			stream = null;
		}
		cameraActive = false;
	}

	async function startCamera() {
		cameraError = '';
		try {
			stream = await navigator.mediaDevices.getUserMedia({
				video: { facingMode: { ideal: 'environment' } },
				audio: false
			});
			cameraActive = true;
			await new Promise((r) => setTimeout(r, 60));
			if (videoEl) {
				videoEl.srcObject = stream;
				await videoEl.play();
				tickScan();
			}
		} catch (err) {
			cameraError = err instanceof Error ? err.message : 'Camera permission denied or unavailable.';
			stopCamera();
		}
	}

	function tickScan() {
		if (!cameraActive || !videoEl || !canvasEl) return;
		if (videoEl.readyState === videoEl.HAVE_ENOUGH_DATA) {
			canvasEl.width = videoEl.videoWidth;
			canvasEl.height = videoEl.videoHeight;
			const ctx = canvasEl.getContext('2d', { willReadFrequently: true });
			if (ctx) {
				ctx.drawImage(videoEl, 0, 0, canvasEl.width, canvasEl.height);
				const img = ctx.getImageData(0, 0, canvasEl.width, canvasEl.height);
				const code = jsQR(img.data, img.width, img.height, { inversionAttempts: 'dontInvert' });
				if (code?.data) {
					lastRaw = code.data;
					const target = parseScannedTarget(code.data);
					if (target) {
						closeModal();
						goto(target);
						return;
					}
				}
			}
		}
		rafId = requestAnimationFrame(tickScan);
	}

	function closeModal() {
		stopCamera();
		open = false;
	}

	function jumpManual(e: Event) {
		e.preventDefault();
		const target = parseScannedTarget(manualInput);
		if (target) {
			closeModal();
			goto(target);
		}
	}

	$effect(() => {
		if (open) {
			manualInput = '';
			lastRaw = '';
			startCamera();
		} else {
			stopCamera();
		}
	});

	onDestroy(stopCamera);
</script>

<Dialog bind:open title="Scan Box QR Code" onClose={stopCamera}>
	{#if cameraError}
		<div class="error-banner" style="margin-bottom:.75rem;">{cameraError}</div>
	{/if}

	{#if cameraActive}
		<div class="viewport">
			<video bind:this={videoEl} playsinline muted class="cam-video"></video>
			<div class="reticle"></div>
		</div>
		<canvas bind:this={canvasEl} style="display:none;"></canvas>
	{:else}
		<div class="placeholder">
			<button class="btn btn-primary btn-sm" type="button" onclick={startCamera}>Start Camera</button>
		</div>
	{/if}

	{#if lastRaw}
		<p class="muted" style="margin:.45rem 0 0; font-size:.8rem;">Read: {lastRaw}</p>
	{/if}

	<form onsubmit={jumpManual} style="margin-top:.85rem; padding-top:.8rem; border-top:1px solid var(--border-subtle);">
		<label class="label" for="qr-jump">Or jump straight to a Box #</label>
		<div class="row">
			<input
				id="qr-jump"
				class="input"
				style="flex:1; font-size:1.1rem; font-weight:800;"
				bind:value={manualInput}
				placeholder="e.g. 42"
				inputmode="numeric"
			/>
			<button class="btn btn-primary" type="submit">Open</button>
		</div>
	</form>
</Dialog>

<style>
	.viewport {
		position: relative;
		border-radius: 12px;
		overflow: hidden;
		background: #0f172a;
	}
	.cam-video {
		width: 100%;
		display: block;
		max-height: 320px;
		object-fit: cover;
	}
	.reticle {
		position: absolute;
		inset: 18%;
		border: 3px solid rgba(45, 212, 191, 0.9);
		border-radius: 16px;
		pointer-events: none;
	}
	.placeholder {
		padding: 2rem 1rem;
		text-align: center;
		border-radius: 12px;
		background: var(--surface-alt);
	}
</style>
