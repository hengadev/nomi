<script lang="ts">
	// Content Inbox — every Post Suggestion still pending review, grouped by
	// Article. Each suggestion can be approved/rejected inline without leaving
	// the list: a resolved suggestion drops out immediately, and an Article whose
	// last pending suggestion is resolved disappears too. This is done
	// optimistically, by applying the server result to local state rather than
	// refetching — the same pattern the per-Article detail page uses. Editing a
	// suggestion's text still lives on that detail page, which each card links
	// into.
	import { mode, toggleMode } from 'mode-watcher';
	import { untrack } from 'svelte';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import Inbox from '@lucide/svelte/icons/inbox';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import {
		platformLabel,
		setSuggestionApproval,
		type Approval,
		type ContentInbox
	} from '$lib/api.js';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	// Local mutable copy of the loaded inbox. `data.inbox` is read-only
	// (SvelteKit owns it), so approve/reject are applied here and the UI
	// reflects the change immediately without a refetch. The initial value is
	// read untracked (the $effect below re-syncs on navigation), and it is
	// re-cloned whenever the route's data changes.
	let inbox = $state<ContentInbox>(untrack(() => structuredClone(data.inbox)));

	// Per-suggestion approval state: one approval change is in flight at a time,
	// keyed by the suggestion id so an error can be pinned to the card that
	// raised it (matching the per-Article detail page's pattern).
	let approvingId = $state<number | null>(null);
	let approvalError = $state<{ id: number; msg: string } | null>(null);

	// Keep the local copy in sync with loaded data on navigation. This effect
	// reads only `data.inbox`, so mutating `inbox` elsewhere does not loop.
	$effect(() => {
		inbox = structuredClone(data.inbox);
		approvalError = null;
	});

	function plural(n: number, singular: string): string {
		return `${n} ${singular}${n === 1 ? '' : 's'}`;
	}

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

	// Record a review decision on one suggestion. Approval is independent per
	// suggestion and never changes the body, and the inbox only ever carries
	// pending suggestions — so on success the suggestion is simply removed from
	// its Article's list (it is no longer pending), and an Article left with no
	// pending suggestions is dropped too, since an Article with no pending work
	// never appears in the inbox. On failure the item stays and the error is
	// pinned to its card. Mirrors setApproval on the per-Article detail page so
	// both surfaces persist the identical Approval value via the same endpoint.
	async function setApproval(articleId: number, suggestionId: number, approval: Approval) {
		if (approvingId !== null) return;
		approvingId = suggestionId;
		approvalError = null;
		try {
			await setSuggestionApproval(suggestionId, approval);
			const article = inbox.articles.find((a) => a.id === articleId);
			if (article) {
				article.suggestions = article.suggestions.filter((s) => s.id !== suggestionId);
				article.pendingCount = article.suggestions.length;
				if (article.suggestions.length === 0) {
					inbox.articles = inbox.articles.filter((a) => a.id !== articleId);
				}
			}
		} catch (err) {
			approvalError = {
				id: suggestionId,
				msg: err instanceof Error ? err.message : 'Failed to update'
			};
		} finally {
			approvingId = null;
		}
	}
</script>

<svelte:head>
	<title>Inbox — Nomi</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pb-16">
	<header class="flex items-start justify-between gap-4">
		<div class="space-y-1">
			<p
				class="flex items-center gap-1.5 font-mono text-xs tracking-widest text-muted-foreground uppercase"
			>
				<Inbox class="size-3.5" /> Nomi
			</p>
			<h1 class="text-3xl font-semibold tracking-tight">Inbox</h1>
			<p class="text-muted-foreground">
				Every Post Suggestion still pending review, across all articles, newest first.
			</p>
		</div>
		<div class="flex items-center gap-2">
			<div class="hidden items-center gap-2 sm:flex">
				<Button.Button variant="outline" size="sm" href="/ideas">Ideas</Button.Button>
				<Button.Button variant="outline" size="sm" href="/">New request</Button.Button>
				<Button.Button variant="outline" size="sm" href="/applications">Applications</Button.Button>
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

	{#if inbox.articles.length === 0}
		<Card.Root>
			<Card.Content class="text-muted-foreground py-10 text-center text-sm">
				<p class="font-medium text-foreground">Inbox zero.</p>
				<p class="mt-1">
					Every Post Suggestion has been reviewed. New pending suggestions will show up here.
				</p>
				<div class="mt-4">
					<Button.Button size="sm" href="/">Start a new request</Button.Button>
				</div>
			</Card.Content>
		</Card.Root>
	{:else}
		<div class="space-y-4">
			{#each inbox.articles as entry (entry.id)}
				<Card.Root>
					<Card.Header class="flex-row items-start justify-between gap-3">
						<div class="min-w-0 space-y-0.5">
							<Card.Title class="truncate text-base">
								{entry.title || 'Untitled article'}
							</Card.Title>
							<Card.Description class="truncate">{host(entry.url) || entry.url}</Card.Description>
						</div>
						<Badge variant="secondary" class="shrink-0">
							{plural(entry.pendingCount, 'pending')}
						</Badge>
					</Card.Header>
					<Card.Content class="space-y-2">
						{#each entry.suggestions as s (s.id)}
							<div class="space-y-2 rounded-lg border border-border/60 p-3">
								<div class="flex items-center gap-3">
									<Badge variant="outline" class="shrink-0">{platformLabel(s.platform)}</Badge>
									<p class="min-w-0 flex-1 truncate text-sm">{s.body}</p>
									<span class="text-muted-foreground shrink-0 text-xs">
										{formatDate(s.updatedAt)}
									</span>
									<div class="flex shrink-0 items-center gap-1">
										<Button.Button
											variant={s.approval === 'approved' ? 'default' : 'outline'}
											size="sm"
											onclick={() => setApproval(entry.id, s.id, 'approved')}
											disabled={approvingId !== null}>Approve</Button.Button
										>
										<Button.Button
											variant={s.approval === 'rejected' ? 'destructive' : 'outline'}
											size="sm"
											onclick={() => setApproval(entry.id, s.id, 'rejected')}
											disabled={approvingId !== null}>Reject</Button.Button
										>
									</div>
								</div>
								{#if approvalError?.id === s.id}
									<p class="text-destructive text-right text-xs" role="alert">
										{approvalError.msg}
									</p>
								{/if}
							</div>
						{/each}
					</Card.Content>
					<Card.Footer class="justify-end">
						<Button.Button variant="outline" size="sm" href={`/articles/${entry.id}`}
							>Open article</Button.Button
						>
					</Card.Footer>
				</Card.Root>
			{/each}
		</div>
	{/if}
</main>
