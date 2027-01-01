// Opens every page of the demo in a real browser, the way a person would,
// and fails when a page shows an error, breaks its layout or fails the
// accessibility scan. The tests in web/ run without a real browser, so they
// can't see styles, the layout, or what the browser's security policy stops.
//
// It does so in the engines of Chrome, Firefox and Safari, because each one
// reads styles and the security policy a little differently. To use fewer,
// name them: IBRAMENU_BROWSERS=chromium,firefox
//
// Run it with ../test-browser.sh, which starts the demo first.
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { chromium, firefox, webkit } from "playwright";

const site = process.env.IBRAMENU_SITE ?? "http://127.0.0.1:8097";
const axe = readFileSync(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");

/** Every page, with the name the browser's tab must show and its heading. */
const pages = [
  ["/", "Home", "Home"],
  ["/proxmox", "Proxmox", "Proxmox servers"],
  ["/backup-server", "Backup Server", "Proxmox Backup Server"],
  ["/create", "Create", "Create a server"],
  ["/linux", "Linux servers", "Linux servers"],
  ["/apps", "Apps", "Apps"],
  ["/maintenance", "Maintenance", "Maintenance"],
  ["/alerts", "Alerts", "Alerts"],
  ["/activity", "Activity", "Activity"],
  ["/account", "Account", "Account"],
  ["/backup", "Backup", "Backup"],
  ["/help", "Help", "Help"],
];

/** The screens a page must work on. */
const screens = [
  ["desktop, dark", { viewport: { width: 1280, height: 900 }, colorScheme: "dark" }],
  ["desktop, light", { viewport: { width: 1280, height: 900 }, colorScheme: "light" }],
  ["phone", { viewport: { width: 390, height: 844 }, colorScheme: "dark" }],
];

/** The browsers: Chrome and Edge, Firefox, and Safari on a Mac, an iPhone or an iPad. */
const engines = { chromium, firefox, webkit };
const chosen = (process.env.IBRAMENU_BROWSERS ?? "chromium,firefox,webkit").split(",").map((name) => name.trim());
for (const name of chosen) {
  if (!engines[name]) throw new Error(`"${name}" is not a browser this check knows. Use chromium, firefox or webkit.`);
}

const failures = [];
let checks = 0;
function check(ok, what) {
  checks++;
  if (!ok) {
    failures.push(what);
    console.log(`FAIL  ${what}`);
  }
}

/** Signs in to the demo and closes the tour that greets a new person. */
async function signIn(page) {
  await page.getByLabel("Name").fill("demo");
  await page.getByLabel("Password").fill("ibramenu-demo");
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.getByRole("navigation", { name: "Pages" }).waitFor();
}

async function closeTour(page) {
  const tour = page.getByRole("dialog");
  if (await tour.count()) {
    await page.keyboard.press("Escape");
    await tour.waitFor({ state: "detached" });
  }
}

/** Waits until the page has asked the server what it wants to show. */
async function settled(page) {
  await page.locator("main h1").first().waitFor();
  await page.waitForLoadState("networkidle");
}

/** The findings of the accessibility scan, one line each. */
async function scan(page) {
  // A colour that is still fading in would be measured halfway.
  await page.evaluate(() => Promise.all(document.getAnimations().map((animation) => animation.finished.catch(() => {}))));
  await page.addScriptTag({ content: axe });
  return page.evaluate(async () =>
    (await globalThis.axe.run()).violations.map(
      (found) => `${found.id} (${found.impact}, ${found.nodes.length}): ${found.nodes[0].html.replace(/\s+/g, " ").slice(0, 140)}`,
    ),
  );
}

for (const engine of chosen) {
  // IBRAMENU_CHROMIUM names a Chromium that is already on this machine.
  const browser = await engines[engine].launch({ executablePath: (engine === "chromium" && process.env.IBRAMENU_CHROMIUM) || undefined });
  try {
    for (const [name, options] of screens) {
      const screen = `${engine}, ${name}`;
      // First as the browser of a person: the site's security policy is on, so
      // anything it stops shows up as an error.
      const context = await browser.newContext(options);
      const page = await context.newPage();
      const errors = [];
      page.on("console", (message) => message.type() === "error" && errors.push(message.text()));
      page.on("pageerror", (error) => errors.push(String(error)));
      await page.goto(site + "/");
      await signIn(page);
      check(await page.getByRole("dialog").count(), `${screen}: the tour greets a new person`);
      await closeTour(page);
      for (const [path, title, heading] of pages) {
        const where = `${screen}, ${path}`;
        errors.length = 0;
        await page.goto(site + path);
        await settled(page);
        await closeTour(page);
        check((await page.title()) === `${title} · IBRAMENU`, `${where}: the tab says "${await page.title()}"`);
        check((await page.locator("main h1").first().innerText()) === heading, `${where}: the heading is not "${heading}"`);
        check((await page.getByRole("alert").count()) === 0, `${where}: the page shows a problem`);
        const wider = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
        check(wider <= 0, `${where}: the page is ${wider} px wider than the screen`);
        check(errors.length === 0, `${where}: the browser reported ${errors.join(" | ")}`);
      }
      await context.close();

      // Then the accessibility scan. It has to put its script into the page,
      // which the security policy rightly refuses, so this browser ignores it.
      const scanning = await browser.newContext({ ...options, bypassCSP: true, reducedMotion: "reduce" });
      const scanned = await scanning.newPage();
      await scanned.goto(site + "/");
      if (name === screens[0][0]) {
        const found = await scan(scanned);
        check(found.length === 0, `${screen}, signing in: ${found.join(" | ")}`);
      }
      await signIn(scanned);
      await closeTour(scanned);
      for (const [path] of pages) {
        await scanned.goto(site + path);
        await settled(scanned);
        await closeTour(scanned);
        const found = await scan(scanned);
        check(found.length === 0, `${screen}, ${path}: ${found.join(" | ")}`);
      }
      // The quick search, open over the last page, with results of every kind.
      await scanned.getByRole("button", { name: "Search", exact: true }).click();
      await scanned.getByRole("combobox", { name: "Search everything" }).fill("web");
      await scanned.waitForLoadState("networkidle");
      await scanned.getByRole("option").first().waitFor();
      const found = await scan(scanned);
      check(found.length === 0, `${screen}, the search: ${found.join(" | ")}`);
      const wider = await scanned.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      check(wider <= 0, `${screen}, the search: the page is ${wider} px wider than the screen`);
      if (options.viewport.width <= 640) {
        // On a phone the search is the whole screen, not a panel floating over the page.
        const panel = await scanned.evaluate(() => {
          const box = document.querySelector(".search").getBoundingClientRect();
          return [Math.round(box.width), Math.round(box.height), window.innerWidth, window.innerHeight];
        });
        check(panel[0] === panel[2] && panel[1] === panel[3], `${screen}, the search: it fills the screen (${panel[0]} by ${panel[1]} of ${panel[2]} by ${panel[3]})`);
      }
      await scanning.close();
    }

    // What a person does between pages.
    const context = await browser.newContext(screens[0][1]);
    const page = await context.newPage();
    await page.goto(site + "/");
    // What a phone reads to put IBRAMENU on its home screen, before anyone signs in.
    const link = await page.evaluate(() => document.querySelector('link[rel="manifest"]')?.getAttribute("href"));
    check(link === "/manifest.webmanifest", `${engine}: the page names its install file`);
    const manifest = await (await context.request.get(site + "/manifest.webmanifest")).json().catch(() => ({}));
    check(manifest.display === "standalone" && manifest.start_url === "/", `${engine}: the install file opens IBRAMENU full screen`);
    const touch = await page.evaluate(() => document.querySelector('link[rel="apple-touch-icon"]')?.getAttribute("href"));
    for (const src of [touch, ...(manifest.icons ?? []).map((icon) => icon.src)]) {
      // The browser draws the picture itself, so a file that is not a picture fails here.
      const width = await page.evaluate(
        (address) =>
          new Promise((done) => {
            const picture = new Image();
            picture.onload = () => done(picture.naturalWidth);
            picture.onerror = () => done(0);
            picture.src = address;
          }),
        src,
      );
      check(width >= 180, `${engine}: the app icon ${src} is a picture (${width} px wide)`);
    }
    check((manifest.icons ?? []).some((icon) => icon.purpose === "maskable"), `${engine}: one icon suits the shape an Android phone cuts out`);
    // Light or dark: the choice is made before signing in, on a device set to dark, and outlasts a reload.
    const background = () => page.evaluate(() => getComputedStyle(document.body).backgroundColor);
    const dark = await background();
    await page.getByRole("button", { name: "Appearance" }).click();
    await page.getByRole("menuitemradio", { name: "Light" }).click();
    const light = await background();
    check(light !== dark, `${engine}: choosing Light changes the colours (${dark} became ${light})`);
    // The script that applies the choice runs before anything else, so the page is never drawn in the wrong colours.
    await page.addInitScript(() => {
      document.addEventListener("DOMContentLoaded", () => {
        window.themeBeforeTheApp = document.documentElement.dataset.theme ?? "none";
      });
    });
    const errors = [];
    page.on("console", (message) => message.type() === "error" && errors.push(message.text()));
    await page.reload();
    await page.getByRole("button", { name: "Appearance" }).waitFor();
    check((await page.evaluate(() => window.themeBeforeTheApp)) === "light", `${engine}: the chosen colours are set before the page is drawn`);
    check((await background()) === light, `${engine}: the choice of Light outlasts a reload`);
    check(errors.length === 0, `${engine}: the security policy lets the choice be applied (${errors.join(" | ")})`);
    const bars = await page.evaluate(() => Array.from(document.querySelectorAll('meta[name="theme-color"]'), (colour) => colour.content));
    check(bars.every((colour) => colour === "#ffffff"), `${engine}: the bar above the page is light as well (${bars.join(", ")})`);
    await signIn(page);
    await closeTour(page);
    check((await background()) === light, `${engine}: the choice of Light is kept after signing in`);
    await page.getByRole("button", { name: "Appearance" }).click();
    await page.getByRole("menuitemradio", { name: "Match my device" }).click();
    check((await background()) === dark, `${engine}: Match my device follows the device again`);
    await page.goto(site + "/apps");
    await settled(page);
    const menu = page.getByRole("navigation", { name: "Pages" });

    await page.keyboard.press("Tab");
    check((await page.evaluate(() => document.activeElement?.textContent)) === "Skip to content", `${engine}: the first stop of the Tab key skips the menu`);
    await page.keyboard.press("Enter");
    check((await page.evaluate(() => document.activeElement?.tagName)) === "MAIN", `${engine}: skipping the menu lands on the page`);

    await menu.getByRole("link", { name: "Maintenance", exact: true }).click();
    await page.getByRole("heading", { name: "Maintenance", level: 1 }).waitFor();
    check((await page.evaluate(() => document.activeElement?.tagName)) === "H1", `${engine}: a new page takes the keyboard to its heading`);
    await page.goBack();
    await page.getByRole("heading", { name: "Apps", level: 1 }).waitFor();
    check(new URL(page.url()).pathname === "/apps", `${engine}: Back returns to the page before`);

    // The quick search opens from the keyboard and leads to a page's question, without changing anything.
    await page.keyboard.press("Control+k");
    await page.getByRole("combobox", { name: "Search everything" }).fill("reboot media");
    await page.getByRole("option", { name: /Reboot media/ }).waitFor();
    await page.keyboard.press("Enter");
    await page.getByText("Reboot media?").waitFor();
    check(/^\/linux\/\d+\/reboot$/.test(new URL(page.url()).pathname), `${engine}: the search leads to the question before a reboot`);
    await page.getByRole("button", { name: "Cancel" }).click();
    await page.keyboard.press("/");
    await page.getByRole("combobox", { name: "Search everything" }).fill("create");
    await page.keyboard.press("Enter");
    await page.getByRole("heading", { name: "Create a server", level: 1 }).waitFor();
    check((await page.getByRole("dialog").count()) === 0, `${engine}: choosing a result closes the search`);

    // The session ends, as it does after a week or when the password changes elsewhere.
    await context.clearCookies();
    // A page that asks the server on a timer notices by itself; otherwise the next page does.
    await menu.getByRole("link", { name: "Linux servers", exact: true }).click({ timeout: 3000 }).catch(() => {});
    await page.getByRole("heading", { name: "Sign in to IBRAMENU" }).waitFor();
    check(await page.getByText("You've been signed out.").count(), `${engine}: an ended session says so on the sign-in page`);
    const left = new URL(page.url()).pathname;
    await signIn(page);
    await settled(page);
    check(new URL(page.url()).pathname === left && left !== "/", `${engine}: signing in again returns to the same page (${left})`);

    // The scripts arrive compressed. The first one in the page is the few lines of theme.js, sent as they are.
    const script = await page.evaluate(() => document.querySelector("script[type=module][src]")?.getAttribute("src"));
    const answer = await context.request.get(site + script, { headers: { "Accept-Encoding": "gzip" } });
    check(answer.headers()["content-encoding"] === "gzip", `${engine}: the script is sent compressed`);
    await context.close();
  } finally {
    await browser.close();
  }

}

if (failures.length > 0) {
  console.log(`FAIL  ${failures.length} of ${checks} checks in the browser`);
  process.exit(1);
}
console.log(`ok    ${checks} checks in ${chosen.join(", ")}: every page on three screens, the accessibility scan, the search, moving between pages, and the phone install`);
