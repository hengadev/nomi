import { error } from '@sveltejs/kit';
import type { PageLoad } from './$types';
import { fetchArticleDetail, type ArticleDetail } from '$lib/api.js';

export const load: PageLoad = async ({ params, fetch }) => {
	let detail: ArticleDetail;
	try {
		detail = await fetchArticleDetail(params.id, fetch);
	} catch (err) {
		const status = (err as Error & { cause?: { status?: number } })?.cause?.status ?? 500;
		error(status, { message: 'Failed to load article' });
	}
	return { detail };
};
