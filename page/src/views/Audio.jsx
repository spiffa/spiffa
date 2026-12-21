import AudioViewer from "../audio/AudioViewer.jsx";

// The page's sound chunk (ui-spec.md section 34): Asset.jsx loads this file only when a sound's Review tab is shown, or
// any asset's sound file opened with ?file= (views/index.js), so wavesurfer.js never weighs on the rest of the page.
// A sound shows in the audio viewer (audio/AudioViewer.jsx). It takes views/index.js's props.
export default function AudioView(props) {
  return <AudioViewer {...props} />;
}
