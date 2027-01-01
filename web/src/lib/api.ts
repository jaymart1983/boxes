import type { ProfileFields, SessionUser } from '@mwap/ui';

export type { ProfileFields };
export type AuthUser = SessionUser;

export interface AuthState {
	authenticated: boolean;
	google_enabled: boolean;
	dev_login_enabled: boolean;
	turnstile_enabled: boolean;
	turnstile_site_key: string;
	sso_enabled: boolean;
	public_signup_enabled?: boolean;
	password_auth_enabled?: boolean;
	passkey_enabled?: boolean;
	email_otp_enabled?: boolean;
	sms_otp_enabled?: boolean;
	totp_enabled?: boolean;
	profile_fields?: ProfileFields;
	ai_enabled?: boolean;
	ai_auto_analyze?: boolean;
	ai_model?: string;
	public_origin: string;
	app_slug: string;
	app_name: string;
	version?: string;
	user: AuthUser | null;
}

export interface StorageLocation {
	id: number;
	name: string;
	parent_id: number | null;
	path: string;
	description: string;
	sort_order: number;
	address: string;
	phone: string;
	unit_number: string;
	gate_code: string;
	hours: string;
	website: string;
	latitude: number | null;
	longitude: number | null;
	place_id: string;
	box_count: number;
	photo_count: number;
}

export interface PlaceMatch {
	place_id: string;
	name: string;
	address: string;
	phone: string;
	website: string;
	hours: string;
	latitude: number;
	longitude: number;
	distance_miles: number | null;
	source: string;
}

export interface Keyframe {
	id: number;
	frame_index: number;
	timestamp_sec: number;
	visual_notes: string;
	image_url: string;
	thumb_url: string;
}

export interface PendingImportItem {
	name: string;
	quantity: number;
	color_details: string;
	category: string;
	notes: string;
	source?: string;
}

export interface PendingBoxImport {
	suggested_box_number?: number | null;
	suggested_short_code?: string;
	suggested_title: string;
	category_room: string;
	location_name: string;
	position_hint: string;
	is_fragile: boolean;
	is_priority: boolean;
	notes: string;
	items: PendingImportItem[];
}

export interface MediaAsset {
	id: number;
	media_kind: 'photo' | 'video' | 'audio';
	scope: 'box' | 'location' | 'disposition' | 'inbox';
	box_id: number | null;
	box_number?: number | null;
	box_short_code?: string | null;
	box_title?: string;
	location_id: number | null;
	disposition_id: number | null;
	storage_mode: 'local' | 'external_ref';
	mime_type: string;
	byte_size: number;
	duration_sec: number | null;
	width: number | null;
	height: number | null;
	external_source: string | null;
	external_id: string | null;
	external_url: string | null;
	caption: string;
	transcript: string;
	visual_notes: string;
	ai_status?: 'none' | 'queued' | 'processing' | 'done' | 'error' | 'needs_box_assignment';
	ai_summary?: string;
	ai_error?: string;
	ai_analyzed_at?: string | null;
	ai_pending_import?: PendingBoxImport | null;
	captured_at: string | null;
	created_at: string | null;
	file_url: string | null;
	medium_url: string | null;
	thumb_url: string | null;
	keyframes?: Keyframe[];
	box_tags?: {
		id: number;
		box_id: number;
		box_number: number | null;
		short_code: string;
		title: string;
		position_hint: string;
		detected_label: string;
	}[];
}

export interface BoxSummary {
	id: number;
	box_number: number | null;
	short_code: string;
	title: string;
	category_room: string;
	status: string;
	is_fragile: boolean;
	is_priority: boolean;
	location_id: number | null;
	location_path: string;
	position_hint: string;
	item_count?: number;
	media_count?: number;
	matched_items?: string[];
	thumb_url: string | null;
	updated_at?: string;
}

export interface BoxItem {
	id: number;
	name: string;
	quantity: number;
	color_details: string;
	category: string;
	notes: string;
	source: 'manual' | 'ai';
	confidence: number | null;
}

export interface BoxDetail extends BoxSummary {
	notes: string;
	created_at: string;
	items: BoxItem[];
	media: MediaAsset[];
	spotted_in_location_photos: {
		tag_id: number;
		position_hint: string;
		detected_label: string;
		location_path: string;
		media: MediaAsset;
	}[];
}

export interface DispositionItem {
	id: number;
	name: string;
	disposition: 'donated' | 'sold' | 'trashed' | 'loose' | 'with_us';
	location_id: number | null;
	location_path: string;
	color_details: string;
	recipient_or_buyer: string;
	price_cents: number | null;
	notes: string;
	source?: string;
	occurred_at: string;
	thumb_url?: string | null;
	media?: MediaAsset[];
}

export interface SearchResults {
	query: string;
	boxes: BoxSummary[];
	dispositions: DispositionItem[];
	media: MediaAsset[];
}

export class ApiError extends Error {
	status: number;
	constructor(status: number, message: string) {
		super(message);
		this.status = status;
	}
}

export async function apiFetch<T>(path: string, init: RequestInit = {}): Promise<T> {
	const headers = new Headers(init.headers);
	if (init.body && !(init.body instanceof FormData) && !headers.has('Content-Type')) {
		headers.set('Content-Type', 'application/json');
	}
	const res = await fetch(path, {
		...init,
		headers,
		credentials: 'same-origin'
	});
	if (!res.ok) {
		let msg = `Request failed (${res.status})`;
		try {
			const data = await res.json();
			if (typeof data?.detail === 'string') msg = data.detail;
			else if (typeof data?.error_description === 'string') msg = data.error_description;
		} catch {
			// ignore non-json error body
		}
		throw new ApiError(res.status, msg);
	}
	return (await res.json()) as T;
}

export async function fetchAuthState(): Promise<AuthState> {
	const [me, caps] = await Promise.all([
		apiFetch<{
			authenticated: boolean;
			app_slug?: string;
			app_name?: string;
			dev_login?: boolean;
			google_enabled?: boolean;
			turnstile_enabled?: boolean;
			turnstile_site_key?: string;
			sso_enabled?: boolean;
			public_signup_enabled?: boolean;
			password_auth_enabled?: boolean;
			passkey_enabled?: boolean;
			email_otp_enabled?: boolean;
			sms_otp_enabled?: boolean;
			totp_enabled?: boolean;
			profile_fields?: ProfileFields;
			version?: string;
			user?: AuthUser | null;
		}>('/api/me'),
		apiFetch<{
			google_enabled: boolean;
			dev_login_enabled: boolean;
			ai_enabled: boolean;
			ai_auto_analyze: boolean;
			ai_model: string;
			public_origin: string;
			app_name: string;
		}>('/api/capabilities')
	]);
	return {
		authenticated: Boolean(me.authenticated),
		google_enabled:
			typeof me.google_enabled === 'boolean' ? me.google_enabled : Boolean(caps.google_enabled),
		dev_login_enabled: Boolean(caps.dev_login_enabled ?? me.dev_login),
		turnstile_enabled: Boolean(me.turnstile_enabled),
		turnstile_site_key: me.turnstile_site_key ?? '',
		sso_enabled: Boolean(me.sso_enabled),
		public_signup_enabled: Boolean(me.public_signup_enabled),
		password_auth_enabled: Boolean(me.password_auth_enabled),
		passkey_enabled: Boolean(me.passkey_enabled),
		email_otp_enabled: Boolean(me.email_otp_enabled),
		sms_otp_enabled: Boolean(me.sms_otp_enabled),
		totp_enabled: Boolean(me.totp_enabled),
		profile_fields: me.profile_fields,
		ai_enabled: Boolean(caps.ai_enabled),
		ai_auto_analyze: Boolean(caps.ai_auto_analyze),
		ai_model: caps.ai_model,
		public_origin: caps.public_origin,
		app_slug: me.app_slug || 'boxes',
		app_name: me.app_name || caps.app_name || 'Boxes',
		version: me.version,
		user: me.user ?? null
	};
}

export function formatBoxNumber(num: number | null, shortCode: string): string {
	return num !== null ? `#${num}` : `TAG ${shortCode}`;
}

export function formatStatus(status: string): string {
	return status.replace(/_/g, ' ');
}
