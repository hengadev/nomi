<script lang="ts">
	import { mode, toggleMode } from 'mode-watcher';
	import { goto } from '$app/navigation';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Input from '$lib/components/ui/input/index.js';
	import * as Textarea from '$lib/components/ui/textarea/index.js';
	import * as Label from '$lib/components/ui/label/index.js';
	import * as Checkbox from '$lib/components/ui/checkbox/index.js';
	import { PLATFORMS, createGenerationRequest, type Platform } from '$lib/api.js';

	let url = $state('');
	let content = $state('');
	let platforms = $state<Set<Platform>>(new Set());
	let submitting = $state(false);
	let error = $state<string | null>(null);

	function togglePlatform(p: Platform) {
		const next = new Set(platforms);
		if (next.has(p)) next.delete(p);
		else next.add(p);
		platforms = next;
	}

	async function onSubmit(event: SubmitEvent) {
		event.preventDefault();
		error = null;

		if (!url.trim()) {
			error = 'Article URL is required.';
			return;
		}
		if (!content.trim()) {
			error = 'Article text is required.';
			return;
		}
		if (platforms.size === 0) {
			error = 'Pick at least one platform.';
			return;
		}

		submitting = true;
		try {
			const result = await createGenerationRequest({
				articleUrl: url.trim(),
				articleContent: content,
				platforms: [...platforms]
			});
			await goto(`/articles/${result.articleId}`);
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
		} finally {
			submitting = false;
		}
	}
</script>

<svelte:head>
	<title>Nomi — New request</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pb-16">
	<header class="flex items-start justify-between gap-4">
		<div class="space-y-1">
			<p class="font-mono text-xs tracking-widest text-muted-foreground uppercase">Nomi</p>
			<h1 class="text-3xl font-semibold tracking-tight">New request</h1>
			<p class="text-muted-foreground">
				Paste a published article and pick the platforms to draft for. Nomi generates candidate
				posts you can review — nothing is ever posted for you.
			</p>
		</div>
		<div class="flex items-center gap-2">
			<div class="hidden items-center gap-2 sm:flex">
				<Button.Button variant="outline" size="sm" href="/jobs">Jobs</Button.Button>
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

	<form onsubmit={onSubmit} class="space-y-4">
		<Card.Root>
			<Card.Header>
				<Card.Title>Article</Card.Title>
				<Card.Description>
					Nomi deduplicates by URL — pasting the same article later reuses its record.
				</Card.Description>
			</Card.Header>
			<Card.Content class="space-y-4">
				<div class="space-y-1.5">
					<Label.Root for="article-url">Article URL</Label.Root>
					<Input.Input
						id="article-url"
						bind:value={url}
						type="url"
						placeholder="https://blog.example.com/my-post"
						autocomplete="url"
						disabled={submitting}
					/>
				</div>
				<div class="space-y-1.5">
					<Label.Root for="article-content">Article text</Label.Root>
					<Textarea.Textarea
						id="article-content"
						bind:value={content}
						rows={12}
						placeholder="Paste the full article body here…"
						disabled={submitting}
					/>
				</div>
			</Card.Content>
		</Card.Root>

		<Card.Root>
			<Card.Header>
				<Card.Title>Target platforms</Card.Title>
				<Card.Description>Each platform gets its own candidates, written to fit.</Card.Description>
			</Card.Header>
			<Card.Content class="space-y-3">
				{#each PLATFORMS as p (p.value)}
					<Label.Root for={`platform-${p.value}`} class="flex-row items-center gap-3">
						<Checkbox.Checkbox
							id={`platform-${p.value}`}
							checked={platforms.has(p.value)}
							onchange={() => togglePlatform(p.value)}
							disabled={submitting}
						/>
						<span class="flex flex-col">
							<span>{p.label}</span>
							<span class="text-muted-foreground text-xs">{p.hint}</span>
						</span>
					</Label.Root>
				{/each}
			</Card.Content>
		</Card.Root>

		{#if error}
			<div
				class="rounded-md border border-destructive/40 bg-destructive/10 p-3 text-destructive text-sm"
				role="alert"
			>
				{error}
			</div>
		{/if}

		<div class="flex items-center gap-3">
			<Button.Button type="submit" size="lg" disabled={submitting}>
				{#if submitting}Generating…{:else}Generate suggestions{/if}
			</Button.Button>
			<p class="text-muted-foreground text-xs">
				Requires a running Ollama instance. A failed generation leaves nothing saved.
			</p>
		</div>
	</form>
</main>
