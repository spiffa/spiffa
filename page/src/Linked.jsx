import { Button, Link } from "@heroui/react";
import { linkedOf } from "./links.js";
import { assetName, NO_PROJECT } from "./project.js";

export { linkedOf };

// The side panel's Linked (ui-spec.md section 14): each linked asset opens in its own project, or is compared with
// this one; one in another project than the page's names that project.
export default function Linked({ slug, links, onCompare }) {
  const rows = linkedOf(slug, links);
  if (rows.length === 0) return null;
  const groups = new Map();
  for (const r of rows) groups.set(r.words, [...(groups.get(r.words) ?? []), r]);
  return (
    <section aria-labelledby="linked-title" className="flex flex-col gap-1">
      <h2 id="linked-title" className="px-2 text-nav font-medium text-muted">
        Linked
      </h2>
      {[...groups].map(([words, list]) => (
        <div key={words} className="flex flex-col">
          <h3 className="px-2 pt-2 pb-1 text-xs font-medium text-muted">{words}</h3>
          <ul className="flex flex-col">
            {list.map((r) => (
              <li key={r.id} className="flex min-h-8 items-center gap-2 py-0.5 ps-2">
                <div className="flex min-w-0 flex-1 flex-col">
                  <Link href={r.url} className="max-w-full text-nav">
                    <span className="block truncate">{`${r.slug}${r.n ? ` v${r.n}` : ""}`}</span>
                  </Link>
                  {r.name !== r.slug && <span className="truncate text-xs text-muted">{r.project === NO_PROJECT ? "No project" : r.project}</span>}
                  {r.note && <span className="truncate text-xs text-muted">{r.note}</span>}
                </div>
                <Button size="sm" variant="ghost" aria-label={`Compare with ${assetName(r.name)}`} onPress={() => onCompare({ slug: r.name, n: r.n })}>
                  Compare
                </Button>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </section>
  );
}
