<script lang="ts" module>
	import { type WithElementRef } from '$lib/utils.js';
	import type { HTMLTextareaAttributes } from 'svelte/elements';

	export type TextareaProps = WithElementRef<HTMLTextareaAttributes> & {
		value?: HTMLTextareaAttributes['value'];
	};
</script>

<script lang="ts">
	import { cn } from '$lib/utils.js';

	let {
		ref = $bindable(null),
		value = $bindable(),
		class: className,
		...restProps
	}: TextareaProps = $props();
</script>

<textarea
	bind:this={ref}
	data-slot="textarea"
	class={cn(
		'flex min-h-20 w-full rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-xs transition-[color,box-shadow] outline-none',
		'placeholder:text-muted-foreground',
		'focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]',
		'disabled:cursor-not-allowed disabled:opacity-50',
		'dark:bg-input/30',
		'aria-[invalid=true]:border-destructive focus-visible:aria-[invalid=true]:ring-destructive/20',
		className
	)}
	bind:value
	{...restProps}></textarea>
