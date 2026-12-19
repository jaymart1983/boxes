<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';

	onMount(() => {
		goto('/?scan=1', { replaceState: true });
	});
</script>

<p class="muted">Opening scanner...</p>
