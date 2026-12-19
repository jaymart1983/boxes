<script lang="ts">
	import { buildQrPath } from '$lib/qr';

	let { value, size = 140 }: { value: string; size?: number } = $props();
	let qr = $derived(buildQrPath(value));
</script>

<svg
	xmlns="http://www.w3.org/2000/svg"
	viewBox="0 0 {qr.size} {qr.size}"
	width={size}
	height={size}
	role="img"
	aria-label="QR code for {value}"
	style="display:block; background:#ffffff;"
>
	<rect width={qr.size} height={qr.size} fill="#ffffff" />
	<path d={qr.pathData} fill="#000000" />
</svg>
