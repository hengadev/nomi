<script lang="ts">
	import { mode, toggleMode } from 'mode-watcher';
	import { untrack } from 'svelte';
	import SubNav from '$lib/components/SubNav.svelte';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import FileText from '@lucide/svelte/icons/file-text';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import Lock from '@lucide/svelte/icons/lock';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Badge from '$lib/components/ui/badge/index.js';
	import * as Textarea from '$lib/components/ui/textarea/index.js';
	import {
		updateCoverLetter,
		updateApplicationStatus,
		applicationStatusLabel,
		applicationNextStatuses,
		type JobApplication,
		type ApplicationStatus
	} from '$lib/api.js';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	// The cover letter is editable only while the application is Drafted. The
	// local draft tracks the user's in-flight edits; it resets to the server's
	// wording after a save. An edit overwrites the text in place (no separate
	// record of the original wording is kept) — same semantics as a Post
	// Suggestion's body edit.
	let coverLetter = $state(untrack(() => data.application.coverLetter));
	let saving = $state(false);
	let error = $state<string | null>(null);
	let transitioning = $state<ApplicationStatus | null>(null);
	let statusError = $state<string | null>(null);

	// Derived from the server's status, not the local draft: once the
	// application moves past Drafted the wording is locked for good.
	let editable = $derived(data.application.status === 'drafted');
	let dirty = $derived(editable && coverLetter !== data.application.coverLetter);
	// The only statuses this application may legally move to next. Empty once a
	// terminal status (Hired/Rejected/Withdrawn) is reached.
	let nextStatuses = $derived(applicationNextStatuses(data.application.status));

	function statusVariant(status: JobApplication['status']): Badge.BadgeVariant {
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

	// The button style for a candidate next status: the forward/positive steps
	// read as the primary action, Rejected is destructive, and Withdrawn is a
	// neutral outline (the user stopping, not the employer saying no).
	function statusButtonVariant(next: ApplicationStatus): 'default' | 'destructive' | 'outline' {
		switch (next) {
			case 'rejected':
				return 'destructive';
			case 'withdrawn':
				return 'outline';
			default:
				return 'default';
		}
	}

	function fileURL(path: string): string {
		// The builder returns an absolute filesystem path. Render it as a file://
		// URL so a local-first setup can open it; a browser may block this, in
		// which case the path is still shown verbatim to copy.
		if (!path) return '';
		if (/^https?:\/\//i.test(path) || path.startsWith('file://')) return path;
		return 'file://' + path;
	}

	async function onSave() {
		error = null;
		saving = true;
		try {
			const updated = await updateCoverLetter(data.application.id, coverLetter);
			coverLetter = updated.coverLetter;
			data.application = { ...data.application, coverLetter: updated.coverLetter };
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
		} finally {
			saving = false;
		}
	}

	// Advance the Job Application one forward status step. The backend validates
	// the transition, so this only ever offers a legal next status; an error
	// (e.g. a race where the status already changed) is surfaced inline. Leaving
	// Drafted locks the cover letter, so any local draft is reset to the
	// server's wording afterwards.
	async function onAdvance(next: ApplicationStatus) {
		statusError = null;
		transitioning = next;
		try {
			const updated = await updateApplicationStatus(data.application.id, next);
			data.application = updated;
			coverLetter = updated.coverLetter;
		} catch (err) {
			statusError = err instanceof Error ? err.message : String(err);
		} finally {
			transitioning = null;
		}
	}
</script>

<svelte:head>
	<title>Job application · {data.application.variant} — Nomi</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-3xl flex-col gap-8 px-6 pt-16 pb-24 sm:pt-28 sm:pb-16">
	<SubNav />
	<header class="flex items-start justify-between gap-4">
		<div class="min-w-0 space-y-1">
			<p class="font-mono text-xs tracking-widest text-muted-foreground uppercase">Job application</p>
			<h1 class="text-2xl font-semibold tracking-tight">{data.application.variant}</h1>
			<div class="text-muted-foreground flex flex-wrap items-center gap-2 text-sm">
				<Badge.Root variant={statusVariant(data.application.status)}>
					{applicationStatusLabel(data.application.status)}
				</Badge.Root>
				<span>· created for <a class="hover:underline" href={`/jobs/${data.application.jobOfferId}`}>job offer #{data.application.jobOfferId}</a></span>
			</div>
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

	<!-- Status control: offers only the valid next statuses for the current
	     state. Leaving Drafted (-> Applied) locks the cover letter below, so the
	     buttons are disabled while there are unsaved cover-letter edits to avoid
	     silently discarding them. Once a terminal status is reached there are no
	     next statuses and the section reads as closed. -->
	<section class="space-y-3">
		<div class="flex items-center justify-between gap-4">
			<h2 class="font-mono text-xs uppercase tracking-wider text-muted-foreground">Update status</h2>
			{#if dirty}
				<span class="text-muted-foreground text-xs">Save cover letter changes first</span>
			{/if}
		</div>
		<Card.Root>
			<Card.Content class="space-y-3 pt-6">
				{#if nextStatuses.length > 0}
					<div class="flex flex-wrap items-center gap-2">
						{#each nextStatuses as next (next)}
							<Button.Button
								variant={statusButtonVariant(next)}
								size="sm"
								onclick={() => onAdvance(next)}
								disabled={transitioning !== null || dirty}
							>
								{#if transitioning === next}
									<LoaderCircle class="size-3.5 animate-spin" />
								{/if}
								{applicationStatusLabel(next)}
							</Button.Button>
						{/each}
					</div>
				{:else}
					<p class="text-muted-foreground text-sm">Outcome recorded — this application is closed.</p>
				{/if}
				{#if statusError}
					<p class="text-destructive text-sm" role="alert">{statusError}</p>
				{/if}
			</Card.Content>
		</Card.Root>
	</section>

	<!-- The compiled resume PDF, built by `make <variant>` when the application
	     was created. -->
	<Card.Root>
		<Card.Content class="flex items-center justify-between gap-4 pt-6">
			<div class="flex items-center gap-3 min-w-0">
				<FileText class="size-5 shrink-0 text-muted-foreground" />
				<div class="min-w-0">
					<p class="text-sm font-medium">Resume PDF</p>
					<p class="text-muted-foreground truncate font-mono text-xs">
						{data.application.resumePdfPath || 'No PDF built'}
					</p>
				</div>
			</div>
			{#if data.application.resumePdfPath}
				<Button.Button
					variant="outline"
					size="sm"
					href={fileURL(data.application.resumePdfPath)}
					target="_blank"
					rel="noreferrer"
				>
					<ExternalLink class="size-4" /> Open
				</Button.Button>
			{/if}
		</Card.Content>
	</Card.Root>

	<!-- The drafted cover letter. Editable in place while the application is
	     Drafted; locked once it moves forward (a new application would be needed
	     for further changes). -->
	<section class="space-y-3">
		<div class="flex items-center justify-between gap-4">
			<h2 class="text-xs tracking-wider text-muted-foreground font-mono uppercase">Cover letter</h2>
			{#if !editable}
				<span class="text-muted-foreground flex items-center gap-1.5 text-xs">
					<Lock class="size-3.5" /> Locked
				</span>
			{:else if dirty}
				<span class="text-muted-foreground text-xs">Unsaved changes</span>
			{/if}
		</div>

		<Card.Root>
			<Card.Content class="pt-6">
				{#if editable}
					<Textarea.Textarea
						bind:value={coverLetter}
						rows={16}
						class="resize-y font-sans leading-relaxed"
						disabled={saving}
						placeholder="The drafted cover letter…"
					/>
				{:else}
					<p class="text-foreground text-sm leading-relaxed whitespace-pre-wrap">
						{data.application.coverLetter || 'No cover letter drafted.'}
					</p>
				{/if}
			</Card.Content>
			{#if editable}
				<Card.Footer class="justify-end gap-3">
					{#if error}
						<span class="text-destructive mr-auto text-sm" role="alert">{error}</span>
					{/if}
					<Button.Button onclick={onSave} disabled={saving || !dirty}>
						{#if saving}
							<LoaderCircle class="size-4 animate-spin" /> Saving…
						{:else}
							Save cover letter
						{/if}
					</Button.Button>
				</Card.Footer>
			{/if}
		</Card.Root>
	</section>

	<footer class="mt-auto flex items-center gap-2 pt-8">
		<Button.Button variant="ghost" size="sm" href={`/jobs/${data.application.jobOfferId}`}>
			<ArrowLeft class="size-4" /> Back to job offer
		</Button.Button>
	</footer>
</main>
