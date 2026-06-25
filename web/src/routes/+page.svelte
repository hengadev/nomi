<script lang="ts">
	// Home dashboard — a read-only glance across both capabilities. It belongs
	// to neither Job search nor Content, so it carries no SubNav and never adds
	// a concept shared between them: just two independent counts, each linking
	// out to where the underlying work actually happens.
	import { mode, toggleMode } from 'mode-watcher';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import Briefcase from '@lucide/svelte/icons/briefcase';
	import Lightbulb from '@lucide/svelte/icons/lightbulb';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	function plural(n: number, singular: string): string {
		return `${n} ${singular}${n === 1 ? '' : 's'}`;
	}

	let openApplications = $derived(
		data.applications?.filter((a) => !['hired', 'rejected', 'withdrawn'].includes(a.status))
			.length ?? null
	);
	let unmatchedOffers = $derived(data.jobOffers?.filter((o) => !o.matched).length ?? null);
	let pendingSuggestions = $derived(
		data.inbox?.articles.reduce((sum, a) => sum + a.pendingCount, 0) ?? null
	);
</script>

<svelte:head>
	<title>Nomi</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pt-28 sm:pb-16">
	<header class="flex items-start justify-between gap-4">
		<div class="space-y-1">
			<p class="font-mono text-xs tracking-widest text-muted-foreground uppercase">Nomi</p>
			<h1 class="text-3xl font-semibold tracking-tight">Overview</h1>
			<p class="text-muted-foreground">A glance at what's open across Job search and Content.</p>
		</div>
		<div class="flex items-center gap-2">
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

	<div class="grid gap-4 sm:grid-cols-2">
		<Card.Root>
			<Card.Header>
				<Card.Title class="flex items-center gap-1.5">
					<Briefcase class="size-4 text-muted-foreground" /> Job search
				</Card.Title>
			</Card.Header>
			<Card.Content class="space-y-1 text-sm">
				{#if data.jobSearchError}
					<p class="text-destructive">Unable to load job search data.</p>
				{:else if openApplications === 0 && unmatchedOffers === 0}
					<p class="text-muted-foreground">No open applications or unmatched offers.</p>
				{:else}
					{#if openApplications! > 0}
						<p>{plural(openApplications!, 'application')} in play</p>
					{/if}
					{#if unmatchedOffers! > 0}
						<p class="text-muted-foreground">
							{plural(unmatchedOffers!, 'offer')} awaiting a match
						</p>
					{/if}
				{/if}
			</Card.Content>
			<Card.Footer>
				<Button.Button variant="outline" size="sm" href="/jobs">Open Job search</Button.Button>
			</Card.Footer>
		</Card.Root>

		<Card.Root>
			<Card.Header>
				<Card.Title class="flex items-center gap-1.5">
					<Lightbulb class="size-4 text-muted-foreground" /> Content
				</Card.Title>
			</Card.Header>
			<Card.Content class="space-y-1 text-sm">
				{#if data.contentError}
					<p class="text-destructive">Unable to load content data.</p>
				{:else if pendingSuggestions === 0}
					<p class="text-muted-foreground">Inbox is clear.</p>
				{:else}
					<p>{plural(pendingSuggestions!, 'suggestion')} awaiting review</p>
				{/if}
			</Card.Content>
			<Card.Footer>
				<Button.Button variant="outline" size="sm" href="/new">Open Content</Button.Button>
			</Card.Footer>
		</Card.Root>
	</div>
</main>
