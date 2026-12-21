import { useMemo } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { tableVariants, Tooltip, Typography } from "@heroui/react";
import { sourceSpans } from "./sourceSpans.js";

// whether a link leaves Spiffa: it names its scheme (react-markdown's default urlTransform has already emptied an unsafe
// one), so it opens in a new tab; anything else is a path of the text's own repository
const isExternal = (href) => /^[a-z][a-z0-9+.-]*:/i.test(href ?? "");

// a link (ui-spec.md section 30): an external one opens in a new tab; a relative one is plain text, its path in a Tooltip
function Anchor({ href, children }) {
  if (isExternal(href)) {
    return (
      <a href={href} target="_blank" rel="noreferrer">
        {children}
      </a>
    );
  }
  if (!href) return <span>{children}</span>;
  return (
    <Tooltip delay={300}>
      <Tooltip.Trigger role="presentation" tabIndex={-1}>
        {children}
      </Tooltip.Trigger>
      <Tooltip.Content>{href}</Tooltip.Content>
    </Tooltip>
  );
}

const table = tableVariants();

// HeroUI's prose sets the type; these add the spacing between blocks it leaves out, the code blocks of section 30 and
// tables in HeroUI's Table's styles. An image is never fetched: it shows as a muted "[image: alt]".
const COMPONENTS = {
  h1: ({ node, ...props }) => <h1 className="mt-10 mb-4 first:mt-0" {...props} />,
  h2: ({ node, ...props }) => <h2 className="mt-10 mb-4 first:mt-0" {...props} />,
  h3: ({ node, ...props }) => <h3 className="mt-8 mb-3 first:mt-0" {...props} />,
  h4: ({ node, ...props }) => <h4 className="mt-6 mb-2 first:mt-0" {...props} />,
  h5: ({ node, ...props }) => <h5 className="mt-6 mb-2 first:mt-0" {...props} />,
  h6: ({ node, ...props }) => <h6 className="mt-6 mb-2 first:mt-0" {...props} />,
  p: ({ node, ...props }) => <p className="my-4 first:mt-0" {...props} />,
  pre: ({ node, ...props }) => (
    <pre
      className="my-4 overflow-x-auto rounded-2xl bg-surface-secondary p-4 font-mono text-code [&_code]:bg-transparent [&_code]:p-0 [&_code]:text-code"
      {...props}
    />
  ),
  a: ({ node, href, children }) => <Anchor href={href}>{children}</Anchor>,
  img: ({ alt }) => <span className="text-muted">{`[image: ${alt ?? ""}]`}</span>,
  table: ({ node, ...props }) => (
    <div className={`${table.base()} my-4`}>
      <div className={table.scrollContainer()}>
        <table className={table.content()} {...props} />
      </div>
    </div>
  ),
  thead: ({ node, ...props }) => <thead className={table.header()} {...props} />,
  tbody: ({ node, ...props }) => <tbody className={table.body()} {...props} />,
  tr: ({ node, ...props }) => <tr className={table.row()} {...props} />,
  th: ({ node, ...props }) => <th className={table.column()} {...props} />,
  td: ({ node, ...props }) => <td className={table.cell()} {...props} />,
};

// a text of Spiffa's own whose headings have their anchors (Docs.jsx): a link to one of them leads there
const WITH_SECTIONS = { ...COMPONENTS, a: ({ node, href, children }) => (href?.startsWith("#") ? <a href={href}>{children}</a> : <Anchor href={href}>{children}</Anchor>) };

const REMARK = [remarkGfm];
const REHYPE = [sourceSpans];

// A markdown text drawn (ui-spec.md section 30): GitHub's markdown, raw HTML shown as text (no rehype-raw), and every
// drawn text stamped with its source range (text/sourceSpans.js), moved by `base` for a block drawn from its slice of
// a longer source (text/Compare.jsx). With `sections` the text's links to its own headings work.
export default function Markdown({ source, base = 0, sections = false }) {
  const rehype = useMemo(() => (base ? [[sourceSpans, { base }]] : REHYPE), [base]);
  return (
    <Typography.Prose>
      <ReactMarkdown remarkPlugins={REMARK} rehypePlugins={rehype} components={sections ? WITH_SECTIONS : COMPONENTS}>
        {source}
      </ReactMarkdown>
    </Typography.Prose>
  );
}
