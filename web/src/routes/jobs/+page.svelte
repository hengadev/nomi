<script lang="ts">
	import { mode, toggleMode } from 'mode-watcher';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import Building2 from '@lucide/svelte/icons/building-2';
	import MapPin from '@lucide/svelte/icons/map-pin';
	import Plus from '@lucide/svelte/icons/plus';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Badge from '$lib/components/ui/badge/index.js';
	import { fitLevelLabel, type FitLevel, type JobOfferSummary } from '$lib/api.js';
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

	function present(v: string): boolean {
		return v.trim().length > 0;
	}

	// The badge variant for a top fit level: Strong reads as a success, Moderate
	// as neutral, Weak as a muted caution. Fit is never a numeric score, so the
	// badge is a label, not a meter. Matches the detail page's fitVariant.
	function fitVariant(level: FitLevel): Badge.BadgeVariant {
		switch (level) {
			case 'strong':
				return 'success';
			case 'moderate':
				return 'secondary';
			case 'weak':
				return 'outline';
		}
	}
</script>

<svelte:head>
	<title>Jobs — Nomi</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pb-16">
	<header class="flex items-start justify-between gap-4">
		<div class="space-y-1">
			<p class="font-mono text-xs tracking-widest text-muted-foreground uppercase">Nomi</p>
			<h1 class="text-3xl font-semibold tracking-tight">Jobs</h1>
			<p class="text-muted-foreground">
				Every job offer you've captured. Browse what's here regardless of commitment — an offer can
				sit unreviewed or be matched without ever becoming an application.
			</p>
		</div>
		<div class="flex items-center gap-2">
			<div class="hidden items-center gap-2 sm:flex">
				<Button.Button variant="outline" size="sm" href="/">New request</Button.Button>
				<Button.Button variant="outline" size="sm" href="/applications">Applications</Button.Button>
				<Button.Button variant="outline" size="sm" href="/ideas">Ideas</Button.Button>
				<Button.Button variant="outline" size="sm" href="/inbox">Inbox</Button.Button>
				<Button.Button variant="outline" size="sm" href="/articles">History</Button.Button>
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

	<div class="flex justify-end">
		<Button.Button size="sm" href="/jobs/new"><Plus class="size-4" /> Capture a job offer</Button.Button>
	</div>

	{#if data.jobOffers.length === 0}
		<Card.Root>
			<Card.Content class="text-muted-foreground py-10 text-center text-sm">
				<p class="font-medium text-foreground">No job offers yet.</p>
				<p class="mt-1">
					Capture a job posting by pasting its URL — it'll show up here, ready to match against your
					resume-variants.
				</p>
				<div class="mt-4">
					<Button.Button size="sm" href="/jobs/new">Capture a job offer</Button.Button>
				</div>
			</Card.Content>
		</Card.Root>
	{:else}
		<div class="space-y-3">
			{#each data.jobOffers as offer (offer.id)}
				<a href={`/jobs/${offer.id}`} class="block focus:outline-none">
					<Card.Root
						class="transition-colors hover:border-border/80 focus-visible:ring-2 focus-visible:ring-ring"
					>
						<Card.Content
							class="flex flex-col gap-3 pt-4 sm:flex-row sm:items-start sm:justify-between"
						>
							<div class="min-w-0 space-y-1">
								<h2 class="text-base font-medium truncate">
									{offer.title || 'Untitled role'}
								</h2>
								<p class="text-muted-foreground text-sm flex flex-wrap items-center gap-x-3 gap-y-0.5">
									<span class="flex items-center gap-1.5">
										<Building2 class="size-3.5" />
										{present(offer.company) ? offer.company : 'Unknown company'}
									</span>
									<span class="flex items-center gap-1.5">
										<MapPin class="size-3.5" />
										{present(offer.location) ? offer.location : 'Unknown location'}
									</span>
								</p>
								<p class="text-muted-foreground text-xs truncate">{host(offer.url) || offer.url}</p>
								<p class="text-muted-foreground text-xs">Captured {formatDate(offer.createdAt)}</p>
							</div>
							<div class="flex shrink-0 flex-col items-start gap-2 sm:items-end">
								{#if offer.matched}
									<Badge.Root variant={fitVariant(offer.topFitLevel!)}>
										Top: {fitLevelLabel(offer.topFitLevel!)}
									</Badge.Root>
									<span class="text-muted-foreground text-xs">{offer.topVariant}</span>
								{:else}
									<Badge.Root variant="outline">No match yet</Badge.Root>
								{/if}
							</div>
						</Card.Content>
					</Card.Root>
				</a>
			{/each}
		</div>
	{/if}
</main>
