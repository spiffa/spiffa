import { GeneralComposer } from "../Conversation.jsx";
import { BackLink } from "../media/MediaState.jsx";
import VideoViewer, { noVideo, videosOf } from "../video/VideoViewer.jsx";

// The page's video chunk (ui-spec.md section 33): Asset.jsx loads this file only when a video's Review tab is shown, or
// any asset's video file opened with ?file= (views/index.js), so the media libraries never weigh on the rest of the
// page. A video plays its playable copy, the server's proxy, never its original, in the video viewer
// (video/VideoViewer.jsx), with a version compared with it (?vs=) on the same transport.

// The Review tab of a video asset, and of a video of any asset that ?file= names, with the way back to its own Review
// on an asset of another kind; a version compared with it (`other`, {label, version} or {label, error}) shows in the
// viewer beside or over it. It takes views/index.js's props; `threads`, `open` and `goTo` are the viewer's notes'.
export default function VideoView({ asset, version, label, other, general, threads, open, goTo }) {
  const videos = videosOf(version);
  return (
    <div className="flex flex-col gap-10">
      <div className="flex flex-col gap-3">
        {asset.kind !== "video" && <BackLink kind={asset.kind} />}
        {noVideo(version, videos) ?? <VideoViewer asset={asset} version={version} videos={videos} label={label} other={other} threads={threads} open={open} goTo={goTo} />}
      </div>
      <GeneralComposer general={general} />
    </div>
  );
}
