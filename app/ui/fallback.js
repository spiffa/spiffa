// Shows the app's own page's state for the URL's fragment, a section's data-state and after a ? what the app says in
// it, such as #failed?why=…&do=…&said=…; any other shows #starting. The query tells what holds for the app wherever it
// is: ?os= the system, for the elements with a data-os, and ?cli=1 that the app carries the spiffa command (data-cli
// yes, else no). An element with a data-if shows where the fragment has that word. The app moves between the states by
// changing the fragment. The page is drawn by app/tools/ui.mjs.
function show() {
  const [wanted, words] = location.hash.slice(1).split("?", 2);
  const sections = [...document.querySelectorAll("section[data-state]")];
  const state = sections.some((section) => section.dataset.state === wanted) ? wanted : "starting";
  for (const section of sections) section.hidden = section.dataset.state !== state;

  const app = new URLSearchParams(location.search);
  const says = new URLSearchParams(words);
  const cli = app.get("cli") ? "yes" : "no";
  for (const element of document.querySelectorAll("[data-os], [data-cli], [data-if]")) {
    const { os = app.get("os"), cli: needs = cli, if: word } = element.dataset;
    element.hidden = os !== app.get("os") || needs !== cli || (word !== undefined && !says.get(word));
  }

  for (const element of document.querySelectorAll("[data-say]")) {
    const text = says.get(element.dataset.say) ?? "";
    element.hidden = text === "";
    // as text, never as HTML; what is between backquotes is to be entered or opened as it is
    element.replaceChildren(...text.split("`").map((part, i) => (i % 2 ? code(part) : part)));
  }
}

function code(text) {
  const element = document.createElement("code");
  element.className = CODE;
  element.classList.remove("whitespace-nowrap");
  element.textContent = text;
  return element;
}

// as the page's own (app/ui-src/Page.jsx), whose classes are all that page.css has
const CODE = document.querySelector("code").className;

addEventListener("hashchange", show);
show();
