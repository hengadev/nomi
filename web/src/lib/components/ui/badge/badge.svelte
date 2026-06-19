<script lang="ts" module>
	import { cn, type WithElementRef } from '$lib/utils.js';
	import { type VariantProps, tv } from 'tailwind-variants';
	import type { HTMLAttributes } from 'svelte/elements';

	export const badgeVariants = tv({
		base: 'inline-flex items-center gap-1 rounded-md border px-2 py-0.5 font-mono text-xs font-medium transition-colors',
		variants: {
			variant: {
				default: 'border-transparent bg-primary text-primary-foreground',
				secondary: 'border-transparent bg-muted text-muted-foreground',
				outline: 'border-border text-foreground',
				destructive: 'border-transparent bg-destructive/10 text-destructive',
				success: 'border-transparent bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
			}
		},
		defaultVariants: {
			variant: 'default'
		}
	});

	export type BadgeVariant = VariantProps<typeof badgeVariants>['variant'];
	export type BadgeProps = WithElementRef<HTMLAttributes<HTMLElement>> & {
		variant?: BadgeVariant;
	};
</script>

<script lang="ts">
	let {
		ref = $bindable(null),
		class: className,
		variant = 'default',
		children,
		...restProps
	}: BadgeProps = $props();
</script>

<span
	bind:this={ref}
	data-slot="badge"
	class={cn(badgeVariants({ variant }), className)}
	{...restProps}
>
	{@render children?.()}
</span>
