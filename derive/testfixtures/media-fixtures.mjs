// node media-fixtures.mjs <dir>
//
// Writes every media fixture of Spiffa's tests into dir, from ffmpeg's lavfi sources alone, so two runs give identical
// bytes. Go tests reach them through derivetest.MediaFixtures, page tests through harness.mjs mediaFixtures. The ffmpeg
// is SPIFFA_FFMPEG's, else the one on the PATH.
//
// Every video frame carries its number, 0-based, as 8 black or white blocks across the top 40 rows, the most significant
// bit on the left (white is a 1), so a test reads the frame from its pixels.
//
// The count-24* files are lossless and bit-exact: libx264 -qp 0 with -fflags +bitexact -flags:v +bitexact
// -flags:a +bitexact -map_metadata -1. The frame hash tests need decoded frames byte-identical to the source outside an
// edit, which a lossy encode breaks around the edit (lookahead, mbtree and B-frames spread a change over its
// neighbours); the bitexact flags leave out the version and time stamps, so a second run writes the same bytes. ffmpeg
// 8.0.1's libx264 turns B-frames off when lossless, even with -bf 3, so the source with B-frames is the separate lossy
// count-24-bf.mp4.
//
// count-24-source.framemd5 is ffmpeg's framemd5 of the lavfi source itself, which the encoded files' decoded frames are
// checked against.

import { spawnSync } from 'node:child_process';
import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';

const dir = process.argv[2];
if (!dir || process.argv.length > 3) {
  console.error('usage: node media-fixtures.mjs <dir>');
  process.exit(2);
}
const ffmpeg = process.env.SPIFFA_FFMPEG || 'ffmpeg';
for (const room of ['today', 'a']) mkdirSync(path.join(dir, 'room', room), { recursive: true });

// runs ffmpeg in dir and answers what it wrote to stdout
function ff(...args) {
  const { error, status, signal, stdout, stderr } = spawnSync(ffmpeg, ['-nostdin', '-hide_banner', '-loglevel', 'error', '-y', ...args], { cwd: dir });
  if (error || status !== 0) {
    console.error(`${ffmpeg} ${args.join(' ')}: ${error ? error.message : `exit ${status ?? signal}`}\n${stderr ?? ''}`);
    process.exit(1);
  }
  return stdout;
}
const inDir = (name) => path.join(dir, name);
const exact = ['-fflags', '+bitexact', '-flags:v', '+bitexact', '-flags:a', '+bitexact', '-map_metadata', '-1'];
const lossless = ['-c:v', 'libx264', '-qp', '0', '-pix_fmt', 'yuv420p'];
const pcm = ['-c:a', 'pcm_s16le', '-ar', '48000', '-ac', '2'];
const aac = ['-c:a', 'aac', '-shortest'];
// an input made by ffmpeg's filters
const lavfi = (source) => ['-f', 'lavfi', '-i', source];

// the numbered frames, a moving ramp below the blocks
function count(size, rate, seconds) {
  const bit = 'mod(floor(N/pow(2,7-floor(X*8/W))),2)';
  return `color=c=gray:s=${size}:r=${rate}:d=${seconds},format=yuv420p,geq=lum='if(lt(Y,40),255*${bit},16+mod(X+2*Y+4*N,220))':cb=128:cr=128`;
}
const count24 = count('320x180', '24', 4);
const tone = 'sine=f=1000:r=48000:d=4';

// video
ff(...lavfi(count24), '-f', 'framemd5', ...exact, 'count-24-source.framemd5');
ff(...lavfi(count24), ...lavfi(tone), ...lossless, ...aac, ...exact, 'count-24.mp4');
ff(...lavfi(`${count24},trim=start_frame=12,setpts=PTS-STARTPTS`), ...lavfi(`${tone},atrim=start=0.5,asetpts=PTS-STARTPTS`),
  ...lossless, ...aac, ...exact, 'count-24-trim.mp4');
ff(...lavfi(`${count24},negate=enable='eq(n,30)'`), ...lavfi(tone), ...lossless, ...aac, ...exact, 'count-24-edit.mp4');
ff(...lavfi(count24), ...lossless, ...exact, 'count-24-noaudio.mp4');
ff(...lavfi(count24), ...lavfi(tone), '-c:v', 'libx264', '-crf', '20', '-bf', '3', '-pix_fmt', 'yuv420p', ...aac, ...exact, 'count-24-bf.mp4');
writeFileSync(inDir('corrupt.mp4'), readFileSync(inDir('count-24.mp4')).subarray(0, 8192));
// frames alternately 41.7 and 25 ms apart: ffprobe reads r 45/1 and avg about 29.91, which the review rate snaps to
// 29.97
ff(...lavfi(`${count('320x180', '30000/1001', 4)},settb=1/90000,setpts='(N*1001/30000+if(mod(N,2),0.0083,0))/TB'`),
  '-fps_mode', 'passthrough', '-enc_time_base:v', '1/90000', '-video_track_timescale', '90000', ...lossless, ...exact, 'vfr.mp4');
// stored 180 x 320, turned a quarter clockwise; the display matrix turns it back a quarter anticlockwise (rotation 90),
// upright at 320 x 180
ff(...lavfi(`${count('320x180', '24', 1)},transpose=clock`), ...lossless, ...exact, 'rotated-stored.mov');
ff('-display_rotation', '90', '-i', 'rotated-stored.mov', '-c', 'copy', ...exact, 'rotated.mov');
rmSync(inDir('rotated-stored.mov'));
ff(...lavfi(count('320x180', '24', 1)), '-c:v', 'prores_ks', '-pix_fmt', 'yuv422p10le', ...exact, 'prores.mov');
ff(...lavfi(`${count('320x180', '24', 1)},format=yuv420p10le`), '-c:v', 'libx265', '-crf', '18',
  '-x265-params', 'log-level=error:colorprim=bt2020:transfer=arib-std-b67:colormatrix=bt2020nc',
  '-color_primaries', 'bt2020', '-color_trc', 'arib-std-b67', '-colorspace', 'bt2020nc', '-tag:v', 'hvc1', ...exact, 'hlg.mp4');
ff(...lavfi(count('180x320', '24', 1)), ...lossless, ...exact, 'vertical-916.mp4');

// sound
ff(...lavfi(`${tone},volume=-20dB`), ...pcm, ...exact, 'tone-1k.wav');
ff('-i', 'tone-1k.wav', '-c:a', 'libopus', ...exact, 'tone-1k.opus');
ff('-i', 'tone-1k.wav', '-af', "volume=0:enable='between(t,2,2.5)'", ...pcm, ...exact, 'tone-1k-gap.wav');
const noise = (seconds) => `anoisesrc=seed=1:color=white:amplitude=0.1:r=48000:d=${seconds}`;
ff(...lavfi(noise(4)), ...pcm, ...exact, 'noise.wav');
ff('-i', 'noise.wav', '-af', 'adelay=1s:all=1', ...pcm, ...exact, 'noise-shift.wav');
ff('-i', 'noise.wav', '-af', "volume=0:enable='between(t,2,2.5)'", ...pcm, ...exact, 'noise-gap.wav');
ff('-i', 'noise.wav', ...lavfi('aevalsrc=0.1*sin(2*PI*200*t)|0.1*sin(2*PI*200*t):s=48000:d=4'),
  '-filter_complex', 'amix=inputs=2:normalize=0', ...pcm, ...exact, 'noise-hum.wav');
// 20 Hz to 20 kHz over 8 s, the frequency rising by equal ratios
ff(...lavfi('aevalsrc=0.5*sin(2*PI*20*8/log(1000)*(pow(1000\\,t/8)-1)):s=48000:d=8'), ...pcm, ...exact, 'sweep.wav');
ff(...lavfi('sine=f=440:r=48000:d=0.4'), ...pcm, ...exact, 'short.wav');
ff(...lavfi('anullsrc=r=48000:cl=stereo'), '-t', '2', ...pcm, ...exact, 'silence.wav');
// a 44-byte header that claims 10 s, then 1 s of samples
ff(...lavfi(noise(10)), ...pcm, ...exact, 'trunc-whole.wav');
writeFileSync(inDir('trunc.wav'), readFileSync(inDir('trunc-whole.wav')).subarray(0, 44 + 48000 * 4));
rmSync(inDir('trunc-whole.wav'));
// RIFF, the size of the rest, WAVE, then 4096 random bytes and no chunks
writeFileSync(inDir('garbage.wav'), Buffer.concat([
  Buffer.from('RIFF\x04\x10\x00\x00WAVE', 'latin1'),
  ff(...lavfi('anoisesrc=seed=1:r=48000'), '-af', 'atrim=end_sample=4096', '-ac', '1', '-f', 'u8', '-'),
]));

// the listening room: mixes today and a, situations near and far, and a reference for near
const room = (name, seed, colour) => ff(...lavfi(`anoisesrc=seed=${seed}:color=${colour}:amplitude=0.1:r=48000:d=3`), ...pcm, ...exact, `room/${name}`);
room('today/near.wav', 2, 'pink');
room('today/far.wav', 3, 'brown');
room('a/near.wav', 4, 'blue');
room('a/far.wav', 5, 'violet');
room('ref-near.wav', 6, 'white');
