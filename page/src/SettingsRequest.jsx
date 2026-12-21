import { useMemo, useState } from "react";
import { Disclosure } from "@heroui/react";
import { TriangleExclamation } from "@gravity-ui/icons";
import { createTwoFilesPatch } from "diff";
import { highlightFile, parseDiff } from "./diff.js";
import { settingsFiles, wideningWords } from "./requests.js";

const MINUS = "−";

// A settings request's details in its row (ui-spec.md section 23): each widening as a warning line, then a diff of each
// file it changes, collapsed but for the first. `ask` is the request's api.SettingsAsk; `id` keys the files' highlight.
export default function SettingsRequest({ id, ask }) {
  const files = useMemo(() => settingsFiles(ask), [ask]);
  return (
    <>
      {ask.widens.length > 0 && (
        <ul className="flex flex-col gap-1">
          {ask.widens.map((w) => {
            const words = wideningWords(w);
            return (
              <li key={words} className="flex items-start gap-2 text-xs text-warning">
                <TriangleExclamation className="mt-0.5 size-3.5 shrink-0" aria-hidden />
                <span className="wrap-anywhere">{words}</span>
              </li>
            );
          })}
        </ul>
      )}
      {files.length > 0 && (
        <div className="flex flex-col gap-2">
          {files.map((f, i) => (
            <FileDiff key={f.name} id={id} file={f} open={i === 0} />
          ))}
        </div>
      )}
    </>
  );
}

// One file's unified diff (the diff package's createTwoFilesPatch) drawn as Files changed draws one, in a Disclosure
function FileDiff({ id, file, open }) {
  const [expanded, setExpanded] = useState(open);
  const parsed = useMemo(() => parseDiff(createTwoFilesPatch(file.name, file.name, file.before, file.after))[0], [file]);
  const html = highlightFile(`settings:${id}`, parsed);
  return (
    <Disclosure isExpanded={expanded} onExpandedChange={setExpanded} className="rounded-xl border border-separator">
      <Disclosure.Heading>
        <Disclosure.Trigger className="flex w-full items-center gap-3 px-3 py-2 text-start">
          <span className="min-w-0 flex-1 truncate font-mono text-xs">{file.name}</span>
          <span className="font-mono text-xs text-success tabular-nums">{`+${parsed.added}`}</span>
          <span className="font-mono text-xs text-danger tabular-nums">{`${MINUS}${parsed.deleted}`}</span>
          <Disclosure.Indicator />
        </Disclosure.Trigger>
      </Disclosure.Heading>
      <Disclosure.Content>
        <Disclosure.Body className="overflow-hidden rounded-b-xl">
          {expanded && (
            <table className="diff" aria-label={`Changes to ${file.name}`}>
              <colgroup>
                <col className="ln" />
                <col className="ln" />
                <col className="mk" />
                <col />
              </colgroup>
              <tbody>
                {parsed.rows.map((row, i) =>
                  row.kind === "hunk" ? (
                    <tr key={i} className="hunk">
                      <td className="num" colSpan={2} />
                      <td className="mark" />
                      <td className="code">{row.text}</td>
                    </tr>
                  ) : (
                    <tr key={i} className={row.kind}>
                      <td className="num">{row.old}</td>
                      <td className="num">{row.new}</td>
                      <td className="mark">{row.mark === "-" ? MINUS : row.mark}</td>
                      {html[i] === null ? <td className="code">{row.code}</td> : <td className="code" dangerouslySetInnerHTML={{ __html: html[i] }} />}
                    </tr>
                  ),
                )}
              </tbody>
            </table>
          )}
        </Disclosure.Body>
      </Disclosure.Content>
    </Disclosure>
  );
}
