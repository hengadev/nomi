<script lang="ts">
	// Ideas — a disposable, regenerate-anytime batch of Content Suggestions:
	// topics, hooks, angles, and questions to consider writing about next,
	// generated with no Article input (pure pre-writing inspiration). Per
	// CONTEXT.md nothing here is persisted — each "Surprise me" requests a fresh
	// batch and Nomi keeps no record of it.
	//
	// Each suggestion carries a type discriminant (topic/hook/angle/question) and
	// is grouped into a four-column grid: Topic / Hook / Angle / Question. A
	// type with no ideas in the current batch shows its empty-state line rather
	// than a missing column, so the four-column structure stays stable across
	// regenerations. "Surprise me" replaces all four columns at once.
	import { onMount } from 'svelte';
	import { mode, toggleMode } from 'mode-watcher';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import Lightbulb from '@lucide/svelte/icons/lightbulb';
	import WandSparkles from '@lucide/svelte/icons/wand-sparkles';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import {
		generateContentSuggestions,
		SUGGESTION_TYPES,
		suggestionTypeLabel,
		type ContentSuggestion,
		type SuggestionType
	} from '$lib/api.js';

	let ideas = $state<ContentSuggestion[]>([]);
	let loading = $state(false);
	let error = $state<string | null>(null);

	onMount(() => {
		void refresh();
	});

	// The ideas of one type, for one column. Returns an empty array (not null)
	// when no idea of that type was produced this round, so the column renders
	// its empty-state line rather than disappearing.
	function byType(type: SuggestionType): ContentSuggestion[] {
		return ideas.filter((idea) => idea.type === type);
	}

	// Request a fresh batch. The previous batch is replaced ONLY on success, so
	// a failed generation (Ollama down, malformed output) surfaces the error
	// while leaving whatever was already on screen visible — the page never
	// blanks to cover a transient failure.
	async function refresh() {
		loading = true;
		error = null;
		try {
			const batch = await generateContentSuggestions();
			ideas = batch.suggestions;
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to generate ideas.';
		} finally {
			loading = false;
		}
	}
</script>

<svelte:head>
	<title>Ideas — Nomi</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pb-16">
	<header class="flex items-start justify-between gap-4">
		<div class="space-y-1">
			<p
				class="flex items-center gap-1.5 font-mono text-xs tracking-widest text-muted-foreground uppercase"
			>
				<Lightbulb class="size-3.5" /> Nomi
			</p>
			<h1 class="text-3xl font-semibold tracking-tight">Ideas</h1>
			<p class="text-muted-foreground">
				Topics, hooks, angles, and questions to consider writing about next — disposable, no article
				required.
			</p>
		</div>
		<div class="flex items-center gap-2">
			<div class="hidden items-center gap-2 sm:flex">
				<Button.Button variant="outline" size="sm" href="/">New request</Button.Button>
				<Button.Button variant="outline" size="sm" href="/applications">Applications</Button.Button>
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

	<div class="space-y-4">
		<div class="flex items-center justify-between gap-3">
			<p class="text-muted-foreground text-sm">
				{#if loading}Generating fresh ideas…{:else}Fresh ideas — nothing saved.{/if}
			</p>
			<Button.Button onclick={refresh} disabled={loading}>
				<WandSparkles class="size-4" />
				{#if loading}Surprising…{:else}Surprise me{/if}
			</Button.Button>
		</div>

		{#if error}
			<div
				class="rounded-md border border-destructive/40 bg-destructive/10 p-3 text-destructive text-sm"
				role="alert"
			>
				<div class="flex items-center justify-between gap-3">
					<span>{error}</span>
					<Button.Button variant="outline" size="sm" onclick={refresh} disabled={loading}
						>Try again</Button.Button
					>
				</div>
				{#if ideas.length > 0}
					<p class="mt-1 text-xs">Showing the previous batch below.</p>
				{/if}
			</div>
		{/if}

		{#if ideas.length > 0}
			<div class="grid gap-3 sm:grid-cols-2">
				{#each SUGGESTION_TYPES as type (type)}
					<Card.Root size="sm">
						<Card.Header>
							<Card.Title class="text-sm">{suggestionTypeLabel(type)}s</Card.Title>
						</Card.Header>
						<Card.Content class="space-y-2 pt-1">
							{#each byType(type) as idea (idea.id)}
								<p
									class="text-foreground rounded-lg border border-border/60 p-2 text-sm leading-relaxed"
								>
									{idea.text}
								</p>
							{/each}
							{#if byType(type).length === 0}
								<p class="text-muted-foreground text-xs">No {type} this round.</p>
							{/if}
						</Card.Content>
					</Card.Root>
				{/each}
			</div>
		{:else if loading}
			<Card.Root>
				<Card.Content class="text-muted-foreground py-10 text-center text-sm">
					Thinking up ideas…
				</Card.Content>
			</Card.Root>
		{/if}
	</div>
</main>
