<script lang="ts">
	import { mode, toggleMode } from 'mode-watcher';
	import { goto } from '$app/navigation';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import Briefcase from '@lucide/svelte/icons/briefcase';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Input from '$lib/components/ui/input/index.js';
	import * as Label from '$lib/components/ui/label/index.js';
	import { captureJobOffer } from '$lib/api.js';

	let url = $state('');
	let submitting = $state(false);
	let error = $state<string | null>(null);

	async function onSubmit(event: SubmitEvent) {
		event.preventDefault();
		error = null;

		if (!url.trim()) {
			error = 'A job posting URL is required.';
			return;
		}

		submitting = true;
		try {
			const offer = await captureJobOffer(url.trim());
			await goto(`/jobs/${offer.id}`);
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
		} finally {
			submitting = false;
		}
	}
</script>

<svelte:head>
	<title>Nomi — Capture a job offer</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pb-16">
	<header class="flex items-start justify-between gap-4">
		<div class="space-y-1">
			<p
				class="flex items-center gap-1.5 font-mono text-xs tracking-widest text-muted-foreground uppercase"
			>
				<Briefcase class="size-3.5" /> Nomi
			</p>
			<h1 class="text-3xl font-semibold tracking-tight">Capture a job offer</h1>
			<p class="text-muted-foreground">
				Paste a job posting URL. Nomi captures it — title, company, location, and description — so
				it can be matched against your resume-variants and drafted into an application later.
			</p>
		</div>
		<div class="flex items-center gap-2">
			<div class="hidden items-center gap-2 sm:flex">
				<Button.Button variant="outline" size="sm" href="/jobs">All jobs</Button.Button>
				<Button.Button variant="outline" size="sm" href="/applications">Applications</Button.Button>
				<Button.Button variant="outline" size="sm" href="/">New request</Button.Button>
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
				<Card.Title>Source URL</Card.Title>
				<Card.Description>
					Nomi deduplicates by URL — pasting the same posting later reuses its record. A failed
					capture leaves nothing saved, so just retry the URL.
				</Card.Description>
			</Card.Header>
			<Card.Content class="space-y-4">
				<div class="space-y-1.5">
					<Label.Root for="job-url">Job posting URL</Label.Root>
					<Input.Input
						id="job-url"
						bind:value={url}
						type="url"
						placeholder="https://www.linkedin.com/jobs/view/…"
						autocomplete="url"
						disabled={submitting}
					/>
				</div>
			</Card.Content>
			<Card.Footer class="justify-between gap-3">
				<p class="text-muted-foreground text-xs">
					Capture uses BrightData. Until it's configured, capture returns a clear error and saves
					nothing.
				</p>
				<Button.Button type="submit" size="lg" disabled={submitting}>
					{#if submitting}Capturing…{:else}Capture job offer{/if}
				</Button.Button>
			</Card.Footer>
		</Card.Root>

		{#if error}
			<div
				class="rounded-md border border-destructive/40 bg-destructive/10 p-3 text-destructive text-sm"
				role="alert"
			>
				{error}
			</div>
		{/if}
	</form>

	<footer class="mt-auto flex items-center gap-2 pt-8">
		<Button.Button variant="ghost" size="sm" href="/jobs">← All jobs</Button.Button>
	</footer>
</main>
