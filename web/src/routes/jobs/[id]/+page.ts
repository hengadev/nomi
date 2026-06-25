import { error } from '@sveltejs/kit';
import type { PageLoad } from './$types';
import { fetchJobOffer, fetchJobMatches, type JobOffer, type JobOfferMatch } from '$lib/api.js';

// Loads one Job Offer by id for the detail page, plus every Match run for it
// (most recent first) so the page can render the most recent Match's ranked
// candidates and keep the older ones visible. A 404 from the backend (unknown
// offer id) propagates as a 404 page; any other failure surfaces as a 500.
export const load: PageLoad = async ({ params, fetch }) => {
	let offer: JobOffer;
	let matches: JobOfferMatch[];
	try {
		offer = await fetchJobOffer(params.id, fetch);
	} catch (err) {
		const status = (err as Error & { cause?: { status?: number } })?.cause?.status ?? 500;
		error(status, { message: 'Failed to load job offer' });
	}
	// Matches are a separate read over the same offer; a failure here is
	// non-fatal for the offer detail itself, so surface an empty list rather
	// than failing the whole page load.
	try {
		matches = await fetchJobMatches(params.id, fetch);
	} catch {
		matches = [];
	}
	return { offer, matches };
};
