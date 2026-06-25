import { fail, redirect } from '@sveltejs/kit';
import { env } from '$env/dynamic/private';
import type { Actions } from './$types';

export const actions: Actions = {
	default: async ({ request, cookies, url }) => {
		const data = await request.formData();
		const token = (data.get('token') ?? '') as string;

		if (!env.NOMI_AUTH_TOKEN || token !== env.NOMI_AUTH_TOKEN) {
			return fail(401, { error: 'Invalid token' });
		}

		cookies.set('nomi_token', token, {
			path: '/',
			httpOnly: true,
			sameSite: 'lax',
			maxAge: 60 * 60 * 24 * 30 // 30 days
		});

		const redirectTo = url.searchParams.get('redirectTo') ?? '/';
		redirect(303, redirectTo.startsWith('/') ? redirectTo : '/');
	}
};
