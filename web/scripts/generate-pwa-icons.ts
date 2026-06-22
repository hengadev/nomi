import sharp from 'sharp';
import { join } from 'path';

// Nomi's primary brand color (Notion blue), matching --primary in layout.css.
const BRAND_COLOR = '#2383E2';

function nomiIconSvg(size: number): string {
	const left = size * 0.28;
	const right = size * 0.72;
	const top = size * 0.26;
	const bottom = size * 0.74;
	const strokeWidth = size * 0.09;

	return `
	<svg width="${size}" height="${size}" xmlns="http://www.w3.org/2000/svg">
		<rect width="${size}" height="${size}" fill="${BRAND_COLOR}" rx="${size * 0.15}" />
		<!-- Letter N -->
		<path d="M ${left} ${top} L ${left} ${bottom}
		         M ${right} ${top} L ${right} ${bottom}
		         M ${left} ${top} L ${right} ${bottom}"
			  fill="none"
			  stroke="#ffffff"
			  stroke-width="${strokeWidth}"
			  stroke-linecap="round"
			  stroke-linejoin="round" />
	</svg>
	`;
}

async function generateIcon(size: number, outputPath: string) {
	await sharp(Buffer.from(nomiIconSvg(size)))
		.png()
		.toFile(outputPath);
	console.log(`Generated ${outputPath}`);
}

async function main() {
	const staticDir = join(process.cwd(), 'static');

	await generateIcon(192, join(staticDir, 'pwa-192x192.png'));
	await generateIcon(512, join(staticDir, 'pwa-512x512.png'));
	await generateIcon(32, join(staticDir, 'favicon-32x32.png'));
	await generateIcon(16, join(staticDir, 'favicon-16x16.png'));

	console.log('PWA icons generated successfully!');
}

main().catch(console.error);
