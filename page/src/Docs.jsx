import { useEffect, useRef } from "react";
import Chrome from "./Chrome.jsx";
import Markdown from "./text/Markdown.jsx";
import { NAME } from "./api.js";
import { slugOf } from "./docs.js";
import source from "../../docs/remote-access.md";

// The documentation of remote access (/docs/remote-access), from the repository's docs, built into the page: it opens
// while the machine is offline, and on every install. Its sections have the anchors GitHub and the website give them.
export default function Docs() {
  const text = useRef(null);
  useEffect(() => {
    document.title = `Remote access · ${NAME}`;
    for (const heading of text.current.querySelectorAll("h2, h3")) heading.id = slugOf(heading.textContent);
    const go = () => document.getElementById(location.hash.slice(1))?.scrollIntoView();
    go();
    addEventListener("hashchange", go);
    return () => removeEventListener("hashchange", go);
  }, []);
  return (
    <>
      <Chrome />
      <main className="list-column px-4 pt-6 pb-24 lg:px-8">
        {/* long names break; a table keeps its words whole and scrolls in its own box */}
        <div ref={text} className="max-w-3xl wrap-anywhere [&_:is(h2,h3)]:scroll-mt-20 [&_table]:min-w-[720px] [&_table]:wrap-normal">
          <Markdown source={source} sections />
        </div>
      </main>
    </>
  );
}
