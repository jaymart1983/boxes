<script lang="ts">
	import { onDestroy } from 'svelte';
	import { goto } from '$app/navigation';
	import jsQR from 'jsqr';
	import { parseScannedTarget } from '$lib/qr';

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
			await new Promise((r) => setTimeout(r, 50));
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
						stopCamera();
						goto(target);
						return;
					}
				}
			}
		}
		rafId = requestAnimationFrame(tickScan);
	}

	function jumpManual(e: Event) {
		e.preventDefault();
		const target = parseScannedTarget(manualInput);
		if (target) goto(target);
	}

	onDestroy(stopCamera);
</script>

<h1 style="margin:0 0 .35rem; font-size:1.45rem;">Scan Box QR Code</h1>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	Point your camera at any box QR sticker (works on both iPhone and Android—or scan directly from your phone's built-in camera app).
</p>

<div class="grid-2" style="align-items:start;">
	<div class="card">
		<div class="row" style="margin-bottom:.75rem;">
			<h2 style="margin:0; font-size:1.05rem;">Camera QR Scanner</h2>
			<div class="spacer"></div>
			{#if !cameraActive}
				<button class="btn btn-primary btn-sm" type="button" onclick={startCamera}>Start Camera</button>
			{:else}
				<button class="btn btn-danger btn-sm" type="button" onclick={stopCamera}>Stop</button>
			{/if}
		</div>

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
			<div class="placeholder">Tap <strong>Start Camera</strong> and point at any box QR code.</div>
		{/if}

		{#if lastRaw}
			<p class="muted" style="margin:.6rem 0 0; font-size:.82rem;">Last read: {lastRaw}</p>
		{/if}
	</div>

	<form class="card" onsubmit={jumpManual}>
		<h2 style="margin:0 0 .6rem; font-size:1.05rem;">Quick Jump by Box #</h2>
		<p class="muted" style="margin:0 0 .75rem; font-size:.88rem;">
			Type a box number or short tag code to open its contents immediately.
		</p>
		<div class="row">
			<input
				class="input"
				style="flex:1; font-size:1.25rem; font-weight:800;"
				bind:value={manualInput}
				placeholder="e.g. 42"
				inputmode="text"
			/>
			<button class="btn btn-primary" type="submit">Go</button>
		</div>
	</form>
</div>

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
		max-height: 360px;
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
		padding: 2.5rem 1rem;
		text-align: center;
		border-radius: 12px;
		background: var(--surface-alt);
		color: var(--muted);
	}
</style>
