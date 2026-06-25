<script lang="ts">
	import { mode, toggleMode } from 'mode-watcher';
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import SubNav from '$lib/components/SubNav.svelte';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import Building2 from '@lucide/svelte/icons/building-2';
	import MapPin from '@lucide/svelte/icons/map-pin';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import Target from '@lucide/svelte/icons/target';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import Check from '@lucide/svelte/icons/check';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Badge from '$lib/components/ui/badge/index.js';
	import {
		runJobMatch,
		createJobApplication,
		fitLevelLabel,
		type JobOfferMatch,
		type FitLevel
	} from '$lib/api.js';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	// Live match list: seeded from the load's matches (read untracked so the
	// initial value is captured without a reactivity warning) and kept in sync as
	// the user runs Matches (most recent first). Older Matches are retained,
	// never discarded — consistent with how regenerations coexist elsewhere.
	let matches = $state<JobOfferMatch[]>(untrack(() => structuredClone(data.matches)));
	let submitting = $state(false);
	let error = $state<string | null>(null);
	let expanded = $state<Record<number, boolean>>({});
	// The Variant currently being committed (drafting its cover letter + building
	// its resume), by candidate id. Drives the per-row "Use this Variant"
	// spinner so the user sees which one is in flight. Fit level never blocks
	// this — any candidate can be chosen regardless of how it scored.
	let committing = $state<Record<number, boolean>>({});

	// The most recent Match is shown prominently; the rest are collapsed by
	// default and expandable.
	let latest = $derived(matches.length > 0 ? matches[0] : null);
	let older = $derived(matches.length > 1 ? matches.slice(1) : []);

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

	// A captured field counts as "present" when it has non-whitespace text.
	function present(v: string): boolean {
		return v.trim().length > 0;
	}

	// The badge variant for a fit level: Strong reads as a success, Moderate as
	// neutral, Weak as a muted caution. Fit is never a numeric score, so the
	// badge is a label, not a meter.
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

	function toggle(id: number) {
		expanded = { ...expanded, [id]: !expanded[id] };
	}

	async function onMatch() {
		error = null;
		submitting = true;
		try {
			const match = await runJobMatch(data.offer.id);
			// Prepend so the new (most recent) Match leads the list; earlier
			// Matches stay untouched below it.
			matches = [match, ...matches];
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
		} finally {
			submitting = false;
		}
	}

	// Committing to a Variant creates the Job Application: Nomi drafts the cover
	// letter and builds the resume PDF, then navigates to the application view.
	// Fit level is never consulted — a Weak fit is as usable as a Strong one.
	async function onUseVariant(variant: string, candidateId: number) {
		error = null;
		committing = { ...committing, [candidateId]: true };
		try {
			const application = await createJobApplication(data.offer.id, variant);
			await goto(`/applications/${application.id}`);
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
		} finally {
			committing = { ...committing, [candidateId]: false };
		}
	}
</script>

<svelte:head>
	<title>{data.offer.title || 'Job offer'} — Nomi</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pt-28 sm:pb-16">
	<SubNav />
	<header class="flex items-start justify-between gap-4">
		<div class="min-w-0 space-y-1">
			<p class="font-mono text-xs tracking-widest text-muted-foreground uppercase">Job offer</p>
			<h1 class="text-2xl font-semibold tracking-tight">
				{data.offer.title || 'Untitled role'}
			</h1>
			<p class="text-muted-foreground text-sm">
				<a class="hover:underline" href={data.offer.url} target="_blank" rel="noreferrer">
					{host(data.offer.url) || data.offer.url}
				</a>
				· captured {formatDate(data.offer.createdAt)}
			</p>
		</div>
		<Button.Button
			variant="outline"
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
	</header>

	<Card.Root>
		<Card.Content class="space-y-4 pt-4">
			<div class="flex flex-wrap items-center gap-x-6 gap-y-2 text-sm">
				<span class="flex items-center gap-2">
					<Building2 class="size-4 text-muted-foreground" />
					<span class={present(data.offer.company) ? '' : 'text-muted-foreground'}>
						{present(data.offer.company) ? data.offer.company : 'Unknown company'}
					</span>
				</span>
				<span class="flex items-center gap-2">
					<MapPin class="size-4 text-muted-foreground" />
					<span class={present(data.offer.location) ? '' : 'text-muted-foreground'}>
						{present(data.offer.location) ? data.offer.location : 'Unknown location'}
					</span>
				</span>
				<a
					class="ml-auto flex items-center gap-1.5 text-muted-foreground hover:text-foreground"
					href={data.offer.url}
					target="_blank"
					rel="noreferrer"
				>
					<ExternalLink class="size-4" /> Source
				</a>
			</div>

			<div class="space-y-2">
				<h2 class="text-xs tracking-wider text-muted-foreground font-mono uppercase">Description</h2>
				<p class="text-foreground text-sm leading-relaxed whitespace-pre-wrap">
					{present(data.offer.description) ? data.offer.description : 'No description captured.'}
				</p>
			</div>
		</Card.Content>
	</Card.Root>

	<section class="space-y-4">
		<div class="flex items-center justify-between gap-4">
			<div class="space-y-1">
				<h2 class="text-xs tracking-wider text-muted-foreground font-mono uppercase">
					Resume-variant match
				</h2>
				<p class="text-muted-foreground text-sm">
					{#if latest}
						Ranked against every resume-variant. Fit is qualitative — never a score.
					{:else}
						No match run yet.
					{/if}
				</p>
			</div>
			<Button.Button onclick={onMatch} disabled={submitting}>
				{#if submitting}
					<LoaderCircle class="size-4 animate-spin" /> Matching…
				{:else}
					<Target class="size-4" /> {latest ? 'Re-match' : 'Match'}
				{/if}
			</Button.Button>
		</div>

		{#if error}
			<div
				class="rounded-md border border-destructive/40 bg-destructive/10 p-3 text-destructive text-sm"
				role="alert"
			>
				{error}
			</div>
		{/if}

		{#if latest}
			<!-- Most recent Match: the primary ranked list. -->
			<Card.Root>
				<Card.Header>
					<Card.Description>
						Latest match · {formatDate(latest.createdAt)}
					</Card.Description>
				</Card.Header>
				<Card.Content class="space-y-3 pt-0">
					{#each latest.candidates as c (c.id)}
						<div class="flex flex-col gap-1.5 border-t border-border pt-3 first:border-0 first:pt-0">
							<div class="flex items-center justify-between gap-3">
								<span class="font-medium text-sm">
									<span class="text-muted-foreground mr-1.5 font-mono text-xs">#{c.rank}</span>
									{c.variant}
								</span>
								<Badge.Root variant={fitVariant(c.fitLevel)}>{fitLevelLabel(c.fitLevel)}</Badge.Root>
							</div>
							<p class="text-muted-foreground text-sm leading-relaxed">{c.rationale}</p>
							<div class="flex justify-end pt-0.5">
								<Button.Button
									size="sm"
									variant="secondary"
									disabled={submitting || committing[c.id]}
									onclick={() => onUseVariant(c.variant, c.id)}
								>
									{#if committing[c.id]}
										<LoaderCircle class="size-4 animate-spin" /> Drafting…
									{:else}
										<Check class="size-4" /> Use this variant
									{/if}
								</Button.Button>
							</div>
						</div>
					{/each}
				</Card.Content>
			</Card.Root>

			{#if older.length > 0}
				<!-- Older Matches: kept rather than discarded, collapsed by default. -->
				<div class="space-y-2">
					<p class="text-muted-foreground text-xs font-mono uppercase tracking-wider">
						{older.length} earlier match{older.length === 1 ? '' : 'es'}
					</p>
					{#each older as m (m.id)}
						<Card.Root>
							<button
								type="button"
								class="flex w-full items-center justify-between gap-3 px-6 py-4 text-left"
								onclick={() => toggle(m.id)}
								aria-expanded={expanded[m.id] ?? false}
							>
								<span class="text-sm">
									<span class="text-muted-foreground">{formatDate(m.createdAt)}</span>
									{#if m.candidates.length > 0}
										<span class="text-muted-foreground ml-2">
											top: {m.candidates[0].variant}
										</span>
									{/if}
								</span>
								<ChevronDown
									class={'size-4 text-muted-foreground transition-transform ' +
										(expanded[m.id] ? 'rotate-180' : '')}
								/>
							</button>
							{#if expanded[m.id]}
								<Card.Content class="space-y-3 border-t border-border pt-3 pb-6">
									{#each m.candidates as c (c.id)}
										<div class="flex flex-col gap-1.5">
											<div class="flex items-center justify-between gap-3">
												<span class="font-medium text-sm">
													<span class="text-muted-foreground mr-1.5 font-mono text-xs"
														>#{c.rank}</span
													>
													{c.variant}
												</span>
												<Badge.Root variant={fitVariant(c.fitLevel)}>
													{fitLevelLabel(c.fitLevel)}
												</Badge.Root>
											</div>
											<p class="text-muted-foreground text-sm leading-relaxed">{c.rationale}</p>
											<div class="flex justify-end pt-0.5">
												<Button.Button
													size="sm"
													variant="secondary"
													disabled={submitting || committing[c.id]}
													onclick={() => onUseVariant(c.variant, c.id)}
												>
													{#if committing[c.id]}
														<LoaderCircle class="size-4 animate-spin" /> Drafting…
													{:else}
														<Check class="size-4" /> Use this variant
													{/if}
												</Button.Button>
											</div>
										</div>
									{/each}
								</Card.Content>
							{/if}
						</Card.Root>
					{/each}
				</div>
			{/if}
		{:else if !error}
			<Card.Root>
				<Card.Content class="py-10 text-center">
					<p class="text-muted-foreground text-sm">
						Run a match to rank your resume-variants against this role.
					</p>
				</Card.Content>
			</Card.Root>
		{/if}
	</section>

	<footer class="mt-auto flex items-center gap-2 pt-8">
		<Button.Button variant="ghost" size="sm" href="/jobs">← All jobs</Button.Button>
		<Button.Button variant="ghost" size="sm" href="/jobs/new">Capture another</Button.Button>
	</footer>
</main>
