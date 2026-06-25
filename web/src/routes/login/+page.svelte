<script lang="ts">
	import * as Button from '$lib/components/ui/button/index.js';
	import * as Card from '$lib/components/ui/card/index.js';
	import * as Input from '$lib/components/ui/input/index.js';
	import * as Label from '$lib/components/ui/label/index.js';
	import type { ActionData } from './$types';

	let { form }: { form: ActionData } = $props();
	let submitting = $state(false);
</script>

<svelte:head>
	<title>Nomi — Sign in</title>
</svelte:head>

<main class="mx-auto flex min-h-svh max-w-sm flex-col justify-center gap-8 px-6">
	<header class="space-y-1">
		<p class="font-mono text-xs tracking-widest text-muted-foreground uppercase">Nomi</p>
		<h1 class="text-2xl font-semibold tracking-tight">Sign in</h1>
	</header>

	<form
		method="POST"
		onsubmit={() => {
			submitting = true;
		}}
	>
		<Card.Root>
			<Card.Content class="space-y-4 pt-6">
				<div class="space-y-1.5">
					<Label.Root for="token">Access token</Label.Root>
					<Input.Input
						id="token"
						name="token"
						type="password"
						placeholder="Enter your token"
						autocomplete="current-password"
						disabled={submitting}
						autofocus
					/>
				</div>

				{#if form?.error}
					<p class="text-destructive text-sm">{form.error}</p>
				{/if}
			</Card.Content>
			<Card.Footer>
				<Button.Button type="submit" class="w-full" disabled={submitting}>
					{submitting ? 'Signing in…' : 'Sign in'}
				</Button.Button>
			</Card.Footer>
		</Card.Root>
	</form>
</main>
