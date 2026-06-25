<script lang="ts">
	import { page } from '$app/state';
	import SquarePen from '@lucide/svelte/icons/square-pen';
	import Lightbulb from '@lucide/svelte/icons/lightbulb';
	import Inbox from '@lucide/svelte/icons/inbox';
	import History from '@lucide/svelte/icons/history';
	import Briefcase from '@lucide/svelte/icons/briefcase';
	import ClipboardList from '@lucide/svelte/icons/clipboard-list';

	const tabs = [
		{ href: '/', label: 'New', icon: SquarePen },
		{ href: '/jobs', label: 'Jobs', icon: Briefcase },
		{ href: '/applications', label: 'Applications', icon: ClipboardList },
		{ href: '/ideas', label: 'Ideas', icon: Lightbulb },
		{ href: '/inbox', label: 'Inbox', icon: Inbox },
		{ href: '/articles', label: 'History', icon: History }
	];

	function isActive(href: string): boolean {
		return href === '/' ? page.url.pathname === '/' : page.url.pathname.startsWith(href);
	}
</script>

<nav
	class="fixed inset-x-0 bottom-0 z-50 flex border-t border-border bg-background pb-[env(safe-area-inset-bottom)] sm:hidden"
	aria-label="Primary"
>
	{#each tabs as tab (tab.href)}
		{@const active = isActive(tab.href)}
		<a
			href={tab.href}
			aria-current={active ? 'page' : undefined}
			class="flex flex-1 flex-col items-center gap-1 py-2.5 text-xs font-medium {active
				? 'text-primary'
				: 'text-muted-foreground'}"
		>
			<tab.icon class="size-5" />
			{tab.label}
		</a>
	{/each}
</nav>
