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

// --- Job Offers ----------------------------------------------------------

/** A captured Job Offer — a job posting from an external job board, captured
 * into Nomi by pasting its source URL. The captured fields (title/company/
 * location/description) come from Job Offer Capture; today Capture is stubbed,
 * so the only path to a real Job Offer record is once a BrightData adapter is
 * wired (issue 003). Mirrors joboffer.jobOfferJSON in the Go backend. */
export interface JobOffer {
	id: number;
	url: string;
	title: string;
	company: string;
	location: string;
	description: string;
	createdAt: string;
}

/** POST /api/job-offers — runs Job Offer Capture for the given source URL and
 * returns the captured (or reused) Job Offer. A failed Capture — today, the
 * default "BrightData is not configured" stub — rejects with a clear error and
 * persists nothing. The caller surfaces that error rather than navigating to a
 * detail page, so the user can retry the URL. */
export async function captureJobOffer(url: string): Promise<JobOffer> {
	const res = await fetch('/api/job-offers', {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ url })
	});
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to capture job offer'));
	}
	return (await res.json()) as JobOffer;
}

/** Fetch one Job Offer by id. Uses the provided `fetch` so it works under
 * SvelteKit SSR/load. */
export async function fetchJobOffer(id: string | number, fetchFn: typeof fetch): Promise<JobOffer> {
	const res = await fetchFn(`/api/job-offers/${id}`);
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to load job offer'), {
			cause: { status: res.status }
		});
	}
	return (await res.json()) as JobOffer;
}

/** One row of the Job Offer browse list (GET /api/job-offers): a captured Job
 * Offer plus a glance at its most recent Match — the top-fit Variant and its
 * qualitative fit level — when one has been run. An offer with no Match yet
 * still appears, with `matched` false; the match-glance fields are then
 * absent. Bodies (the description) are intentionally not included — the list
 * is an index into the per-offer detail page. */
export interface JobOfferSummary {
	id: number;
	url: string;
	title: string;
	company: string;
	location: string;
	createdAt: string;
	/** Whether at least one Match has been run for the offer. */
	matched: boolean;
	/** The Variant the most recent Match ranked #1 (best fit). Only present
	 * when `matched` is true. */
	topVariant?: string;
	/** That top Variant's qualitative fit level (never a score). Only present
	 * when `matched` is true. */
	topFitLevel?: FitLevel;
	/** The most recent Match's timestamp. Only present when `matched` is true. */
	matchedAt?: string;
}

/** The Job Offer browse list response (GET /api/job-offers): every captured Job
 * Offer, most recently captured first, each with a glance at its most recent
 * Match. The read is live, so newly captured offers and fresh Matches appear
 * without a server restart. */
export interface JobOfferList {
	jobOffers: JobOfferSummary[];
}

/** GET /api/job-offers — the Job Offer browse list (issue 007). Returns every
 * captured Job Offer, most recently captured first, each carrying a glance at
 * its most recent Match (the top-fit Variant's qualitative fit level) when one
 * has been run. Offers with no Match yet still appear with `matched` false —
 * the list browses what's been captured regardless of whether it has been
 * Matched or pursued. Uses the provided `fetch` so it works under SvelteKit
 * SSR/load. */
export async function fetchJobOffers(fetchFn: typeof fetch): Promise<JobOfferList> {
	const res = await fetchFn('/api/job-offers');
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to load job offers'), {
			cause: { status: res.status }
		});
	}
	return (await res.json()) as JobOfferList;
}

// --- Job Offer Match ------------------------------------------------------

/** The qualitative fit level of one Variant against a Job Offer. Per the
 * backend's CONTEXT.md, fit is qualitative by design — there is deliberately no
 * numeric score, so this is an enum, not a number. Mirrors jobmatch.FitLevel. */
export type FitLevel = 'strong' | 'moderate' | 'weak';

/** One ranked Candidate in a Job Offer Match: a resume-variants Variant's
 * qualitative fit against the offer, plus the model's short rationale. Rank is
 * the position in the Match's best-fit-first order. Mirrors
 * jobmatch.candidateJSON. */
export interface MatchCandidate {
	id: number;
	rank: number;
	variant: string;
	fitLevel: FitLevel;
	rationale: string;
}

/** One Job Offer Match run: a single Ollama call that ranked every eligible
 * Variant against the offer, carrying its ranked Candidates nested. A Job Offer
 * can have many Matches over time; each is its own record and the earlier ones
 * are kept. Mirrors jobmatch.matchJSON. */
export interface JobOfferMatch {
	id: number;
	jobOfferId: number;
	candidates: MatchCandidate[];
	createdAt: string;
}

/** POST /api/job-offers/{id}/matches — runs a NEW Job Offer Match for the given
 * Job Offer and returns the persisted Match with its ranked candidates. Each
 * candidate carries a qualitative fit level (never a score); draft Variants are
 * excluded entirely. A re-Match creates a new record; earlier Matches are kept.
 * An unknown Job Offer id rejects with a clear error (404) and creates nothing. */
export async function runJobMatch(jobOfferId: number): Promise<JobOfferMatch> {
	const res = await fetch(`/api/job-offers/${jobOfferId}/matches`, { method: 'POST' });
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to run match'));
	}
	return (await res.json()) as JobOfferMatch;
}

/** GET /api/job-offers/{id}/matches — lists every Match run for the Job Offer,
 * most recent first, each with its ranked candidates nested. Older Matches are
 * kept, not discarded. Uses the provided `fetch` so it works under SvelteKit
 * SSR/load. */
export async function fetchJobMatches(
	jobOfferId: string | number,
	fetchFn: typeof fetch
): Promise<JobOfferMatch[]> {
	const res = await fetchFn(`/api/job-offers/${jobOfferId}/matches`);
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to load matches'), {
			cause: { status: res.status }
		});
	}
	const body = (await res.json()) as { matches: JobOfferMatch[] };
	return body.matches;
}

/** A short, capitalized label for a fit level, for display. */
export function fitLevelLabel(level: FitLevel): string {
	switch (level) {
		case 'strong':
			return 'Strong';
		case 'moderate':
			return 'Moderate';
		case 'weak':
			return 'Weak';
	}
}
