<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import jsQR from 'jsqr';
	import { parseScannedTarget } from '$lib/qr';
	import { isWebNfcSupported, startNfcScan } from '$lib/nfc';

	let videoEl = $state<HTMLVideoElement | null>(null);
	let canvasEl = $state<HTMLCanvasElement | null>(null);
	let stream: MediaStream | null = null;
	let rafId = 0;

	let cameraActive = $state(false);
	let cameraError = $state('');
	let manualInput = $state('');
	let lastRaw = $state('');

	let nfcSupported = $state(false);
	let nfcActive = $state(false);
	let nfcMsg = $state('');
	let nfcAbort: AbortController | null = null;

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

	async function toggleNfc() {
		if (nfcActive) {
			nfcAbort?.abort();
			nfcActive = false;
			nfcMsg = '';
			return;
		}
		nfcAbort = new AbortController();
		nfcActive = true;
		nfcMsg = 'Hold the back of your Android phone against an NFC sticker...';
		try {
			await startNfcScan((raw) => {
				const target = parseScannedTarget(raw);
				if (target) {
					nfcAbort?.abort();
					nfcActive = false;
					goto(target);
				} else {
					nfcMsg = `Scanned NFC payload: ${raw}`;
				}
			}, nfcAbort.signal);
		} catch (err) {
			nfcMsg = err instanceof Error ? err.message : 'Could not start NFC scan.';
			nfcActive = false;
		}
	}

	function jumpManual(e: Event) {
		e.preventDefault();
		const target = parseScannedTarget(manualInput);
		if (target) goto(target);
	}

	onMount(() => {
		nfcSupported = isWebNfcSupported();
	});

	onDestroy(() => {
		stopCamera();
		nfcAbort?.abort();
	});
</script>

<h1 style="margin:0 0 .35rem; font-size:1.45rem;">Scan Box QR or NFC</h1>
<p class="muted" style="margin:0 0 1rem; font-size:.9rem;">
	Works with your phone camera (iOS & Android) even across domain changes. iPhone users can also tap NFC stickers natively from anywhere.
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

	<div style="display:flex; flex-direction:column; gap:.85rem;">
		<form class="card" onsubmit={jumpManual}>
			<h2 style="margin:0 0 .6rem; font-size:1.05rem;">Quick Jump by Box #</h2>
			<div class="row">
				<input
					class="input"
					style="flex:1; font-size:1.15rem; font-weight:700;"
					bind:value={manualInput}
					placeholder="42 or TAG code"
					inputmode="text"
				/>
				<button class="btn btn-primary" type="submit">Go</button>
			</div>
		</form>

		<div class="card">
			<h2 style="margin:0 0 .5rem; font-size:1.05rem;">NFC Tap</h2>
			{#if nfcSupported}
				<button class="btn btn-primary" type="button" onclick={toggleNfc}>
					{nfcActive ? 'Stop NFC Scan' : 'Start Android NFC Scan'}
				</button>
				{#if nfcMsg}<p class="muted" style="margin:.6rem 0 0; font-size:.88rem;">{nfcMsg}</p>{/if}
			{:else}
				<p class="muted" style="margin:0; font-size:.9rem; line-height:1.45;">
					On iPhone, you don't need an in-app NFC button—just tap the top of your phone to any box's NFC sticker and tap the iOS notification banner to open the box directly.
				</p>
			{/if}
		</div>
	</div>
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
