import { addressHandle, NO_PROJECT, otherAsset } from "./project.js";

// a link's type worded from the asset on screen: [when it links out, when another asset links to it]
const WORDS = {
  made_from: ["Made from", "Used to make"],
  implements: ["Implements", "Implemented by"],
  plans: ["Plans", "Planned by"],
  part_of: ["Part of", "Parts"],
  replaces: ["Replaces", "Replaced by"],
  uses: ["Uses", "Used by"],
  reference: ["References", "Referenced by"],
  related: ["Related", "Related"],
};

// The links (api.Link) of the asset `slug` on screen, from its own side, the page's project being the address's
// (NO_PROJECT at /p/-/…): the other asset by its project and slug, never its slug alone (two projects' char-06 stay
// two, and a link to another project's asset of the page's own slug is that asset): `slug`, `handle` ("" for no
// project), `project` (its handle, NO_PROJECT for none), `name` (the slug when it is in the page's project, else
// <project>:<slug>, which the API reads as that project's asset), `url` (its page, in its project), the version the
// link names there (`n`, 0: the whole asset), the words for the link, and its note.
export function linkedOf(slug, links) {
  const page = addressHandle() ?? NO_PROJECT;
  return (links ?? []).map((l) => {
    const out = l.from === slug && (l.fromHandle || NO_PROJECT) === page;
    const other = { slug: out ? l.to : l.from, handle: (out ? l.toHandle : l.fromHandle) ?? "", n: out ? l.toVersion : l.fromVersion };
    const project = other.handle || NO_PROJECT;
    return {
      id: l.id,
      ...other,
      project,
      name: project === page ? other.slug : `${project}:${other.slug}`,
      url: otherAsset(other.handle, other.slug).url(other.n),
      type: l.type,
      out,
      words: WORDS[l.type][out ? 0 : 1],
      note: l.note,
    };
  });
}

// the asset on screen's slug and the project and slug of each asset its links name (linkHandles)
let linked = { slug: null, others: [] };

// keeps, for the asset `slug` on screen, each asset its links (api.Link) name, by its project and slug (links.js
// linkedOf), so an old address naming another asset by its slug alone is asked in that asset's project when exactly
// one link has the slug; linkHandles(null, []) forgets them
export function linkHandles(slug, links) {
  linked = { slug, others: slug === null ? [] : linkedOf(slug, links) };
}

// the slug of the asset whose page the address is (/p/<h>/a/<slug>[/v/<n>], or the old /a/…), null for none
const pageSlug = () => globalThis.location?.pathname.match(/^\/(?:p\/[^/]+\/)?a\/(.+?)(?:\/v\/\d+)?\/?$/)?.[1] ?? null;

// The project an API address of another asset than the one on screen names by its slug alone, as api() asks for it:
// the project of the one asset of that slug the links name (linkHandles); null, the page's own project, for the asset
// on screen, an asset named <project>:<slug> (the API reads it so), a lineup's member and any other unlinked asset,
// and a slug two linked projects have.
export function otherProject(slug) {
  if (slug === pageSlug() || slug.includes(":") || linked.slug !== pageSlug()) return null;
  const projects = new Set(linked.others.filter((o) => o.slug === slug).map((o) => o.project));
  return projects.size === 1 ? [...projects][0] : null;
}
