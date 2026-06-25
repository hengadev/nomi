import { error } from '@sveltejs/kit';
import type { PageLoad } from './$types';
import { fetchJobApplications } from '$lib/api.js';

// Loads the Job Application tracker (issue 008): every Job Application, most
// recently active first, each paired with its parent Job Offer's identity
// (title/company), the chosen Variant, and the current Status. A backend
// failure (e.g. the API is down) propagates as an error page using the response
// status; an empty list is a legitimate state, not an error.
export const load: PageLoad = async ({ fetch }) => {
	let tracker;
	try {
		tracker = await fetchJobApplications(fetch);
	} catch (err) {
		const status = (err as Error & { cause?: { status?: number } })?.cause?.status ?? 500;
		error(status, { message: 'Failed to load job applications' });
	}
	return { applications: tracker.applications };
};
