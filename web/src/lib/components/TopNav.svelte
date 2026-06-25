<script lang="ts">
	import { page } from '$app/state';
	import { navGroups, isGroupActive } from '$lib/nav.js';
</script>

<nav
	class="fixed inset-x-0 top-0 z-50 hidden border-b border-border bg-background/95 backdrop-blur sm:block"
	aria-label="Primary"
>
	<div class="relative mx-auto flex max-w-3xl items-center px-6 py-2.5">
		<a
			href="/"
			class="rounded-sm font-mono text-xs font-semibold tracking-widest uppercase focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background"
		>
			Nomi
		</a>
		<div class="pointer-events-none absolute inset-x-0 flex items-center justify-center gap-6">
			{#each navGroups as group (group.label)}
				{@const active = isGroupActive(page.url.pathname, group)}
				<a
					href={group.defaultHref}
					aria-current={active ? 'page' : undefined}
					class="pointer-events-auto rounded-sm text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background {active
						? 'text-foreground'
						: 'text-muted-foreground hover:text-foreground'}"
				>
					{group.label}
				</a>
			{/each}
		</div>
	</div>
</nav>
