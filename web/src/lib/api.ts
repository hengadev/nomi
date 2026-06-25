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

// --- Job Applications -----------------------------------------------------

/** The real-world progress of a Job Application (CONTEXT.md: Job Application
 * Status). It starts at 'drafted' when the application is created; the forward
 * transitions (applied → interviewing → hired | rejected | withdrawn) are a
 * later issue. The cover letter is editable only while the status is 'drafted'.
 * Mirrors jobapplication.Status. */
export type ApplicationStatus =
	| 'drafted'
	| 'applied'
	| 'interviewing'
	| 'hired'
	| 'rejected'
	| 'withdrawn';

/** A Job Application — the commitment record created when the user picks one
 * Variant out of a Match's ranked candidates. Separate from its Job Offer
 * (ADR 0003): a Job Offer can exist and be Matched repeatedly without ever
 * having a Job Application. Carries the drafted Cover Letter, the compiled
 * resume PDF path, and the Status. Mirrors jobapplication.applicationJSON. */
export interface JobApplication {
	id: number;
	jobOfferId: number;
	variant: string;
	coverLetter: string;
	resumePdfPath: string;
	status: ApplicationStatus;
	createdAt: string;
	updatedAt: string;
}

/** POST /api/job-offers/{id}/applications — the commitment step. Picking one
 * Variant creates a new Job Application at the 'drafted' status: Nomi drafts a
 * cover letter via Ollama and builds the resume PDF via `make <variant>`, then
 * returns the record. Fit level never blocks this — any Variant a caller names
 * is usable regardless of how it scored. A draft (excluded) Variant, or an
 * unknown one, rejects with a clear error and creates nothing. An unknown Job
 * Offer rejects (404). */
export async function createJobApplication(
	jobOfferId: number,
	variantName: string
): Promise<JobApplication> {
	const res = await fetch(`/api/job-offers/${jobOfferId}/applications`, {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ variantName })
	});
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to create job application'));
	}
	return (await res.json()) as JobApplication;
}

/** GET /api/job-applications/{id} — returns one Job Application, including its
 * cover letter text and the resume PDF path. The cover letter is editable only
 * while status is 'drafted'. Uses the provided `fetch` so it works under
 * SvelteKit SSR/load. */
export async function fetchJobApplication(
	id: string | number,
	fetchFn: typeof fetch
): Promise<JobApplication> {
	const res = await fetchFn(`/api/job-applications/${id}`);
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to load job application'), {
			cause: { status: res.status }
		});
	}
	return (await res.json()) as JobApplication;
}

/** One row of the Job Application tracker (GET /api/job-applications): a Job
 * Application paired with its parent Job Offer's identity (title/company), the
 * chosen Variant, and the current Status. The heavy text (cover letter, offer
 * description) is intentionally absent — the tracker is an index into the
 * per-application detail view. Applications still at 'drafted' are included;
 * they are real commitments being tracked, not filtered out. Mirrors
 * query.jobApplicationSummaryJSON. */
export interface JobApplicationSummary {
	id: number;
	jobOfferId: number;
	variant: string;
	status: ApplicationStatus;
	/** The parent Job Offer's title, joined in so the row shows what role it
	 * targets without a click. */
	title: string;
	/** The parent Job Offer's company. */
	company: string;
	createdAt: string;
	/** The application's last-activity timestamp — advanced on every status
	 * change (and, while still 'drafted', on every cover-letter edit). The
	 * tracker orders most-recent-activity first. */
	updatedAt: string;
}

/** The Job Application tracker response (GET /api/job-applications): every Job
 * Application, most recently active first, each paired with its parent Job
 * Offer's identity. The read is live, so newly created applications and status
 * changes appear without a server restart. */
export interface JobApplicationTracker {
	applications: JobApplicationSummary[];
}

/** GET /api/job-applications — the Job Application tracker (issue 008): every
 * Job Application, most recently active first, each carrying its parent Job
 * Offer's identity (title/company), the chosen Variant, and the current Status.
 * Applications still at 'drafted' are included — they are real commitments
 * being tracked, not filtered out. Uses the provided `fetch` so it works under
 * SvelteKit SSR/load. */
export async function fetchJobApplications(fetchFn: typeof fetch): Promise<JobApplicationTracker> {
	const res = await fetchFn('/api/job-applications');
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to load applications'), {
			cause: { status: res.status }
		});
	}
	return (await res.json()) as JobApplicationTracker;
}

/** PUT /api/job-applications/{id}/cover-letter — overwrites the cover letter
 * text in place while the Job Application is 'drafted' (same overwrite-in-place
 * semantics as a Post Suggestion's body edit). Once the status moves past
 * 'drafted' the wording is locked and this rejects (409). Returns the updated
 * application. */
export async function updateCoverLetter(id: number, coverLetter: string): Promise<JobApplication> {
	const res = await fetch(`/api/job-applications/${id}/cover-letter`, {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ coverLetter })
	});
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to save cover letter'));
	}
	return (await res.json()) as JobApplication;
}

/** PUT /api/job-applications/{id}/status — applies one forward status
 * transition. The transition must be legal for the current state (see
 * applicationNextStatuses): Drafted may only go to Applied; Applied and
 * Interviewing may each reach Hired/Rejected/Withdrawn directly; a terminal
 * status (Hired/Rejected/Withdrawn) is locked. An illegal transition — skipping
 * forward, moving backward, or leaving a terminal status — rejects with a clear
 * error (409) and changes nothing. Returns the updated application. */
export async function updateApplicationStatus(
	id: number,
	status: ApplicationStatus
): Promise<JobApplication> {
	const res = await fetch(`/api/job-applications/${id}/status`, {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ status })
	});
	if (!res.ok) {
		throw new Error(await readError(res, 'Failed to update status'));
	}
	return (await res.json()) as JobApplication;
}

/** A capitalized label for an ApplicationStatus, for display. */
export function applicationStatusLabel(status: ApplicationStatus): string {
	switch (status) {
		case 'drafted':
			return 'Drafted';
		case 'applied':
			return 'Applied';
		case 'interviewing':
			return 'Interviewing';
		case 'hired':
			return 'Hired';
		case 'rejected':
			return 'Rejected';
		case 'withdrawn':
			return 'Withdrawn';
	}
}

/** The statuses a Job Application in `status` may legally move to next, per the
 * state machine in CONTEXT.md. This is the single source of truth the Job
 * Application view's status control uses to show only the valid next statuses
 * for the current state. Drafted may only go to Applied (the one required
 * forward step); Applied and Interviewing may each reach any terminal directly
 * (not every hire involves a tracked Interviewing step); a terminal status
 * (Hired/Rejected/Withdrawn) yields no next statuses — it is locked. Mirrors
 * jobapplication.Status.next on the backend; the two must not drift. */
export function applicationNextStatuses(status: ApplicationStatus): ApplicationStatus[] {
	switch (status) {
		case 'drafted':
			return ['applied'];
		case 'applied':
			return ['interviewing', 'hired', 'rejected', 'withdrawn'];
		case 'interviewing':
			return ['hired', 'rejected', 'withdrawn'];
		default:
			// hired, rejected, withdrawn are terminal.
			return [];
	}
}
