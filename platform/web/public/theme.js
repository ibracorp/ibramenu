// Light or dark, as chosen on this device, before the page is drawn: without
// this, a person who chose the other one than their device would see a flash
// of the wrong colours at every load. It is a file of its own because the
// security policy allows no script inside the page. src/theme.ts does the rest.
try {
  var chosen = window.localStorage.getItem("ibramenu theme");
  if (chosen === "light" || chosen === "dark") document.documentElement.dataset.theme = chosen;
} catch (error) {
  // A browser that keeps nothing follows the device.
}
