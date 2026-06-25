<script lang="ts">
	import { mode, toggleMode } from 'mode-watcher';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import { platformLabel, type ArticleSummary } from '$lib/api.js';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	function formatDate(iso: string): string {
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return iso;
		return d.toLocaleString(undefined, {
			year: 'numeric',
			month: 'short',
			day: 'numeric',
			hour: '2-digit',
			minute: '2-digit'
		});
	}

	function host(url: string): string {
		try {
			return new URL(url).host;
		} catch {
			return url;
		}
	}
</script>

<svelte:head>
	<title>History — Nomi</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pb-16">
	<header class="flex items-start justify-between gap-4">
		<div class="space-y-1">
			<p class="font-mono text-xs tracking-widest text-muted-foreground uppercase">Nomi</p>
			<h1 class="text-3xl font-semibold tracking-tight">History</h1>
			<p class="text-muted-foreground">
				Every article you've run through Nomi. An article appears once no matter how many requests
				it has — regenerations roll up into the same row.
			</p>
		</div>
		<div class="flex items-center gap-2">
			<div class="hidden items-center gap-2 sm:flex">
				<Button.Button variant="outline" size="sm" href="/">New request</Button.Button>
				<Button.Button variant="outline" size="sm" href="/applications">Applications</Button.Button>
				<Button.Button variant="outline" size="sm" href="/ideas">Ideas</Button.Button>
				<Button.Button variant="outline" size="sm" href="/inbox">Inbox</Button.Button>
			</div>
			<Button.Button
				variant="ghost"
				size="icon-sm"
				onclick={toggleMode}
				aria-label={mode.current === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'}
			>
				{#if mode.current === 'dark'}
					<Sun class="size-4" />
				{:else}
					<Moon class="size-4" />
				{/if}
			</Button.Button>
		</div>
	</header>

	{#if data.history.articles.length === 0}
		<Card.Root>
			<Card.Content class="text-muted-foreground py-10 text-center text-sm">
				<p class="font-medium text-foreground">No history yet.</p>
				<p class="mt-1">
					Generate suggestions for an article and it'll show up here, grouped by URL.
				</p>
				<div class="mt-4">
					<Button.Button size="sm" href="/">Start a new request</Button.Button>
				</div>
			</Card.Content>
		</Card.Root>
	{:else}
		<div class="space-y-3">
			{#each data.history.articles as entry (entry.id)}
				<a href={`/articles/${entry.id}`} class="block focus:outline-none">
					<Card.Root
						class="transition-colors hover:border-border/80 focus-visible:ring-2 focus-visible:ring-ring"
					>
						<Card.Content
							class="flex flex-col gap-3 pt-4 sm:flex-row sm:items-start sm:justify-between"
						>
							<div class="min-w-0 space-y-1">
								<h2 class="text-base font-medium truncate">
									{entry.title || 'Untitled article'}
								</h2>
								<p class="text-muted-foreground text-sm truncate">
									{host(entry.url) || entry.url}
								</p>
								<p class="text-muted-foreground text-xs">
									Last activity {formatDate(entry.lastActivityAt)}
								</p>
							</div>
							<div class="flex shrink-0 flex-col items-start gap-2 sm:items-end">
								<div class="flex flex-wrap gap-1.5">
									{#each entry.platforms as p (p)}
										<Badge variant="outline">{platformLabel(p)}</Badge>
									{/each}
								</div>
								<div class="text-muted-foreground text-xs">
									<span>{entry.requestCount} request{entry.requestCount === 1 ? '' : 's'}</span>
									·
									<span
										>{entry.suggestionTotal} suggestion{entry.suggestionTotal === 1
											? ''
											: 's'}</span
									>
									{#if entry.approvedCount > 0}
										· <span class="text-foreground font-medium">{entry.approvedCount} approved</span
										>
									{/if}
								</div>
							</div>
						</Card.Content>
					</Card.Root>
				</a>
			{/each}
		</div>
	{/if}
</main>
