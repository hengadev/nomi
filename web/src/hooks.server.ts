import { redirect } from '@sveltejs/kit';
import { env } from '$env/dynamic/private';
import type { Handle, HandleFetch } from '@sveltejs/kit';

export const handle: Handle = async ({ event, resolve }) => {
	if (!env.NOMI_AUTH_TOKEN) return resolve(event);
	if (event.url.pathname === '/login') return resolve(event);

	const token = event.cookies.get('nomi_token');
	if (!token || token !== env.NOMI_AUTH_TOKEN) {
		const redirectTo = encodeURIComponent(event.url.pathname + event.url.search);
		redirect(302, `/login?redirectTo=${redirectTo}`);
	}

	return resolve(event);
};

// Inject the Authorization header into server-side fetch calls (SSR load
// functions) so they reach the Go API authenticated. Browser fetch calls to
// /api/* carry the nomi_token cookie automatically via Caddy.
export const handleFetch: HandleFetch = async ({ request, fetch, event }) => {
	const token = event.cookies.get('nomi_token');
	if (env.NOMI_AUTH_TOKEN && token) {
		const headers = new Headers(request.headers);
		headers.set('Authorization', `Bearer ${token}`);
		return fetch(new Request(request, { headers }));
	}
	return fetch(request);
};
