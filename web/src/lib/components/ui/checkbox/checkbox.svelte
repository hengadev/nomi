<script lang="ts" module>
	import { type WithElementRef } from '$lib/utils.js';
	import type { HTMLInputAttributes } from 'svelte/elements';

	export type CheckboxProps = WithElementRef<
		Omit<HTMLInputAttributes, 'value' | 'type' | 'checked'>
	> & {
		checked?: boolean;
	};
</script>

<script lang="ts">
	import { cn } from '$lib/utils.js';

	let {
		ref = $bindable(null),
		class: className,
		checked = $bindable(false),
		...restProps
	}: CheckboxProps = $props();
</script>

<input
	bind:this={ref}
	type="checkbox"
	data-slot="checkbox"
	bind:checked
	class={cn(
		'size-4 shrink-0 rounded-[0.3rem] border border-input accent-[var(--color-ring)]',
		'bg-transparent transition-colors outline-none',
		'focus-visible:ring-ring/50 focus-visible:ring-[3px]',
		'disabled:cursor-not-allowed disabled:opacity-50',
		'dark:bg-input/30',
		className
	)}
	{...restProps}
/>
