import type { PageLoad } from './$types';
import { fetchJobOffers, fetchJobApplications, fetchInbox } from '$lib/api.js';

function errorMessage(reason: unknown): string {
	return reason instanceof Error ? reason.message : 'Failed to load';
}

// The home dashboard is a read-only glance across both capabilities — it
// introduces no shared concept between them, just two independent counts
// side by side. Each capability's data is fetched with allSettled so a
// failure in one never blanks the other's card.
export const load: PageLoad = async ({ fetch }) => {
	const [offersResult, applicationsResult, inboxResult] = await Promise.allSettled([
		fetchJobOffers(fetch),
		fetchJobApplications(fetch),
		fetchInbox(fetch)
	]);

	return {
		jobOffers: offersResult.status === 'fulfilled' ? offersResult.value.jobOffers : null,
		applications:
			applicationsResult.status === 'fulfilled' ? applicationsResult.value.applications : null,
		inbox: inboxResult.status === 'fulfilled' ? inboxResult.value : null,
		jobSearchError:
			offersResult.status === 'rejected'
				? errorMessage(offersResult.reason)
				: applicationsResult.status === 'rejected'
					? errorMessage(applicationsResult.reason)
					: null,
		contentError: inboxResult.status === 'rejected' ? errorMessage(inboxResult.reason) : null
	};
};
