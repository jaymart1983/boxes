/** Android Chrome Web NFC wrapper (safely degrades on iOS Safari where Web NFC is unavailable). */

interface NdefRecordLike {
	recordType: string;
	data?: DataView;
}

interface NdefReadingEventLike {
	message: { records: NdefRecordLike[] };
}

interface NdefReaderLike {
	scan: (options?: { signal?: AbortSignal }) => Promise<void>;
	write: (message: { records: { recordType: string; data: string }[] }) => Promise<void>;
	onreading: ((ev: NdefReadingEventLike) => void) | null;
	onreadingerror: (() => void) | null;
}

type NdefReaderCtor = new () => NdefReaderLike;

function getCtor(): NdefReaderCtor | null {
	if (typeof window === 'undefined') return null;
	const w = window as unknown as { NDEFReader?: NdefReaderCtor };
	return typeof w.NDEFReader === 'function' ? w.NDEFReader : null;
}

export function isWebNfcSupported(): boolean {
	return getCtor() !== null;
}

export async function writeNfcUrl(url: string): Promise<void> {
	const Ctor = getCtor();
	if (!Ctor) {
		throw new Error('Web NFC writing is supported on Android Chrome. On iOS, copy the tag URL and write with NFC Tools.');
	}
	const reader = new Ctor();
	await reader.write({
		records: [{ recordType: 'url', data: url }]
	});
}

export async function startNfcScan(
	onUrl: (url: string) => void,
	signal: AbortSignal
): Promise<void> {
	const Ctor = getCtor();
	if (!Ctor) {
		throw new Error('Web NFC scanning inside the browser is Android Chrome only (iOS reads NFC tags natively from the home screen).');
	}
	const reader = new Ctor();
	await reader.scan({ signal });
	const decoder = new TextDecoder();
	reader.onreading = (ev) => {
		for (const rec of ev.message.records) {
			if (rec.data && (rec.recordType === 'url' || rec.recordType === 'text')) {
				const text = decoder.decode(rec.data);
				if (text) {
					onUrl(text);
					return;
				}
			}
		}
	};
}
