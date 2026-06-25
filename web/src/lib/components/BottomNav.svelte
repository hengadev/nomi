<script lang="ts">
	import { page } from '$app/state';
	import { navGroups, isGroupActive } from '$lib/nav.js';
</script>

<nav
	class="fixed inset-x-0 bottom-0 z-50 flex border-t border-border bg-background pb-[env(safe-area-inset-bottom)] sm:hidden"
	aria-label="Primary"
>
	{#each navGroups as group (group.label)}
		{@const active = isGroupActive(page.url.pathname, group)}
		<a
			href={group.defaultHref}
			aria-current={active ? 'page' : undefined}
			class="flex flex-1 flex-col items-center gap-1 py-2.5 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset {active
				? 'text-foreground'
				: 'text-muted-foreground'}"
		>
			<group.icon class="size-5" />
			{group.label}
		</a>
	{/each}
</nav>
