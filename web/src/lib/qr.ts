import { encode } from 'uqr';

export interface QrMatrix {
	size: number;
	pathData: string;
}

/** Generate a single SVG path string for a QR code (zero innerHTML / @html). */
export function buildQrPath(value: string): QrMatrix {
	const qr = encode(value, { ecc: 'M', border: 2 });
	const size = qr.size;
	const parts: string[] = [];
	for (let y = 0; y < size; y++) {
		const row = qr.data[y];
		for (let x = 0; x < size; x++) {
			if (row[x]) {
				parts.push(`M${x},${y}h1v1h-1z`);
			}
		}
	}
	return { size, pathData: parts.join('') };
}

/**
 * Domain-portable QR/NFC payload parser.
 * Accepts full URLs from any domain (so switching domains never breaks old stickers!),
 * relative paths (/b/42, /t/ABC123), or plain box numbers ("42", "BOX-42").
 */
export function parseScannedTarget(raw: string): string | null {
	const trimmed = raw.trim();
	if (!trimmed) return null;

	// Try URL parsing first
	try {
		const u = new URL(trimmed);
		const m = u.pathname.match(/^\/(b|t)\/([A-Za-z0-9_-]+)\/?$/);
		if (m) return `/${m[1]}/${encodeURIComponent(m[2])}`;
	} catch {
		// not an absolute URL
	}

	const rel = trimmed.match(/^\/(b|t)\/([A-Za-z0-9_-]+)\/?$/);
	if (rel) return `/${rel[1]}/${encodeURIComponent(rel[2])}`;

	const boxNum = trimmed.match(/^(?:BOX[-#\s]*)?0*(\d+)$/i);
	if (boxNum) return `/b/${encodeURIComponent(boxNum[1])}`;

	const shortCode = trimmed.match(/^[A-Za-z0-9]{5,12}$/);
	if (shortCode) return `/t/${encodeURIComponent(trimmed.toUpperCase())}`;

	return null;
}

export function boxShareUrl(origin: string, boxNumber: number | null, shortCode: string): string {
	const base = origin.replace(/\/$/, '');
	return boxNumber !== null ? `${base}/b/${boxNumber}` : `${base}/t/${shortCode}`;
}
