import { error } from '@sveltejs/kit';
import type { PageLoad } from './$types';
import { fetchJobOffers } from '$lib/api.js';

// Loads the Job Offer browse list (issue 007): every captured Job Offer, most
// recently captured first, each with a glance at its most recent Match. A
// backend failure (e.g. the API is down) propagates as an error page using the
// response status; an empty list is a legitimate state, not an error.
export const load: PageLoad = async ({ fetch }) => {
	let list;
	try {
		list = await fetchJobOffers(fetch);
	} catch (err) {
		const status = (err as Error & { cause?: { status?: number } })?.cause?.status ?? 500;
		error(status, { message: 'Failed to load job offers' });
	}
	return { jobOffers: list.jobOffers };
};
