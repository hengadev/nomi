<script lang="ts">
	import { mode, toggleMode } from 'mode-watcher';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import Building2 from '@lucide/svelte/icons/building-2';
	import Briefcase from '@lucide/svelte/icons/briefcase';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Badge from '$lib/components/ui/badge/index.js';
	import {
		applicationStatusLabel,
		type ApplicationStatus,
		type JobApplicationSummary
	} from '$lib/api.js';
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

	function present(v: string): boolean {
		return v.trim().length > 0;
	}

	// The badge variant for a status: Hired reads as a success, Rejected as
	// destructive, Withdrawn as a neutral outline (the user stopping, not the
	// employer saying no), Drafted as a muted neutral, and the in-play statuses
	// (Applied, Interviewing) as the primary accent. Matches the application
	// detail page's statusVariant so the two never drift.
	function statusVariant(status: ApplicationStatus): Badge.BadgeVariant {
		switch (status) {
			case 'hired':
				return 'success';
			case 'rejected':
				return 'destructive';
			case 'withdrawn':
				return 'outline';
			case 'drafted':
				return 'secondary';
			default:
				// applied, interviewing — actively in play.
				return 'default';
		}
	}
</script>

<svelte:head>
	<title>Applications — Nomi</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pb-16">
	<header class="flex items-start justify-between gap-4">
		<div class="space-y-1">
			<p class="font-mono text-xs tracking-widest text-muted-foreground uppercase">Nomi</p>
			<h1 class="text-3xl font-semibold tracking-tight">Applications</h1>
			<p class="text-muted-foreground">
				Every job application you've committed to, most recently active first — a cross-offer
				worklist of where each one stands, from drafted through to an outcome.
			</p>
		</div>
		<div class="flex items-center gap-2">
			<div class="hidden items-center gap-2 sm:flex">
				<Button.Button variant="outline" size="sm" href="/jobs">Jobs</Button.Button>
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

	{#if data.applications.length === 0}
		<Card.Root>
			<Card.Content class="text-muted-foreground py-10 text-center text-sm">
				<p class="font-medium text-foreground">No applications yet.</p>
				<p class="mt-1">
					Once you commit to pursuing a job offer — picking a resume-variant and starting to draft —
					the application lands here so you can track it through to an outcome.
				</p>
				<div class="mt-4">
					<Button.Button size="sm" href="/jobs">Browse job offers</Button.Button>
				</div>
			</Card.Content>
		</Card.Root>
	{:else}
		<div class="space-y-3">
			{#each data.applications as app (app.id)}
				<a href={`/applications/${app.id}`} class="block focus:outline-none">
					<Card.Root
						class="transition-colors hover:border-border/80 focus-visible:ring-2 focus-visible:ring-ring"
					>
						<Card.Content
							class="flex flex-col gap-3 pt-4 sm:flex-row sm:items-start sm:justify-between"
						>
							<div class="min-w-0 space-y-1">
								<h2 class="text-base font-medium truncate">
									{app.title || 'Untitled role'}
								</h2>
								<p
									class="text-muted-foreground text-sm flex flex-wrap items-center gap-x-3 gap-y-0.5"
								>
									<span class="flex items-center gap-1.5">
										<Building2 class="size-3.5" />
										{present(app.company) ? app.company : 'Unknown company'}
									</span>
									<span class="flex items-center gap-1.5">
										<Briefcase class="size-3.5" />
										{app.variant}
									</span>
								</p>
								<p class="text-muted-foreground text-xs">
									Updated {formatDate(app.updatedAt)}
								</p>
							</div>
							<div class="flex shrink-0 flex-col items-start gap-2 sm:items-end">
								<Badge.Root variant={statusVariant(app.status)}>
									{applicationStatusLabel(app.status)}
								</Badge.Root>
								<span class="text-muted-foreground text-xs">
									for <a
										class="hover:underline"
										href={`/jobs/${app.jobOfferId}`}
										onclick={(e) => e.stopPropagation()}>job offer #{app.jobOfferId}</a
									>
								</span>
							</div>
						</Card.Content>
					</Card.Root>
				</a>
			{/each}
		</div>
	{/if}
</main>
