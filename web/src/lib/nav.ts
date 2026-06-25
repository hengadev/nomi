import Briefcase from '@lucide/svelte/icons/briefcase';
import Lightbulb from '@lucide/svelte/icons/lightbulb';

export type NavItem = { href: string; label: string };
export type NavGroup = {
	label: string;
	icon: typeof Briefcase;
	defaultHref: string;
	items: NavItem[];
};

export const navGroups: NavGroup[] = [
	{
		label: 'Job search',
		icon: Briefcase,
		defaultHref: '/jobs',
		items: [
			{ href: '/jobs', label: 'Jobs' },
			{ href: '/applications', label: 'Applications' }
		]
	},
	{
		label: 'Content',
		icon: Lightbulb,
		defaultHref: '/new',
		items: [
			{ href: '/new', label: 'New' },
			{ href: '/ideas', label: 'Ideas' },
			{ href: '/inbox', label: 'Inbox' },
			{ href: '/articles', label: 'History' }
		]
	}
];

export function isItemActive(pathname: string, href: string): boolean {
	return href === '/' ? pathname === '/' : pathname.startsWith(href);
}

export function isGroupActive(pathname: string, group: NavGroup): boolean {
	return group.items.some((item) => isItemActive(pathname, item.href));
}
