import { error } from '@sveltejs/kit';
import type { PageLoad } from './$types';
import { fetchArticleHistory, type ArticleHistory } from '$lib/api.js';

export const load: PageLoad = async ({ fetch }) => {
	let history: ArticleHistory;
	try {
		history = await fetchArticleHistory(fetch);
	} catch (err) {
		const status = (err as Error & { cause?: { status?: number } })?.cause?.status ?? 500;
		error(status, { message: 'Failed to load history' });
	}
	return { history };
};
