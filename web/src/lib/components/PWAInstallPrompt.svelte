<script lang="ts">
	import { onMount } from 'svelte';
	import X from '@lucide/svelte/icons/x';
	import { cn } from '$lib/utils';

	const DISMISSED_KEY = 'pwa-install-dismissed';
	const DISMISSED_DURATION_MS = 7 * 24 * 60 * 60 * 1000; // 7 days

	let deferredPrompt: any = null;
	let visible = $state(false);

	onMount(() => {
		// Don't show if already running as installed PWA
		if (window.matchMedia('(display-mode: standalone)').matches) return;

		// Don't show if dismissed recently
		const dismissed = localStorage.getItem(DISMISSED_KEY);
		if (dismissed && Date.now() - parseInt(dismissed) < DISMISSED_DURATION_MS) return;

		window.addEventListener('beforeinstallprompt', (e) => {
			e.preventDefault();
			deferredPrompt = e;
			setTimeout(() => {
				visible = true;
			}, 2500);
		});

		window.addEventListener('appinstalled', () => {
			visible = false;
			deferredPrompt = null;
		});
	});

	async function install() {
		if (!deferredPrompt) return;
		deferredPrompt.prompt();
		const { outcome } = await deferredPrompt.userChoice;
		if (outcome === 'accepted') visible = false;
		deferredPrompt = null;
	}

	function dismiss() {
		visible = false;
		localStorage.setItem(DISMISSED_KEY, Date.now().toString());
	}
</script>

<div
	class={cn(
		'fixed bottom-4 left-4 right-4 z-50 rounded-xl border border-border bg-background p-4 shadow-lg sm:left-auto sm:right-4 sm:w-80',
		'pb-[calc(1rem+env(safe-area-inset-bottom))] sm:pb-4'
	)}
	style="transition: opacity 300ms; opacity: {visible ? 1 : 0}; pointer-events: {visible
		? 'auto'
		: 'none'};"
	aria-hidden={!visible}
>
	<div class="flex items-start gap-3">
		<img src="/pwa-192x192.png" alt="Nomi" class="size-10 flex-shrink-0 rounded-xl" />
		<div class="min-w-0 flex-1">
			<p class="text-sm font-semibold text-foreground">Install Nomi</p>
			<p class="mt-0.5 text-xs text-muted-foreground">
				Add Nomi to your home screen for quick, full-screen access.
			</p>
			<div class="mt-3 flex items-center gap-2">
				<button
					onclick={install}
					class="rounded-lg bg-foreground px-3 py-1.5 text-xs font-medium text-background transition-colors hover:bg-foreground/80"
				>
					Install
				</button>
				<button
					onclick={dismiss}
					class="text-xs text-muted-foreground transition-colors hover:text-foreground"
				>
					Not now
				</button>
			</div>
		</div>
		<button
			onclick={dismiss}
			aria-label="Close"
			class="flex-shrink-0 text-muted-foreground transition-colors hover:text-foreground"
		>
			<X class="size-4" />
		</button>
	</div>
</div>
