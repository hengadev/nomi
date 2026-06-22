// API client + shared response types for Nomi's backend.
//
// These mirror the JSON shapes produced by the Go handlers in
// internal/generation/handler.go and internal/query/handler.go. Keeping them in
// one place means the new-request form and the article detail view agree on the
// contract.

export type Platform = 'linkedin' | 'x';
export type Approval = 'pending' | 'approved' | 'rejected';

export interface Suggestion {
	id: number;
	requestId: number;
	platform: Platform;
	body: string;
	approval: Approval;
	createdAt: string;
	updatedAt: string;
}

export interface GenerationRequest {
	id: number;
	articleId: number;
	platforms: Platform[];
	createdAt: string;
}

export interface RequestWithSuggestions extends GenerationRequest {
	suggestions: Suggestion[];
}

export interface Article {
	id: number;
	url: string;
	title: string;
	content: string;
	createdAt: string;
}

export interface ArticleDetail {
	article: Article;
	requests: RequestWithSuggestions[];
}

/** One row of the history list (GET /api/articles): an article that has had at
 * least one Content Generation Request, plus an aggregated summary. Body text
 * is intentionally absent — the list is an index into the detail view. */
export interface ArticleSummary {
	id: number;
	url: string;
	title: string;
	createdAt: string;
	requestCount: number;
	suggestionTotal: number;
	approvedCount: number;
	rejectedCount: number;
	pendingCount: number;
	platforms: Platform[];
	lastActivityAt: string;
}

/** The history list response: every article that has ever had a Content
 * Generation Request run against it, each appearing once regardless of how many
 * requests it has, ordered most-recent-activity first. */
export interface ArticleHistory {
	articles: ArticleSummary[];
}

/** One card of the Content Inbox (GET /api/inbox): an article that currently
 * has at least one pending Post Suggestion, carrying ONLY those pending
 * suggestions. An article with no pending work never appears in the inbox, so
 * every article here has at least one suggestion. Bodies are included (the
 * inbox's whole point is to show what still needs review without a click). */
export interface InboxArticle {
	id: number;
	url: string;
	title: string;
	createdAt: string;
	/** The count of pending suggestions for this article. Mirrors
	 * suggestions.length, surfaced explicitly so the badge needs no recount. */
	pendingCount: number;
	suggestions: Suggestion[];
}

/** The Content Inbox response: every article that currently has at least one
 * pending Post Suggestion, each carrying only its pending suggestions, ordered
 * most-recent-activity first. */
export interface ContentInbox {
	articles: InboxArticle[];
}

export interface CreateGenerationResponse {
	articleId: number;
	request: GenerationRequest;
	suggestions: Suggestion[];
}

/** The kind of a Content Suggestion — the discriminant the /ideas page groups
 * its four columns on. Mirrors inspiration.Type in the Go backend; the
 * JSON-Schema enum the Ollama adapter advertises is built from the same four
 * values, so the model can only emit one of these. */
export type SuggestionType = 'topic' | 'hook' | 'angle' | 'question';

/** One Content Suggestion from a batch: the idea text plus its type. `id` is
 * not a database key (Content Suggestions are not persisted) — it is a
 * position assigned on receipt and used only as the Svelte keyed-each key
 * within a single batch; a fresh batch resets it. */
export interface ContentSuggestion {
	id: number;
	text: string;
	type: SuggestionType;
}

/** A categorized batch of Content Suggestions returned by POST
 * /api/content-suggestions. Pre-writing inspiration generated with no Article
 * input. Each item carries a type discriminant (topic/hook/angle/question) the
 * /ideas page groups into four columns. Nothing is persisted, so each call
 * returns a brand-new batch. */
export interface ContentSuggestionBatch {
	suggestions: ContentSuggestion[];
}

/** Every Content Suggestion type, in the stable column order the /ideas page
 * renders. The order mirrors inspiration.AllTypes in the backend so the two
 * never drift. */
export const SUGGESTION_TYPES: SuggestionType[] = ['topic', 'hook', 'angle', 'question'];

/** The singular, capitalized label for a Content Suggestion type — the column
 * heading. The /ideas page appends the "s" itself so the empty-state line
 * ("No {type} this round.") reads naturally. */
export function suggestionTypeLabel(t: SuggestionType): string {
	switch (t) {
		case 'topic':
			return 'Topic';
		case 'hook':
			return 'Hook';
		case 'angle':
			return 'Angle';
		case 'question':
			return 'Question';
	}
}

export interface CreateGenerationInput {
	articleUrl: string;
	articleContent: string;
	platforms: Platform[];
}

/** Input for the regeneration flow: a new Content Generation Request against an
 * article that already exists, optionally scoped to a subset of platforms. */
export interface RegenerateInput {
	articleId: number;
	platforms: Platform[];
}

async function readError(res: Response, fallback: string): Promise<string> {
	try {
		const data = (await res.json()) as { error?: unknown };
		if (typeof data?.error === 'string' && data.error.length > 0) return data.error;
	} catch {
		// not JSON — fall through
	}
	return `${fallback} (${res.status})`;
}

/** POST /api/generation-requests for the new-article flow. */
export async function createGenerationRequest(
	input: CreateGenerationInput
): Promise<CreateGenerationResponse> {
	const res = await fetch('/api/generation-requests', {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(input)
	});
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to generate suggestions'));
	}
	return (await res.json()) as CreateGenerationResponse;
}

/** POST /api/generation-requests for the regeneration flow (articleId present).
 * Creates a NEW Content Generation Request against an existing article,
 * optionally scoped to a subset of platforms. Earlier requests and their
 * suggestions are left untouched; the new request's suggestions are added
 * alongside them. An unknown article id rejects with a clear error and creates
 * nothing. */
export async function regenerateSuggestions(
	input: RegenerateInput
): Promise<CreateGenerationResponse> {
	const res = await fetch('/api/generation-requests', {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(input)
	});
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to regenerate suggestions'));
	}
	return (await res.json()) as CreateGenerationResponse;
}

/** POST /api/content-suggestions — generates a fresh, disposable batch of
 * categorized Content Suggestions (pre-writing inspiration) with no Article
 * input, and persists nothing. Each call returns a brand-new batch; Nomi keeps
 * no record linking a Content Suggestion to whatever the user eventually
 * writes, so there is no fetch-by-id counterpart to this. The backend returns
 * each item as {text, type}; this function assigns a position `id` on receipt
 * so the caller can use it as a Svelte keyed-each key. A failed generation
 * rejects with a clear error so the caller can leave any previous batch
 * visible. */
export async function generateContentSuggestions(): Promise<ContentSuggestionBatch> {
	const res = await fetch('/api/content-suggestions', {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({})
	});
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to generate ideas'));
	}
	const raw = (await res.json()) as { suggestions: { text: string; type: SuggestionType }[] };
	return {
		suggestions: raw.suggestions.map((s, i) => ({ id: i, text: s.text, type: s.type }))
	};
}

/** Fetch the nested article-detail read model. Uses the provided `fetch` so it
 * works correctly under SvelteKit SSR/load. */
export async function fetchArticleDetail(
	id: string | number,
	fetchFn: typeof fetch
): Promise<ArticleDetail> {
	const res = await fetchFn(`/api/articles/${id}`);
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to load article'), {
			cause: { status: res.status }
		});
	}
	return (await res.json()) as ArticleDetail;
}

/** GET /api/articles — the history list. Returns every article that has had at
 * least one Content Generation Request, each summarized and appearing once
 * regardless of how many requests (including regenerations) it has. The read is
 * live, so newly created articles/requests appear without a server restart.
 * Uses the provided `fetch` so it works under SvelteKit SSR/load. */
export async function fetchArticleHistory(fetchFn: typeof fetch): Promise<ArticleHistory> {
	const res = await fetchFn('/api/articles');
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to load history'), {
			cause: { status: res.status }
		});
	}
	return (await res.json()) as ArticleHistory;
}

/** GET /api/inbox — the Content Inbox: every article that currently has at
 * least one pending Post Suggestion, each carrying only its pending
 * suggestions. An article with no pending work is absent entirely (not a
 * zero-count row), so approving the last pending suggestion on an article drops
 * it from the inbox on the next read. The read is live. Uses the provided
 * `fetch` so it works under SvelteKit SSR/load. */
export async function fetchInbox(fetchFn: typeof fetch): Promise<ContentInbox> {
	const res = await fetchFn('/api/inbox');
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to load inbox'), {
			cause: { status: res.status }
		});
	}
	return (await res.json()) as ContentInbox;
}

/** PUT /api/suggestions/{id}/text — overwrites a Post Suggestion's body in
 * place. The backend forces approval back to "pending" in the same operation
 * (approval is a judgment about specific wording), so the returned suggestion
 * always carries approval = 'pending'. */
export async function updateSuggestionText(id: number, body: string): Promise<Suggestion> {
	const res = await fetch(`/api/suggestions/${id}/text`, {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ body })
	});
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to save suggestion'));
	}
	return (await res.json()) as Suggestion;
}

/** PUT /api/suggestions/{id}/approval — records the user's review decision on
 * a single Post Suggestion. Independent per suggestion: setting it never
 * affects siblings (two suggestions for the same platform can both be
 * approved), and it never modifies the suggestion's body. Returns the updated
 * suggestion, whose body is unchanged. */
export async function setSuggestionApproval(id: number, approval: Approval): Promise<Suggestion> {
	const res = await fetch(`/api/suggestions/${id}/approval`, {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ approval })
	});
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to update approval'));
	}
	return (await res.json()) as Suggestion;
}

export const PLATFORMS: { value: Platform; label: string; hint: string }[] = [
	{ value: 'linkedin', label: 'LinkedIn', hint: 'Longer, professional tone' },
	{ value: 'x', label: 'X', hint: 'Short, single post, punchy' }
];

export function platformLabel(p: Platform): string {
	return PLATFORMS.find((x) => x.value === p)?.label ?? p;
}
