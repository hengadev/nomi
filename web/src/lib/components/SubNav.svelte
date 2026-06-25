<script lang="ts">
	import { page } from '$app/state';
	import { navGroups, isItemActive, isGroupActive } from '$lib/nav.js';

	const activeGroup = $derived(
		navGroups.find((g) => isGroupActive(page.url.pathname, g)) ?? navGroups[1]
	);
</script>

<div class="flex gap-5 overflow-x-auto border-b border-border" aria-label="Section">
	{#each activeGroup.items as item (item.href)}
		{@const active = isItemActive(page.url.pathname, item.href)}
		<a
			href={item.href}
			aria-current={active ? 'page' : undefined}
			class="-mb-px shrink-0 border-b-2 py-2 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset {active
				? 'border-foreground text-foreground'
				: 'border-transparent text-muted-foreground hover:text-foreground'}"
		>
			{item.label}
		</a>
	{/each}
</div>
