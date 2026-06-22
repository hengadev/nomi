import tailwindcss from '@tailwindcss/vite';
import adapter from '@sveltejs/adapter-auto';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';
import { SvelteKitPWA } from '@vite-pwa/sveltekit';

// The Go backend's address. The dev server proxies /api/* here so the frontend
// can call the API with same-origin paths during development (no CORS).
const apiTarget = process.env.NOMI_API_TARGET ?? 'http://localhost:8080';

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			compilerOptions: {
				// Force runes mode for the project, except for libraries. Can be removed in svelte 6.
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},

			// adapter-auto only supports some environments, see https://svelte.dev/docs/kit/adapter-auto for a list.
			// If your environment is not supported, or you settled on a specific environment, switch out the adapter.
			// See https://svelte.dev/docs/kit/adapters for more information about adapters.
			adapter: adapter()
		}),
		SvelteKitPWA({
			registerType: 'autoUpdate',
			includeManifestIcons: false,
			// We ship our own static manifest.webmanifest instead of a generated one.
			manifest: false,
			workbox: {
				globPatterns: ['**/*.{js,css,ico,png,svg,webp,woff,woff2,html}'],
				navigateFallback: '/offline.html',
				navigateFallbackDenylist: [/^\/api\//],
				runtimeCaching: [
					{
						// Always fetch HTML pages from the network so server-side redirects
						// are never bypassed by the service worker cache.
						urlPattern: ({ request }) => request.mode === 'navigate',
						handler: 'NetworkOnly'
					},
					{
						// The API is same-origin (proxied through /api/*, see above), so match
						// on path rather than a separate host like api.example.com.
						urlPattern: ({ url }) => url.pathname.startsWith('/api/'),
						handler: 'NetworkFirst',
						options: {
							cacheName: 'api-cache',
							expiration: {
								maxEntries: 100,
								maxAgeSeconds: 60 * 60 * 24 // 24 hours
							},
							networkTimeoutSeconds: 10
						}
					},
					{
						urlPattern: /\.(?:png|jpg|jpeg|svg|gif|webp)$/i,
						handler: 'CacheFirst',
						options: {
							cacheName: 'image-cache',
							expiration: {
								maxEntries: 200,
								maxAgeSeconds: 60 * 60 * 24 * 30 // 30 days
							}
						}
					}
				]
			},
			devOptions: {
				enabled: false
			}
		})
	],
	server: {
		proxy: {
			'/api': {
				target: apiTarget,
				changeOrigin: true
			}
		}
	}
});
