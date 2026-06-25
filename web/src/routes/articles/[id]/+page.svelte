<script lang="ts">
	import { mode, toggleMode } from 'mode-watcher';
	import { invalidateAll } from '$app/navigation';
	import SubNav from '$lib/components/SubNav.svelte';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Textarea from '$lib/components/ui/textarea/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import * as Label from '$lib/components/ui/label/index.js';
	import * as Checkbox from '$lib/components/ui/checkbox/index.js';
	import {
		PLATFORMS,
		platformLabel,
		regenerateSuggestions,
		setSuggestionApproval,
		updateSuggestionText,
		type Approval,
		type ArticleDetail,
		type Platform,
		type Suggestion
	} from '$lib/api.js';
	import type { PageProps } from './$types';
	import { untrack } from 'svelte';

	let { data }: PageProps = $props();

	// Local mutable copy of the loaded detail. `data.detail` is read-only
	// (SvelteKit owns it), so edits are applied here and the UI reflects a save
	// immediately without a refetch. The initial value is read untracked (the
	// $effect below re-syncs on navigation), and it is re-cloned whenever the
	// route's data changes (e.g. navigating to another article).
	let detail = $state<ArticleDetail>(untrack(() => structuredClone(data.detail)));

	// Per-page edit state: only one suggestion is edited at a time.
	let editingId = $state<number | null>(null);
	let draft = $state('');
	let saving = $state(false);
	let errorMsg = $state<string | null>(null);

	// Per-page approval state: one approval change is in flight at a time, keyed
	// by the suggestion id so an error can be pinned to the card that raised it.
	let approvingId = $state<number | null>(null);
	let approvalError = $state<{ id: number; msg: string } | null>(null);

	// Regeneration state. Defaults to every platform checked, so the common case
	// (regenerate everything) is one click and scoping to a subset is an uncheck.
	let regenPlatforms = $state<Set<Platform>>(new Set(PLATFORMS.map((p) => p.value)));
	let regenerating = $state(false);
	let regenError = $state<string | null>(null);

	// Keep the local copy in sync with loaded data on navigation. This effect
	// reads only `data.detail`, so mutating `detail` elsewhere does not loop.
	$effect(() => {
		detail = structuredClone(data.detail);
		editingId = null;
		draft = '';
		errorMsg = null;
		approvalError = null;
		regenError = null;
	});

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

	function approvalVariant(a: Approval): 'secondary' | 'success' | 'destructive' {
		switch (a) {
			case 'approved':
				return 'success';
			case 'rejected':
				return 'destructive';
			default:
				return 'secondary';
		}
	}

	// Group one request's suggestions by platform, preserving platform order
	// from the request's target list, then any platforms that appear but weren't
	// targeted.
	function groupByPlatform(
		platforms: Platform[],
		suggestions: Suggestion[]
	): { platform: Platform; items: Suggestion[] }[] {
		const buckets = new Map<Platform, Suggestion[]>();
		for (const s of suggestions) {
			buckets.set(s.platform, [...(buckets.get(s.platform) ?? []), s]);
		}
		const ordered = [...new Set<Platform>([...platforms, ...buckets.keys()])];
		return ordered
			.map((p) => ({ platform: p, items: buckets.get(p) ?? [] }))
			.filter((g) => g.items.length > 0);
	}

	function startEdit(s: Suggestion) {
		editingId = s.id;
		draft = s.body;
		errorMsg = null;
	}

	function cancelEdit() {
		editingId = null;
		draft = '';
		errorMsg = null;
	}

	async function saveEdit(requestId: number, s: Suggestion) {
		if (saving) return;
		saving = true;
		errorMsg = null;
		try {
			const updated = await updateSuggestionText(s.id, draft);
			// Apply the server result to local state so body + approval reset
			// (always pending after an edit) show up immediately.
			const req = detail.requests.find((r) => r.id === requestId);
			if (req) {
				const idx = req.suggestions.findIndex((x) => x.id === s.id);
				if (idx >= 0) req.suggestions[idx] = updated;
			}
			editingId = null;
			draft = '';
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to save';
		} finally {
			saving = false;
		}
	}

	// Record a review decision on one suggestion. Approval is independent per
	// suggestion and never changes the body, so we just splice the server result
	// back into local state — the status pill (Badge) updates immediately.
	async function setApproval(requestId: number, s: Suggestion, approval: Approval) {
		if (approvingId !== null) return;
		approvingId = s.id;
		approvalError = null;
		try {
			const updated = await setSuggestionApproval(s.id, approval);
			const req = detail.requests.find((r) => r.id === requestId);
			if (req) {
				const idx = req.suggestions.findIndex((x) => x.id === s.id);
				if (idx >= 0) req.suggestions[idx] = updated;
			}
		} catch (err) {
			approvalError = { id: s.id, msg: err instanceof Error ? err.message : 'Failed to update' };
		} finally {
			approvingId = null;
		}
	}

	function toggleRegenPlatform(p: Platform) {
		const next = new Set(regenPlatforms);
		if (next.has(p)) next.delete(p);
		else next.add(p);
		regenPlatforms = next;
	}

	// Regenerate creates a new Content Generation Request against THIS article,
	// scoped to the chosen platforms. Earlier requests are untouched, so after a
	// successful regeneration we invalidate to re-run the load function and
	// re-render with the new request group slotted in alongside the old ones.
	async function onRegenerate() {
		if (regenerating) return;
		regenError = null;
		if (regenPlatforms.size === 0) {
			regenError = 'Pick at least one platform to regenerate.';
			return;
		}
		regenerating = true;
		try {
			await regenerateSuggestions({
				articleId: detail.article.id,
				platforms: [...regenPlatforms]
			});
			await invalidateAll();
		} catch (err) {
			regenError = err instanceof Error ? err.message : 'Failed to regenerate';
		} finally {
			regenerating = false;
		}
	}

	// Ordinal label (1st, 2nd, 3rd, …) so multiple requests on one article are
	// visually distinguished — e.g. the second is clearly a regeneration.
	function ordinal(n: number): string {
		const suffixes = ['th', 'st', 'nd', 'rd'];
		const v = n % 100;
		return n + (suffixes[(v - 20) % 10] ?? suffixes[v] ?? suffixes[0]);
	}
</script>

<svelte:head>
	<title>{data.detail.article.title || 'Article'} — Nomi</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pt-28 sm:pb-16">
	<SubNav />
	<header class="flex items-start justify-between gap-4">
		<div class="space-y-1">
			<p class="font-mono text-xs tracking-widest text-muted-foreground uppercase">Article</p>
			<h1 class="text-2xl font-semibold tracking-tight">
				{detail.article.title || 'Untitled article'}
			</h1>
			<p class="text-muted-foreground text-sm">
				<a class="hover:underline" href={detail.article.url} target="_blank" rel="noreferrer">
					{detail.article.url}
				</a>
				· added {formatDate(detail.article.createdAt)}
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

	{#if detail.requests.length === 0}
		<Card.Root>
			<Card.Content class="text-muted-foreground py-6 text-sm">
				No generation requests yet for this article.
			</Card.Content>
		</Card.Root>
	{:else}
		<div class="space-y-8">
			{#each detail.requests as req, i (req.id)}
				{@const grouped = groupByPlatform(req.platforms, req.suggestions)}
				<section class="space-y-3">
					<div class="flex flex-wrap items-center gap-2">
						<h2 class="text-sm font-medium">
							Request #{req.id}
							{#if detail.requests.length > 1}
								<span class="text-muted-foreground"
									>· {ordinal(i + 1)} of {detail.requests.length}</span
								>
							{/if}
							<span class="text-muted-foreground">· {formatDate(req.createdAt)}</span>
						</h2>
						{#each req.platforms as p (p)}
							<Badge variant="outline">{platformLabel(p)}</Badge>
						{/each}
					</div>

					{#each grouped as group (group.platform)}
						<div class="space-y-2">
							<div class="flex items-center gap-2">
								<h3 class="text-xs tracking-wider text-muted-foreground font-mono uppercase">
									{platformLabel(group.platform)}
								</h3>
								<span class="text-muted-foreground text-xs">
									· {group.items.length} candidate{group.items.length === 1 ? '' : 's'}
								</span>
							</div>

							<div class="grid gap-3">
								{#each group.items as s (s.id)}
									<Card.Root size="sm">
										<Card.Content class="space-y-3 pt-3">
											<div class="flex items-start justify-between gap-3">
												<div class="min-w-0 flex-1">
													{#if editingId === s.id}
														<Textarea.Textarea
															bind:value={draft}
															rows={5}
															autocomplete="off"
															spellcheck="true"
															disabled={saving}
														/>
													{:else}
														<p class="text-foreground text-sm leading-relaxed whitespace-pre-wrap">
															{s.body}
														</p>
													{/if}
												</div>
												<Badge variant={approvalVariant(s.approval)} class="shrink-0 capitalize">
													{s.approval}
												</Badge>
											</div>

											{#if editingId === s.id}
												{#if errorMsg}
													<p class="text-destructive text-xs" role="alert">{errorMsg}</p>
												{/if}
												<div class="flex items-center justify-end gap-2">
													<span class="text-muted-foreground text-xs">
														Saving resets approval to pending.
													</span>
													<Button.Button
														variant="ghost"
														size="sm"
														onclick={cancelEdit}
														disabled={saving}>Cancel</Button.Button
													>
													<Button.Button
														size="sm"
														onclick={() => saveEdit(req.id, s)}
														disabled={saving}
													>
														{#if saving}Saving…{:else}Save{/if}
													</Button.Button>
												</div>
											{:else}
												<div class="flex items-center justify-between gap-2">
													<div class="flex items-center gap-1">
														<Button.Button
															variant={s.approval === 'approved' ? 'default' : 'outline'}
															size="sm"
															onclick={() => setApproval(req.id, s, 'approved')}
															disabled={approvingId !== null}>Approve</Button.Button
														>
														<Button.Button
															variant={s.approval === 'rejected' ? 'destructive' : 'outline'}
															size="sm"
															onclick={() => setApproval(req.id, s, 'rejected')}
															disabled={approvingId !== null}>Reject</Button.Button
														>
													</div>
													<Button.Button variant="ghost" size="sm" onclick={() => startEdit(s)}
														>Edit</Button.Button
													>
												</div>
												{#if approvalError?.id === s.id}
													<p class="text-destructive text-right text-xs" role="alert">
														{approvalError.msg}
													</p>
												{/if}
											{/if}
										</Card.Content>
									</Card.Root>
								{/each}
							</div>
						</div>
					{/each}
				</section>
			{/each}
		</div>
	{/if}

	<Card.Root>
		<Card.Header>
			<Card.Title>Regenerate</Card.Title>
			<Card.Description>
				Create a new request against this article for more candidates. Pick a subset of platforms —
				earlier suggestions stay exactly as they are, including their approval status.
			</Card.Description>
		</Card.Header>
		<Card.Content class="space-y-4">
			<div class="flex flex-wrap gap-4">
				{#each PLATFORMS as p (p.value)}
					<Label.Root for={`regen-${p.value}`} class="flex-row items-center gap-2">
						<Checkbox.Checkbox
							id={`regen-${p.value}`}
							checked={regenPlatforms.has(p.value)}
							onchange={() => toggleRegenPlatform(p.value)}
							disabled={regenerating}
						/>
						<span>{p.label}</span>
					</Label.Root>
				{/each}
			</div>
			{#if regenError}
				<p class="text-destructive text-sm" role="alert">{regenError}</p>
			{/if}
		</Card.Content>
		<Card.Footer class="justify-between gap-3">
			<p class="text-muted-foreground text-xs">
				Requires a running Ollama instance. A failed regeneration leaves nothing saved.
			</p>
			<Button.Button onclick={onRegenerate} disabled={regenerating}>
				{#if regenerating}Generating…{:else}Regenerate selected{/if}
			</Button.Button>
		</Card.Footer>
	</Card.Root>

	<footer class="mt-auto flex items-center gap-2 pt-8">
		<Button.Button variant="ghost" size="sm" href="/">← New request</Button.Button>
		<Button.Button variant="ghost" size="sm" href="/ideas">Ideas</Button.Button>
		<Button.Button variant="ghost" size="sm" href="/inbox">Inbox</Button.Button>
		<Button.Button variant="ghost" size="sm" href="/articles">History</Button.Button>
	</footer>
</main>
