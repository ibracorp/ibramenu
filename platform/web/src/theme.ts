/**
 * Light or dark. IBRAMENU follows the device unless the person chose one here.
 * The choice is kept in this browser only (localStorage), so a phone can be
 * dark while a PC stays light, and it is never sent to the server.
 *
 * The colours themselves are in style.css: every one is light-dark(a, b), and
 * data-theme on the page's root says which of the two to use. public/theme.js
 * sets it before the page is drawn.
 */
export type Theme = "light" | "dark" | "device";

const key = "ibramenu theme";

/** The colour of the bar at the top, which a phone and an installed app continue above the page. */
const bar = { light: "#ffffff", dark: "#19121b" };

export function chosenTheme(): Theme {
  try {
    const kept = window.localStorage.getItem(key);
    return kept === "light" || kept === "dark" ? kept : "device";
  } catch {
    return "device"; // a browser that keeps nothing follows the device
  }
}

/** Shows the page in the theme, without keeping it. */
export function showTheme(theme: Theme) {
  const root = document.documentElement;
  if (theme === "device") delete root.dataset.theme;
  else root.dataset.theme = theme;
  // index.html has one theme-color for a light device and one for a dark one.
  for (const scheme of ["light", "dark"] as const) {
    const colour = document.querySelector(`meta[name="theme-color"][media*="${scheme}"]`);
    colour?.setAttribute("content", bar[theme === "device" ? scheme : theme]);
  }
}

/** Shows the theme and keeps it for the next visit from this browser. */
export function chooseTheme(theme: Theme) {
  showTheme(theme);
  try {
    if (theme === "device") window.localStorage.removeItem(key);
    else window.localStorage.setItem(key, theme);
  } catch {
    // Without storage, the choice lasts as long as the page is shown.
  }
}
