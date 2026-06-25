import { error } from '@sveltejs/kit';
import type { PageLoad } from './$types';
import { fetchJobApplication, type JobApplication } from '$lib/api.js';

// Loads one Job Application by id for the application view: the drafted cover
// letter (editable while status is 'drafted'), the built resume PDF link, and
// the status. A 404 from the backend (unknown id) propagates as a 404 page; any
// other failure surfaces as a 500.
export const load: PageLoad = async ({ params, fetch }) => {
	let application: JobApplication;
	try {
		application = await fetchJobApplication(params.id, fetch);
	} catch (err) {
		const status = (err as Error & { cause?: { status?: number } })?.cause?.status ?? 500;
		error(status, { message: 'Failed to load job application' });
	}
	return { application };
};
