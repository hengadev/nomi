<script lang="ts" module>
	import { type WithElementRef } from '$lib/utils.js';
	import type { HTMLInputAttributes, HTMLInputTypeAttribute } from 'svelte/elements';

	export type InputProps = WithElementRef<Omit<HTMLInputAttributes, 'value' | 'type'>> & {
		value?: HTMLInputAttributes['value'];
		type?: HTMLInputTypeAttribute;
	};
</script>

<script lang="ts">
	import { cn } from '$lib/utils.js';

	let {
		ref = $bindable(null),
		value = $bindable(),
		class: className,
		type = 'text',
		...restProps
	}: InputProps = $props();
</script>

<input
	bind:this={ref}
	data-slot="input"
	class={cn(
		'flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs transition-[color,box-shadow] outline-none',
		'placeholder:text-muted-foreground',
		'focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]',
		'disabled:cursor-not-allowed disabled:opacity-50',
		'dark:bg-input/30',
		'aria-[invalid=true]:border-destructive focus-visible:aria-[invalid=true]:ring-destructive/20',
		className
	)}
	{type}
	bind:value
	{...restProps}
/>
