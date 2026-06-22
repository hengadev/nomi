import { error } from '@sveltejs/kit';
import type { PageLoad } from './$types';
import { fetchInbox, type ContentInbox } from '$lib/api.js';

export const load: PageLoad = async ({ fetch }) => {
	let inbox: ContentInbox;
	try {
		inbox = await fetchInbox(fetch);
	} catch (err) {
		const status = (err as Error & { cause?: { status?: number } })?.cause?.status ?? 500;
		error(status, { message: 'Failed to load inbox' });
	}
	return { inbox };
};
