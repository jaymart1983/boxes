<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import L from 'leaflet';
	import 'leaflet/dist/leaflet.css';

	export interface MapPin {
		id: string;
		label: string;
		lat: number;
		lon: number;
		kind: 'user' | 'candidate' | 'selected';
	}

	let {
		pins = [],
		height = '240px',
		interactive = false,
		onSelectPin,
		onPickPoint
	}: {
		pins: MapPin[];
		height?: string;
		interactive?: boolean;
		onSelectPin?: (id: string) => void;
		onPickPoint?: (lat: number, lon: number) => void;
	} = $props();

	let containerEl = $state<HTMLDivElement | null>(null);
	let map: L.Map | null = null;
	let layerGroup: L.LayerGroup | null = null;

	function renderPins(list: MapPin[]) {
		if (!map || !layerGroup) return;
		layerGroup.clearLayers();
		if (list.length === 0) return;

		const bounds: [number, number][] = [];
		for (const p of list) {
			bounds.push([p.lat, p.lon]);
			const isSelected = p.kind === 'selected';
			const isUser = p.kind === 'user';
			const color = isSelected ? '#0f766e' : isUser ? '#2563eb' : '#d97706';
			const fill = isSelected ? '#14b8a6' : isUser ? '#60a5fa' : '#fbbf24';
			const radius = isSelected ? 10 : isUser ? 7 : 8;

			const marker = L.circleMarker([p.lat, p.lon], {
				radius,
				color,
				weight: 3,
				fillColor: fill,
				fillOpacity: 0.9
			});
			marker.bindTooltip(p.label, { direction: 'top', offset: [0, -8] });
			if (p.kind !== 'user' && onSelectPin) {
				marker.on('click', () => onSelectPin(p.id));
			}
			marker.addTo(layerGroup);
		}

		if (bounds.length === 1) {
			map.setView(bounds[0], 15, { animate: false });
		} else {
			map.fitBounds(L.latLngBounds(bounds), { padding: [28, 28], maxZoom: 15, animate: false });
		}
	}

	onMount(() => {
		if (!containerEl) return;
		const initial = pins[0] ? ([pins[0].lat, pins[0].lon] as [number, number]) : ([39.8283, -98.5795] as [number, number]);
		map = L.map(containerEl, {
			center: initial,
			zoom: pins.length > 0 ? 14 : 4,
			scrollWheelZoom: false
		});
		L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png', {
			maxZoom: 19,
			attribution: '© OpenStreetMap'
		}).addTo(map);
		layerGroup = L.layerGroup().addTo(map);

		if (interactive && onPickPoint) {
			map.on('click', (ev: L.LeafletMouseEvent) => {
				onPickPoint(Number(ev.latlng.lat.toFixed(6)), Number(ev.latlng.lng.toFixed(6)));
			});
		}
		renderPins(pins);
	});

	$effect(() => {
		renderPins(pins);
	});

	onDestroy(() => {
		if (map) {
			map.remove();
			map = null;
		}
	});
</script>

<div
	bind:this={containerEl}
	class="facility-map"
	style="height:{height};"
	aria-label="Storage facility map"
></div>

<style>
	.facility-map {
		width: 100%;
		border-radius: 10px;
		border: 1px solid var(--border);
		overflow: hidden;
		z-index: 1;
	}
</style>
