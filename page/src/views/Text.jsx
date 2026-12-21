import { GeneralComposer } from "../Conversation.jsx";
import TextViewer from "../text/TextViewer.jsx";

// The page's text chunk (ui-spec.md section 30): Asset.jsx loads this file only when a text's Review tab is shown, or
// any asset's text file opened with ?file= (views/index.js), so react-markdown never weighs on the rest of the page. It
// takes views/Model.jsx's props: the text viewer, with its passage notes among `threads`, over the general composer. A
// version compared with it (?vs=) is `other` ({label, version} or {label, error}) of the asset `comparing` names, and
// the viewer draws the two compared (text/Compare.jsx).
export default function TextView({ asset, version, label, other, comparing, general, threads, open }) {
  return (
    <div className="flex flex-col gap-10">
      <TextViewer asset={asset} version={version} label={label} other={other} comparing={comparing} threads={threads} open={open} />
      <GeneralComposer general={general} />
    </div>
  );
}
