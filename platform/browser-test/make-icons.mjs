// Draws the app icons that a phone shows on its home screen, from the same
// shape as web/public/favicon.svg. Run it after changing the logo:
//   cd browser-test && npm ci && npx playwright install chromium && node make-icons.mjs
import { chromium } from "playwright";

const folder = new URL("../web/public/", import.meta.url).pathname;

/** The logo. A phone cuts its own shape out of a full square; elsewhere the corners are round. */
const logo = (corner) => `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32">
  <defs><linearGradient id="g" x1="0" y1="0" x2="0" y2="1">
    <stop offset="0" stop-color="#ff1616" /><stop offset="1" stop-color="#db1b83" />
  </linearGradient></defs>
  <rect width="32" height="32" rx="${corner}" fill="url(#g)" />
  <path d="M9 8h14v4h-5v8h5v4H9v-4h5v-8H9z" />
</svg>`;

const icons = [
  ["icon-192.png", 192, 7],
  ["icon-512.png", 512, 7],
  // Android cuts a circle or a rounded square out of this one; the letter stays inside it.
  ["icon-maskable-512.png", 512, 0],
  // An iPhone rounds the corners itself and shows black where a picture is see-through.
  ["apple-touch-icon.png", 180, 0],
];

const browser = await chromium.launch({ executablePath: process.env.IBRAMENU_CHROMIUM || undefined });
try {
  for (const [name, size, corner] of icons) {
    const page = await browser.newPage({ viewport: { width: size, height: size } });
    await page.setContent(`<style>html,body{margin:0;background:transparent}svg{display:block;width:${size}px;height:${size}px}</style>${logo(corner)}`);
    await page.screenshot({ path: folder + name, omitBackground: true });
    await page.close();
    console.log(`ok    ${name}`);
  }
} finally {
  await browser.close();
}
