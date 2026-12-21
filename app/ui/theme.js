// The system's theme, as HeroUI takes it, set before the first paint and as it changes. A file of its own, as the
// app's CSP allows no inline script.
const dark = matchMedia("(prefers-color-scheme: dark)");
function setTheme() {
  const theme = dark.matches ? "dark" : "light";
  document.documentElement.className = theme;
  document.documentElement.dataset.theme = theme;
}

dark.addEventListener("change", setTheme);
setTheme();
