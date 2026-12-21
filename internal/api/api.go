// Package api holds the JSON the server answers with and the CLI reads.
// Assets are named by their slugs and versions by their numbers.
package api

import (
	"cmp"
	"encoding/json"
	"strconv"

	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/projectfile"
)

// NoProject is the handle in the addresses of the assets in no project,
// /p/-/a/<slug>, which no project takes (the service's NoProjectRef).
const NoProject = "-"

// AssetURL is the page of an asset of the project with that handle on the
// server at base, such as http://127.0.0.1:7531, or of version n of it when
// n is above 0: /p/<handle>/a/<slug> or /p/<handle>/a/<slug>/v/<n>. An
// asset in no project (handle "") has the address /p/-/a/<slug>[/v/<n>]
// (NoProject), which no project's asset of the slug takes. The page's
// routes, the CLI and the MCP answers all take their links from here.
func AssetURL(base, handle, slug string, n int) string {
	return ProjectURL(base, cmp.Or(handle, NoProject)) + "a/" + slug + version(n)
}

// OldAssetURL is the old address of an asset, /a/<slug>[/v/<n>], which
// leads to it by its slug alone (to the project list of the slug when
// several projects have it): a link for when the project is not known.
func OldAssetURL(base, slug string, n int) string {
	return base + "/a/" + slug + version(n)
}

// version is the /v/<n> of an address of version n, "" for n 0.
func version(n int) string {
	if n > 0 {
		return "/v/" + strconv.Itoa(n)
	}
	return ""
}

// ProjectURL is the Assets page of the project with that handle,
// /p/<handle>/, and for the handle "" the project list, /projects.
func ProjectURL(base, handle string) string {
	if handle == "" {
		return base + "/projects"
	}
	return base + "/p/" + handle + "/"
}

// ThreadURL is a thread on the page of version n of an asset: the version's
// address with #t- and the thread id's first 8 characters.
func ThreadURL(base, handle, slug string, n int, threadID string) string {
	return AssetURL(base, handle, slug, n) + "#t-" + threadID[:min(8, len(threadID))]
}

// RequestURL is a request's row in the Requests view of the project with
// that handle, /p/<handle>/requests, or of a machine request (handle "")
// /requests, with #r- and the request id's first 8 characters.
func RequestURL(base, handle, id string) string {
	page := base + "/requests"
	if handle != "" {
		page = ProjectURL(base, handle) + "requests"
	}
	return page + "#r-" + id[:min(8, len(id))]
}

// Links are the two links to a page of Spiffa: Local, on the local
// machine, and Remote, at the remote address, which only paired devices
// open; "" while remote access is off or down.
type Links struct {
	Local  string `json:"local"`
	Remote string `json:"remote"`
}

// LinksFor are the links to a page on the server at base and at the remote
// address remoteHost ("" while there is none): for the slug "" the
// Assets page of the project with that handle (ProjectURL), else the asset
// at its newest for n 0 or version n, and with a thread id its thread
// there (ThreadURL).
func LinksFor(base, remoteHost, handle, slug string, n int, threadID string) Links {
	l := Links{Local: pageURL(base, handle, slug, n, threadID)}
	if remoteHost != "" {
		l.Remote = pageURL("https://"+remoteHost, handle, slug, n, threadID)
	}
	return l
}

// pageURL is a page of LinksFor on the server at base.
func pageURL(base, handle, slug string, n int, threadID string) string {
	switch {
	case slug == "":
		return ProjectURL(base, handle)
	case threadID != "":
		return ThreadURL(base, handle, slug, n, threadID)
	}
	return AssetURL(base, handle, slug, n)
}

// LinkAnswer answers GET /api/link: a page's Links, and whether remote
// access is "up", "off" or "down", with Why it is off or down.
type LinkAnswer struct {
	Links
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
}

// Health tells which Spiffa server answers on the port, and where it keeps its
// data.
type Health struct {
	OK bool `json:"ok"`
	// Starting is true, and OK false, while the server has its port and is
	// not ready: it waits for the one before it, or opens its database. Only
	// Version, PID, Home, Log and Local are told then, with a 503, and whether
	// it migrates its database (Migrating), which nothing is to cut short.
	Starting  bool   `json:"starting,omitempty"`
	Migrating bool   `json:"migrating,omitempty"`
	Version   string `json:"version"`
	PID       int    `json:"pid"`
	Home      string `json:"home"`
	// Remote is how remote access is, its address as the last read found it.
	Remote RemoteStatus `json:"remote"`
	// Log is where the server's log goes: journalctl --user -u spiffa when
	// systemd runs it as spiffa install's unit, else the server.log of its
	// home.
	Log string `json:"log"`
	// Local is true on the local listener; remote health (RemoteHealth) has
	// no such field, so a page can tell where it is.
	Local bool `json:"local"`
	// UploadMax is the most bytes a file uploaded through tus may have
	// (SPIFFA_UPLOAD_MAX); remote health tells it too.
	UploadMax int64 `json:"uploadMax"`
	// Programs are the ones the server runs, which a window's own may not be.
	Programs *ServerPrograms `json:"programs,omitempty"`
}

// Making is what Spiffa has to make of thumbnails, previews and the like: once
// its queue has Begun, how many it queued Again as the server started, which an
// earlier one left or could not make with its tools, how many are Queued now or
// run, and how many failed for want of a tool that the server found as it
// started (Wanting), which a restart makes.
type Making struct {
	Begun   bool `json:"begun"`
	Again   int  `json:"again"`
	Queued  int  `json:"queued"`
	Wanting int  `json:"wanting"`
}

// ServerPrograms are the programs that a server runs, each by its absolute
// path, "" for one it does not find; Chromium is SPIFFA_CHROMIUM's. DeriveDir
// holds the tools it makes thumbnails with, and BuildPath is the PATH it runs
// them with.
type ServerPrograms struct {
	Git       string `json:"git"`
	Node      string `json:"node"`
	FFmpeg    string `json:"ffmpeg"`
	FFprobe   string `json:"ffprobe"`
	Chromium  string `json:"chromium"`
	DeriveDir string `json:"deriveDir"`
	BuildPath string `json:"buildPath"`
}

// RemoteStatus is how remote access is, as local health alone tells it.
type RemoteStatus struct {
	// Mode is SPIFFA_REMOTE: off, quick-tunnel, url or direct.
	Mode string `json:"mode"`
	// Stable tells that the address stays, as the settings give it.
	Stable bool `json:"stable"`
	// Host is the address devices open, "" while there is none, and Listen
	// the remote listener's.
	Host   string `json:"host,omitempty"`
	Listen string `json:"listen,omitempty"`
	// Listening tells that the remote listener is up.
	Listening bool `json:"listening"`
	// Why is why remote access is off or down, "" while it is up.
	Why string `json:"why,omitempty"`
	// Public tells that other networks may reach the remote listener.
	Public bool `json:"public,omitempty"`
	// Certificate is what direct mode serves.
	Certificate *Certificate `json:"certificate,omitempty"`
}

// RemoteAccess is remote access as the owner turns it on and off in Devices.
type RemoteAccess struct {
	// Mode is as RemoteStatus has it.
	Mode string `json:"mode"`
	// Step is what turning it on is at, "download" of cloudflared, "start" of
	// it, "address", the wait for the tunnel's, or "answer", the wait until
	// that answers; "off" as it is turned off; "" when nothing turns. Done of Total bytes are downloaded, 0 of 0 when
	// nothing is.
	Step  string `json:"step"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
	// Unfinished tells that remote access is off, but that turning it off left
	// something, such as a tunnel that did not end: Why tells what, and turning
	// it off again tries again.
	Unfinished bool `json:"unfinished"`
	// Why is why the last turn did not work, on or off, and what to do, in
	// plain sentences, "" when it did. Detail is the technical line to it, and
	// Help the section of the page's /docs/remote-access that has a way round,
	// each "" for none.
	Why    string `json:"why"`
	Detail string `json:"detail"`
	Help   string `json:"help"`
	// Download is how many bytes turning it on downloads, 0 for none.
	Download int64 `json:"download"`
	// Fixed is why it is not turned on or off here, "" when it is. CanTurnOff
	// tells that it can be turned off all the same or as ever: a quick tunnel
	// of this home's is there, whatever the settings say by now.
	Fixed      string `json:"fixed"`
	CanTurnOff bool   `json:"canTurnOff"`
	// Settings is what in spiffa.env does not read, and where, "" for nothing:
	// remote access is turned off all the same, but not on, and Spiffa does
	// not start again until it is mended.
	Settings string `json:"settings"`
}

// RemoteHealth is the health a paired device gets: that the server answers,
// its version, the most an upload may be, and whether the remote address
// stays. It tells nothing of the local machine.
type RemoteHealth struct {
	OK        bool   `json:"ok"`
	Version   string `json:"version"`
	UploadMax int64  `json:"uploadMax"`
	// Remote is RemoteStatus' mode and whether its address stays.
	Remote struct {
		Mode   string `json:"mode"`
		Stable bool   `json:"stable"`
	} `json:"remote"`
}

// AssetSummary is an asset as the asset list shows it.
type AssetSummary struct {
	Slug    string `json:"slug"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Project string `json:"project"`
	// Handle is the handle of its project in addresses (AssetURL), "" for
	// an asset in no project.
	Handle string `json:"handle"`
	// Repo is a code review's checkout: the folder it was opened in; empty
	// for other kinds.
	Repo string `json:"repo"`
	// Latest is the newest version that is neither a draft nor withdrawn;
	// nil when there is none.
	Latest *VersionBrief `json:"latest"`
	// Status is Latest's: in_review, approved, changes_requested or
	// declined; empty
	// without a version.
	Status string `json:"status"`
	// Open counts the open threads, Awaiting what awaits an agent's answer:
	// threads and versions. AwaitingOwner counts what the owner has to do:
	// Latest while it has no verdict, and the open threads an agent wrote
	// on last. An imported Latest awaits no verdict until something new
	// happens on the asset after the import: an agent's reply, a new
	// thread or a new version.
	Open          int    `json:"open"`
	Awaiting      int    `json:"awaiting"`
	AwaitingOwner int    `json:"awaitingOwner"`
	Updated       string `json:"updated"`
	URL           string `json:"url"`
	// Thumb is the hash of Latest's thumbnail (/api/blobs/<thumb>): of its
	// first render:* or image picture, else of its model drawn in plain
	// Three.js; the newest made of that file, of any version, while the
	// latest's is made; empty for none.
	Thumb string `json:"thumb"`
	// Archived is when the asset was archived; "" when it is not.
	Archived string `json:"archived"`
	// EntryName is the name the project's assets.json entry in its main
	// folder gives the asset, which may differ from its slug; "" for none.
	EntryName string `json:"entryName,omitempty"`
	// EntryID is the id of the assets.json entry the asset is bound to, in
	// any checkout of its project; "" for none.
	EntryID string `json:"entryId,omitempty"`
	// NotInFile marks an asset of a project whose main folder has an
	// assets.json without its entry: a whole asset, not a code review,
	// neither archived nor a test asset (drafts only).
	NotInFile bool `json:"notInFile,omitempty"`
	// Category is the asset's category path, such as environment/trees; a
	// part shows its root's; "" for none.
	Category string `json:"category,omitempty"`
}

// VersionBrief is a version as a list shows it.
type VersionBrief struct {
	Number     int    `json:"number"`
	Label      string `json:"label"`
	Note       string `json:"note"`
	Author     string `json:"author"`
	AuthorKind string `json:"authorKind"`
	Created    string `json:"created"`
	// Status is in_review, approved, changes_requested, declined or
	// superseded.
	Status string `json:"status"`
	Draft  bool   `json:"draft"`
	// Withdrawn is a version taken back from review, kept as the evidence
	// of its verdicts: never the latest or the approved version, and it
	// supersedes and answers nothing.
	Withdrawn bool `json:"withdrawn,omitempty"`
	// Source says where the version came from, such as a branch, a commit
	// or the tool that made it.
	Source json.RawMessage `json:"source,omitempty"`
	// EntryVersion is the version number the asset's assets.json entry
	// gives this version on its accept, 0 for none.
	EntryVersion int `json:"entryVersion,omitempty"`
}

// AssetDetail is an asset with its versions, newest first, drafts included.
type AssetDetail struct {
	AssetSummary
	Description string         `json:"description"`
	Versions    []VersionBrief `json:"versions"`
	Links       []Link         `json:"links"`
	// Approved is the number of the newest approved version that is not
	// withdrawn; nil when none is.
	Approved *int `json:"approved"`
	// Meta is the asset's own data, such as a code review's repository and
	// branches.
	Meta json.RawMessage `json:"meta"`
	// SceneStyle is the scene style the asset is drawn with: the name of
	// one its project allows (meta.sceneStyle); "" for none, which is the
	// one style a project allows, if it allows one.
	SceneStyle string `json:"sceneStyle,omitempty"`
	// Entry is the asset's entry in its project's main folder's
	// assets.json; nil for none.
	Entry *AssetEntry `json:"entry,omitempty"`
	// Elsewhere are the other checkouts whose entry of the asset differs
	// from the main folder's.
	Elsewhere []EntryCopy `json:"elsewhere,omitempty"`
	// FileWarnings are the files an accepted entry lists that are not the
	// accepted version's bytes at their checkout's HEAD, as "<path> is not
	// v<N>'s <role>".
	FileWarnings []string `json:"fileWarnings,omitempty"`
	// FileProblem is what is wrong with the main folder's assets.json: that
	// it cannot be read, or its problems joined with "; ".
	FileProblem string `json:"fileProblem,omitempty"`
	// RenamedFrom is the slug the asset was read by, when that is a slug it
	// had before a rename; "" when it was read by its slug.
	RenamedFrom string `json:"renamedFrom,omitempty"`
	// Pending is the change of the asset's entry held for a branch, since
	// Spiffa never writes the main checkout; nil for none.
	Pending *PendingChange `json:"pending,omitempty"`
}

// AssetEntry is an asset's entry in a checkout's assets.json, with the
// folder and branch of that checkout ("" with no git). Uncommitted marks
// an entry that differs from the one at the checkout's HEAD.
type AssetEntry struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Kind        string     `json:"kind"`
	Use         string     `json:"use"`
	Status      string     `json:"status"`
	Version     int        `json:"version"`
	Files       []string   `json:"files"`
	Decisions   []Decision `json:"decisions"`
	Category    string     `json:"category,omitempty"`
	Folder      string     `json:"folder"`
	Branch      string     `json:"branch"`
	Uncommitted bool       `json:"uncommitted"`
}

// EntryCopy is what another checkout's assets.json holds of an asset, or,
// with Error, why that file cannot be read ("assets.json cannot be read:
// <why>").
type EntryCopy struct {
	Folder      string `json:"folder"`
	Branch      string `json:"branch"`
	Status      string `json:"status"`
	Version     int    `json:"version"`
	Uncommitted bool   `json:"uncommitted"`
	Error       string `json:"error,omitempty"`
}

// Decision is one entry of an asset's decision log in assets.json.
type Decision struct {
	ID      string     `json:"id"`
	Text    string     `json:"text"`
	From    []string   `json:"from"`
	Refs    []string   `json:"refs"`
	By      DecisionBy `json:"by"`
	At      string     `json:"at"`
	Updated string     `json:"updated,omitempty"`
}

// DecisionBy names who asked for a decision and which agent wrote it.
type DecisionBy struct {
	Asked string `json:"asked"`
	Agent string `json:"agent"`
}

// DecisionLog is an asset's decisions in the assets.json of Folder, the
// checkout an act on the asset writes.
type DecisionLog struct {
	Folder    string     `json:"folder"`
	Decisions []Decision `json:"decisions"`
}

// DecisionWrite is an agent's decision written: the Decision as it now
// is, the ids of the decisions it Retired, and the Write of assets.json.
type DecisionWrite struct {
	Decision Decision    `json:"decision"`
	Retired  []string    `json:"retired"`
	Write    AssetsWrite `json:"write"`
}

// SavedView is one of the owner's saved views of an asset, kept in its
// meta's views by its key, 1 to 9: the camera, as a model note's anchor
// gives it, the viewer's view keys (a model anchor's view: the named view,
// X-ray, concept picture, fit, figure, line and stand, plus its role,
// override and pose), and when it was saved. It is the body of PUT
// /api/assets/<slug>/-/views/<key>, whose updated the server sets.
type SavedView struct {
	Camera  json.RawMessage `json:"camera"`
	View    json.RawMessage `json:"view,omitempty"`
	Updated string          `json:"updated"`
}

// VersionDetail is a version with its files, a code version's commits, its
// verdicts and picks, oldest first. Its source is the brief's.
type VersionDetail struct {
	VersionBrief
	Files    []File          `json:"files"`
	Commits  []VersionCommit `json:"commits"`
	Verdicts []Verdict       `json:"verdicts"`
	Picks    []Pick          `json:"picks"`
	Profile  json.RawMessage `json:"profile"`
	// Build is the build Profile names, {"id", "build"}, null for none.
	Build *ProfileBuild `json:"build"`
	// Notice is what a publish has to say beside the version, such as a
	// text in git's uncommitted changes; "" for nothing.
	Notice string `json:"notice,omitempty"`
	// LOD is a model version's LOD levels; left out for other kinds.
	LOD *Levels `json:"lod,omitempty"`
	// CategoryWrite is the write of the category a publish set into the
	// asset's entry in its checkout's assets.json, or why it wrote
	// nothing; nil when it had nothing to write.
	CategoryWrite *AssetsWrite `json:"categoryWrite,omitempty"`
}

// Levels are a model version's LOD levels, as lod.Set has them: in order,
// the first model; Source says where they come from: registered, detected
// in a file's nodes, or files, one level per file. Warnings say what
// detection skipped, [] for nothing.
type Levels struct {
	Levels   []Level  `json:"levels"`
	Source   string   `json:"source"`
	Warnings []string `json:"warnings"`
}

// Level is one LOD level, as lod.Level has it: its key (model or
// lod:<name>), its label when it has one, the role of the .glb it draws,
// the patterns of the nodes it shows (none: the whole file) and the node
// paths they match, and where it starts: from metres away, or below a
// share of the view's height (size).
type Level struct {
	Key   string   `json:"key,omitempty"`
	Label string   `json:"label,omitempty"`
	File  string   `json:"file,omitempty"`
	Nodes []string `json:"nodes,omitempty"`
	From  *float64 `json:"from,omitempty"`
	Size  *float64 `json:"size,omitempty"`
	Paths []string `json:"paths,omitempty"`
}

// File is one file of a version; its bytes are at /api/blobs/<hash>. A
// missing file has none: no hash, size 0, and Missing says why.
type File struct {
	ID   int64  `json:"id"`
	Role string `json:"role"`
	Name string `json:"name"`
	Hash string `json:"hash"`
	Size int64  `json:"size"`
	// MIME is the type of the file's name, else its bytes'.
	MIME string          `json:"mime"`
	Meta json.RawMessage `json:"meta"`
	// Missing is why Spiffa has no bytes of the file, such as "not found at
	// import"; "" when it has them.
	Missing string `json:"missing,omitempty"`
	// View is what a viewer loads of the file: a model's light copy, for a
	// model over SPIFFA_VIEWCOPY_MIN only, and a video's proxy, for every
	// video.
	View *FileView `json:"view,omitempty"`
	// Purged is when the owner purged the file, which has no hash then;
	// left out while it is not.
	Purged string `json:"purged,omitempty"`
	// Tiles are a picture's zoom tiles, for a picture that needs them only.
	Tiles *FileTiles `json:"tiles,omitempty"`
	// Media is what the video and sound viewers read of a video or sound
	// file beside it, for those only.
	Media *FileMedia `json:"media,omitempty"`
}

// FileTiles are a picture's zoom tiles, one Deep Zoom pyramid in a zip:
// State is queued or running while they are made, done or failed; once
// done, Hash is the zip's, and once failed, Error says why. Thumb is the
// picture's done thumbnail, which the 2D viewer fits while the tiles are
// made; "" while it has none.
type FileTiles struct {
	State string `json:"state"`
	Hash  string `json:"hash"`
	Error string `json:"error"`
	Thumb string `json:"thumb"`
}

// Region is a part of a picture cut from its master: State is queued or
// running while it is made, done or failed; once done, Hash is the cut's.
// Px is the part, [x, y, w, h] in the picture's pixels, as clamped into
// it, and Size the picture's size, [w, h].
type Region struct {
	State string `json:"state"`
	Hash  string `json:"hash,omitempty"`
	Px    [4]int `json:"px"`
	Size  [2]int `json:"size"`
}

// VersionCommit is what a code version saw of one item of the review: its
// base and head refs and the commits they were at.
type VersionCommit struct {
	Item    int    `json:"item"`
	Name    string `json:"name"`
	Base    string `json:"base"`
	Head    string `json:"head"`
	BaseSHA string `json:"baseSha"`
	HeadSHA string `json:"headSha"`
	// Seen is when Spiffa first saw HeadSHA.
	Seen string `json:"seen"`
}

// CodeVersion is what one version of a code review saw of each item.
type CodeVersion struct {
	Version int             `json:"version"`
	Commits []VersionCommit `json:"commits"`
}

// Verdict is a judgement of a version: approved, changes_requested, or
// declined (no, and no more work on it; it awaits no agent's answer).
type Verdict struct {
	ID       string `json:"id"`
	Value    string `json:"value"`
	Body     string `json:"body"`
	Reviewer string `json:"reviewer"`
	Created  string `json:"created"`
	// AssetsFile is what an approval wrote to the project's assets.json,
	// or why it wrote nothing; nil when it had nothing to write (an asset
	// Spiffa does not write, or a version accepted already).
	AssetsFile *AssetsWrite `json:"assetsFile,omitempty"`
}

// AssetsWrite is a write of a checkout's assets.json on the owner's act:
// the checkout's Folder, the file's Path, the Files written (relative to
// the folder), and Message, what the agent is told, such as "assets.json
// updated in <folder>: commit it with your work". A write that failed has
// Error, "assets.json not updated: <why>", and the same Message. Target is
// the checkout the act was for when that one has no assets.json and the
// write went to Folder, another checkout's, instead.
type AssetsWrite struct {
	Folder  string   `json:"folder"`
	Path    string   `json:"path"`
	Files   []string `json:"files"`
	Message string   `json:"message"`
	Error   string   `json:"error,omitempty"`
	Target  string   `json:"target,omitempty"`
	// Held marks a write into the main checkout, which Spiffa never writes:
	// the change is held as pending changes for an agent to pick into its
	// worktree (PendingChange), and Folder is the main checkout.
	Held bool `json:"held,omitempty"`
}

// PendingChange is a change of a project's assets.json that Spiffa would have
// written into its main checkout, held for an agent to pick into its own
// worktree: the entry's id and Name, the Assets bound to it, its Op (set or
// remove), the Fields it sets, what it changes in words (Changes), Why
// (approval, category, use, decision, reference, unreference, init or
// adopt), when it was first Held and last Updated and By whom, a reference
// Picture's path written with it, and once picked, when, by whom and into
// which checkout; "" while it is pending.
type PendingChange struct {
	Project      string   `json:"project"`
	EntryID      string   `json:"entryId"`
	Name         string   `json:"name"`
	Assets       []string `json:"assets"`
	Op           string   `json:"op"`
	Fields       []string `json:"fields"`
	Changes      string   `json:"changes"`
	Why          string   `json:"why"`
	Held         string   `json:"held"`
	Updated      string   `json:"updated"`
	By           string   `json:"by"`
	Picture      string   `json:"picture,omitempty"`
	Picked       string   `json:"picked,omitempty"`
	PickedBy     string   `json:"pickedBy,omitempty"`
	PickedFolder string   `json:"pickedFolder,omitempty"`
	// PickedBranch is the branch of the checkout it was picked into, as
	// git last listed it; "" for none or a detached one.
	PickedBranch string `json:"pickedBranch,omitempty"`
}

// PendingList is a project's pending changes, held ones first, then those
// picked and waiting for their merge; Main is its main checkout.
type PendingList struct {
	Project string          `json:"project"`
	Main    string          `json:"main"`
	Changes []PendingChange `json:"changes"`
}

// PendingPick is a pick of pending changes into a checkout's assets.json:
// the checkout's Folder, the file's Path, the Files written, the changes
// Picked, each with the fields it Overwrote that the branch had changed
// itself, and Message, "assets.json updated in <folder>: commit it with
// your work".
type PendingPick struct {
	Folder  string         `json:"folder"`
	Path    string         `json:"path"`
	Files   []string       `json:"files"`
	Picked  []PickedChange `json:"picked"`
	Message string         `json:"message"`
}

// PickedChange is a change a pick wrote, and the fields it overwrote, each
// "<field> <the branch's value> → <the change's>".
type PickedChange struct {
	PendingChange
	Overwritten []string `json:"overwritten"`
}

// AdoptResult is an adopt of the main checkout's uncommitted assets.json
// differences: the main Folder, the file's Path, the entries Held, and
// Message.
type AdoptResult struct {
	Folder  string   `json:"folder"`
	Path    string   `json:"path"`
	Held    []string `json:"held"`
	Message string   `json:"message"`
}

// AdoptAsk is what an adopt request asks: the main checkout Folder of the
// Project, and the Entries whose differences it holds, as filed.
type AdoptAsk struct {
	Folder  string   `json:"folder"`
	Project string   `json:"project"`
	Entries []string `json:"entries"`
}

// AssetsInitPlan is the first fill of a project's assets.json in a
// checkout: its Folder, the Project, the file's Path, the prefixes it
// Strips from slugs, as asked, the Entries it writes, in order, the Merges
// among them (one object's several assets), the assets Kept under their
// full slug, and those Left out, each with why.
type AssetsInitPlan struct {
	Folder  string      `json:"folder"`
	Project string      `json:"project"`
	Path    string      `json:"path"`
	Strip   []string    `json:"strip"`
	Entries []InitEntry `json:"entries"`
	Merges  []InitMerge `json:"merges"`
	Kept    []InitNote  `json:"kept"`
	Left    []InitNote  `json:"left"`
}

// InitEntry is an entry of the first fill, From the slugs of the assets
// that carry it.
type InitEntry struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Use     string   `json:"use"`
	Status  string   `json:"status"`
	Version int      `json:"version"`
	From    []string `json:"from"`
}

// InitMerge is one entry of the first fill made of several assets, by
// their slugs.
type InitMerge struct {
	Name  string   `json:"name"`
	Slugs []string `json:"slugs"`
}

// InitNote is an asset the first fill keeps under its full slug, or
// leaves out, and why.
type InitNote struct {
	Slug string `json:"slug"`
	Why  string `json:"why"`
}

// ReferenceMark is a picture of a thread saved into a checkout as a
// reference asset: the picture's Hash, the reference Asset's slug, the
// checkout's Folder and the picture's Path in it. Write is what marking it
// wrote, given only by the mark.
type ReferenceMark struct {
	ID     string      `json:"id"`
	Thread string      `json:"thread"`
	Hash   string      `json:"hash"`
	Asset  string      `json:"asset"`
	Folder string      `json:"folder"`
	Path   string      `json:"path"`
	Write  AssetsWrite `json:"write"`
}

// Pick is the owner's choice of one of a version's files.
type Pick struct {
	ID      string `json:"id"`
	File    int64  `json:"file"`
	Body    string `json:"body"`
	Picker  string `json:"picker"`
	Created string `json:"created"`
}

// Link ties an asset, or a version of it (a number above 0), to another.
type Link struct {
	ID          int64  `json:"id"`
	From        string `json:"from"`
	FromVersion int    `json:"fromVersion"`
	To          string `json:"to"`
	ToVersion   int    `json:"toVersion"`
	// FromHandle and ToHandle are the handles of the projects of the two
	// assets ("" for no project), so a page addresses each in its own.
	FromHandle string `json:"fromHandle"`
	ToHandle   string `json:"toHandle"`
	Type       string `json:"type"`
	Note       string `json:"note"`
	Created    string `json:"created"`
}

// Thread is a discussion on a version: its root comment and the replies.
type Thread struct {
	ID string `json:"id"`
	// Asset is the slug of the asset it is on, Handle the handle of that
	// asset's project ("" for none), and Version the number of the version
	// it was written on.
	Asset    string `json:"asset"`
	Handle   string `json:"handle"`
	Version  int    `json:"version"`
	FileRole string `json:"fileRole"`
	// Anchor is the spot, in one shape per kind; null for a general comment.
	Anchor json.RawMessage `json:"anchor"`
	Status string          `json:"status"`
	// ResolvedIn is the version that fixed it; 0 when none was named.
	ResolvedIn    int       `json:"resolvedIn"`
	Imported      bool      `json:"imported"`
	AwaitingAgent bool      `json:"awaitingAgent"`
	Comments      []Comment `json:"comments"`
	Created       string    `json:"created"`
	Updated       string    `json:"updated"`
	// Words is where it is in words (service.AnchorWords).
	Words string `json:"words"`
	// Placement is where it stands on the version on screen (…/threads?on=):
	// current, moved (a scene's spot, carried with the scene to another
	// place), outdated, unknown (not known yet) or none (no spot to place);
	// "" when no version was named. PlacedOn is that version's number.
	Placement string `json:"placement,omitempty"`
	PlacedOn  int    `json:"placedOn,omitempty"`
	// PlacedAnchor is its anchor at the place it moved to, when Placement
	// is moved.
	PlacedAnchor json.RawMessage `json:"placedAnchor,omitempty"`
	// References are the thread's pictures marked as reference assets.
	References []ReferenceMark `json:"references,omitempty"`
}

// Comment is one message of a thread.
type Comment struct {
	ID     string `json:"id"`
	Thread string `json:"thread"`
	// Author is the author's name; AuthorKind is owner, agent or viewer.
	Author     string `json:"author"`
	AuthorKind string `json:"authorKind"`
	Body       string `json:"body"`
	// Data is what the comment holds besides its text, such as a
	// Screenshot's pins and marks; null for none.
	Data    json.RawMessage `json:"data"`
	Created string          `json:"created"`
	// Edited is when the body last changed; empty when never.
	Edited      string       `json:"edited"`
	Attachments []Attachment `json:"attachments"`
}

// Attachment is a file attached to a comment or kept with a draft, such as
// a screenshot; its bytes are at URL, /api/blobs/<hash>. Role is
// screenshot, preview or attachment; Meta is what the comment notes about
// it, a JSON object such as {"name": "notes.txt"}.
type Attachment struct {
	Hash string          `json:"hash"`
	Role string          `json:"role"`
	URL  string          `json:"url"`
	MIME string          `json:"mime"`
	Size int64           `json:"size"`
	Meta json.RawMessage `json:"meta"`
}

// Preview is the picture of a thread's note (GET /api/threads/{id}/preview).
// State is done, with Hash the picture's (/api/blobs/<hash>), queued,
// running or failed while Spiffa draws one, or none for a note without a
// picture. Look is what drew it: the note's render profile {id, build}
// for a picture taken in the browser that wrote the note, from the panel
// it was written in, or "three", Spiffa's plain Three.js, for that panel's
// own look or a picture Spiffa drew from the note's camera.
type Preview struct {
	State string          `json:"state"`
	Hash  string          `json:"hash,omitempty"`
	Look  json.RawMessage `json:"look,omitempty"`
	// Px is the part of the picture a crop of a note on a picture shows,
	// [x, y, w, h] in its pixels, so a pin is drawn over the crop; nil for
	// any other preview.
	Px *[4]int `json:"px,omitempty"`
}

// Feedback is the owner's feedback an agent waited for: the event, and
// what it is about. Thread is set for a thread or a comment the owner wrote
// (nil when the thread was deleted since), Verdict for a verdict, Pick and
// File for a pick of one of a version's files, and Request for the owner's
// decision on a request of the waiting session's.
type Feedback struct {
	Event   Event    `json:"event"`
	Thread  *Thread  `json:"thread"`
	Verdict *Verdict `json:"verdict"`
	Pick    *Pick    `json:"pick"`
	File    *File    `json:"file"`
	Request *Request `json:"request"`
	// AssetsFile is what the owner's act wrote to assets.json: an
	// approval's write, or an assets.written event's.
	AssetsFile *AssetsWrite `json:"assetsFile,omitempty"`
}

// Wait answers a wait for feedback: the owner's feedback, nil when none
// came in time.
type Wait struct {
	Feedback *Feedback `json:"feedback"`
}

// Event is one entry of the event log, such as comment.created.
type Event struct {
	ID int64 `json:"id"`
	// At is when it happened; Actor is the ID of the principal who did it,
	// such as owner or claude-code, "" for Spiffa itself.
	At    string `json:"at"`
	Actor string `json:"actor"`
	Type  string `json:"type"`
	Asset string `json:"asset"`
	// Handle is the handle of the asset's project, "" for none.
	Handle  string `json:"handle"`
	Version int    `json:"version"`
	Thread  string `json:"thread"`
	Comment string `json:"comment"`
}

// Draft is a comment the owner started and has not sent, kept by its key.
// Asset is the slug of the asset it is on and Handle the handle of that
// asset's project ("" for none), as they are now: a key names the asset by
// both, <handle>:<slug>, with '-' for no project (ui-spec.md section 12).
type Draft struct {
	Key         string          `json:"key"`
	Asset       string          `json:"asset"`
	Handle      string          `json:"handle"`
	Version     int             `json:"version"`
	Anchor      json.RawMessage `json:"anchor"`
	Data        json.RawMessage `json:"data"`
	Body        string          `json:"body"`
	Attachments []Attachment    `json:"attachments"`
	Updated     string          `json:"updated"`
}

// Blob is a stored file: its SHA-256, size and MIME type.
type Blob struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
	MIME string `json:"mime"`
}

// Inbox is what awaits an agent in a project: per asset, the threads whose
// newest comment is the owner's and the verdicts that asked for changes,
// and how many of them are new since the session last looked.
type Inbox struct {
	Awaiting []InboxAsset `json:"awaiting"`
	NewSince int          `json:"newSince"`
}

// InboxAsset is what awaits an agent on one asset: Asset is its slug, or
// <handle>:<slug> (-:<slug> in no project) when another asset in the inbox,
// in another project, has that slug too.
type InboxAsset struct {
	Asset    string `json:"asset"`
	Threads  int    `json:"threads"`
	Verdicts int    `json:"verdicts"`
	New      int    `json:"new"`
}

// Brief is the inbox as at most 10 lines of text, "" when nothing awaits,
// with the Handle of its project and the text of the project's approved
// Guide ("" for none), so that the SessionStart hook gets both in one
// request.
type Brief struct {
	Brief  string `json:"brief"`
	Handle string `json:"handle,omitempty"`
	Guide  string `json:"guide,omitempty"`
}

// Diff is a code version's change at its head SHA, and the commits the
// head has that the base lacks, oldest first.
type Diff struct {
	SHA     string       `json:"sha"`
	Diff    string       `json:"diff"`
	Commits []git.Commit `json:"commits"`
	// TooBig are the files whose patch the diff leaves out, too big to show;
	// it keeps their headers.
	TooBig []TooBigFile `json:"tooBig"`
}

// TooBigFile is a file of a diff whose patch is left out, too big to show:
// its place among the diff's files, and the lines it adds and deletes.
type TooBigFile struct {
	Index   int `json:"index"`
	Added   int `json:"added"`
	Deleted int `json:"deleted"`
}

// Comparison is what changed from the commit From to the commit SHA.
type Comparison struct {
	SHA      string       `json:"sha"`
	From     string       `json:"from"`
	Diff     string       `json:"diff"`
	Commits  []git.Commit `json:"commits"`
	Ancestor bool         `json:"ancestor"`
	TooBig   []TooBigFile `json:"tooBig"`
}

// Pairing is a one-time link that pairs a device at the remote address, and
// when it stops working.
type Pairing struct {
	URL     string `json:"url"`
	Expires string `json:"expires"`
}

// Certificate is the certificate the remote listener serves in direct
// mode: the user's own, or a self-signed one, which each device's browser
// asks to accept, and whose fingerprint the owner checks there first.
type Certificate struct {
	SelfSigned bool `json:"selfSigned"`
	// Fingerprint is the SHA-256 of the certificate's DER, as 32 uppercase
	// hex pairs joined by colons (AB:CD:…), as browsers show it.
	Fingerprint string `json:"fingerprint"`
	// NotAfter is when the certificate ends, RFC 3339 in UTC.
	NotAfter string `json:"notAfter"`
	// Expired tells that it has ended, by the server's clock.
	Expired bool `json:"expired,omitempty"`
}

// Device is a paired device as the Devices screen lists it.
type Device struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	UserAgent string `json:"userAgent"`
	Created   string `json:"created"`
	// LastSeen and LastIP are written at most once a minute; "" until the
	// device first comes in.
	LastSeen string `json:"lastSeen"`
	LastIP   string `json:"lastIp"`
	// Revoked is when the device was revoked, "" while it may come in.
	Revoked string `json:"revoked"`
}

// Token is an agent's token as it is listed: never the token itself.
type Token struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	// Created, LastUsed (written at most once a minute) and Revoked are
	// times, "" for never.
	Created  string `json:"created"`
	LastUsed string `json:"lastUsed"`
	Revoked  string `json:"revoked"`
}

// NewToken is a token just made for an agent: the one time it is shown.
type NewToken struct {
	Agent string `json:"agent"`
	Token string `json:"token"`
}

// Profile is a render profile the owner registered: a prebuilt module
// (Form file, or a folder Spiffa does not build) or a folder Spiffa builds with
// its own command (Buildable), whose {name} arguments take ArgDefaults
// unless a build asks for others. Kinds are the asset kinds it draws,
// DefaultFor the slugs (globs) it is the default look of; Names is the
// owner's export map and UI the presentation config, both JSON objects.
// Current is the newest done build with the default arguments, nil while
// there is none.
type Profile struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Form        string            `json:"form"`
	Kinds       []string          `json:"kinds"`
	DefaultFor  []string          `json:"defaultFor"`
	Names       json.RawMessage   `json:"names"`
	UI          json.RawMessage   `json:"ui"`
	ArgDefaults map[string]string `json:"argDefaults"`
	Buildable   bool              `json:"buildable"`
	Current     *ProfileBuild     `json:"current"`
}

// ProfileBuild is a build of a profile. ID is Spiffa's own id of it; Build,
// once it is done, is its output hash, which names it for good. State is
// queued, running, done or failed, with Error saying why it failed, or, on
// a queued build, why it waits: a queued build with an Error is waiting
// for room on the disk. Ahead is, on a queued build, how many builds the
// build lane runs before it: the one running and those queued before it.
// Started is when its run started, "" while it is queued. A done
// build's entry module is at EntryURL, and the other files it made beside
// it; LogURL is its log. Recorded is a build Spiffa stored as it was given
// rather than built. Source is a note for people (the folder's commit,
// branch and dirty flag, the arguments, the module's meta.source as
// metaSource once the page reports it); Meta is Spiffa's own record of it.
type ProfileBuild struct {
	ID       string            `json:"id"`
	Profile  string            `json:"profile"`
	Build    string            `json:"build"`
	State    string            `json:"state"`
	Args     map[string]string `json:"args"`
	Recorded bool              `json:"recorded"`
	Entry    string            `json:"entry"`
	EntryURL string            `json:"entryUrl"`
	LogURL   string            `json:"logUrl"`
	Error    string            `json:"error"`
	Ahead    int               `json:"ahead"`
	Started  string            `json:"started"`
	Finished string            `json:"finished"`
	Source   json.RawMessage   `json:"source"`
	Meta     json.RawMessage   `json:"meta"`
}

// Request is what an agent asked the owner to allow: a look to register or
// change, an asset to archive, a version's files to remove, or a project's
// first assets.json (Kind look, archive, purge or assets); what Spiffa asks
// itself, a project's changed spiffa.json (kind settings); or, kept as
// history, an import (kind import, none filed now). What says what allowing it does, in words; Agent is
// the requester's principal and AgentName its name; Session is the
// session whose waits hear of the decision. Status is pending, allowed or
// denied, with DecidedBy the decider's name and Decided when, "" while it
// is pending. Asset and Version name what it is about (0 for none), and
// Look the look a look request registers or changes, and Import what an
// import request asked for and, allowed, its job; URL is its row in the
// Requests view (RequestURL). Replaced is the pending request of the same
// target it replaced, and Changed the names of what differs from that one:
// a look's fields of its add or set (such as build, dir, entry, args or
// defaultFor) and module for a stored module of other files; none for an
// archive or a purge, whose target is all they do.
type Request struct {
	ID        string       `json:"id"`
	Kind      string       `json:"kind"`
	Status    string       `json:"status"`
	What      string       `json:"what"`
	Agent     string       `json:"agent"`
	AgentName string       `json:"agentName"`
	Session   string       `json:"session"`
	Reason    string       `json:"reason"`
	Created   string       `json:"created"`
	DecidedBy string       `json:"decidedBy"`
	Decided   string       `json:"decided"`
	Asset     string       `json:"asset"`
	Version   int          `json:"version"`
	Look      *LookRequest `json:"look,omitempty"`
	Import    *ImportAsk   `json:"import,omitempty"`
	// Assets is an assets request's plan, as its dry run gave it.
	Assets *AssetsInitPlan `json:"assets,omitempty"`
	// Rename is a rename request's ask.
	Rename *RenameAsk `json:"rename,omitempty"`
	// Adopt is an adopt request's ask.
	Adopt *AdoptAsk `json:"adopt,omitempty"`
	// Project is the handle of the project the request is about, "" for a
	// machine request, and Settings a settings request's ask.
	Project  string       `json:"project"`
	Settings *SettingsAsk `json:"settings,omitempty"`
	URL      string       `json:"url"`
	Replaced string       `json:"replaced,omitempty"`
	Changed  []string     `json:"changed,omitempty"`
}

// LookRequest is what a look request, kept as history from when agents
// asked the owner for profiles, asked for, exactly as the agent gave it:
// the profile Profile registered as Add says, whose prebuilt module's
// files, stored when the request was filed, are Files ([] for a folder
// Spiffa builds) and Module its output hash, the build allowing it
// registered ("" for none); or Profile's settings changed as Set says. An
// add of a profile registered when it was filed replaced it: Registered is
// the profile as it was then, and After as allowing it left it, each as
// the add that registered it with its module's output hash ({id, title,
// file, dir, build, out, entry, args, kinds, defaultFor, timeoutSec,
// module}); both are nil for a new profile.
type LookRequest struct {
	Profile    string          `json:"profile"`
	Add        json.RawMessage `json:"add,omitempty"`
	Set        json.RawMessage `json:"set,omitempty"`
	Files      []LookFile      `json:"files"`
	Module     string          `json:"module,omitempty"`
	Registered json.RawMessage `json:"registered,omitempty"`
	After      json.RawMessage `json:"after,omitempty"`
}

// LookFile is a file of a look request's stored module: its path in the
// module, its blob and its size.
type LookFile struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

// Decisions answers Allow all and Deny all: how many requests each
// decided, and those it could not, each with why, which are still pending
// or gone.
type Decisions struct {
	Allowed int              `json:"allowed"`
	Denied  int              `json:"denied"`
	Failed  []RequestFailure `json:"failed"`
}

// RequestFailure is a request Allow all or Deny all could not decide, and
// why.
type RequestFailure struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

// CategorySet answers a set of an asset's category: the asset, its
// category now, and the write of it into the asset's entry in the
// caller's checkout's assets.json, or why it wrote nothing; nil when that
// checkout has no file or no entry of the asset.
type CategorySet struct {
	Slug       string       `json:"slug"`
	Category   string       `json:"category"`
	AssetsFile *AssetsWrite `json:"assetsFile,omitempty"`
}

// RenameAsk is what a rename request asks for: the asset's slug when it
// was filed, its new slug, and the asset whose assets.json entry it takes
// ("" for none).
type RenameAsk struct {
	From    string `json:"from"`
	To      string `json:"to"`
	EntryOf string `json:"entryOf,omitempty"`
}

// SlugMove is one slug a rename changes.
type SlugMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Renamed answers the owner's rename: the asset's new slug and its old
// one, its parts' moves, and what is left to do in assets.json ("" for
// nothing).
type Renamed struct {
	Slug    string     `json:"slug"`
	From    string     `json:"from"`
	Parts   []SlugMove `json:"parts"`
	Message string     `json:"message"`
}

// Archived answers an archive: whether the asset is archived, or else the
// request filed for the owner to allow.
type Archived struct {
	Archived bool     `json:"archived"`
	Request  *Request `json:"request,omitempty"`
}

// Project is a project Spiffa knows: ID is the git directory its worktrees
// share, else its one folder; Main its main folder; AssetsPath where
// assets.json is in each checkout; Use the rules that give a new entry its
// use, the first that matches, else game; Checkouts its checkouts now, the
// main folder first. Handle names it in addresses, and Name is the name
// its approved spiffa.json gives ("" for none). Settings are its approved
// settings, nil while no spiffa.json is approved; SettingsRequest is the
// pending settings request ("" for none), and SettingsError why the
// spiffa.json at its main checkout's HEAD cannot be read ("" when it can).
type Project struct {
	ID              string           `json:"id"`
	Handle          string           `json:"handle"`
	Name            string           `json:"name"`
	Main            string           `json:"main"`
	AssetsPath      string           `json:"assetsPath"`
	Use             []UseRule        `json:"use"`
	Checkouts       []Checkout       `json:"checkouts"`
	Settings        *ProjectSettings `json:"settings,omitempty"`
	SettingsRequest string           `json:"settingsRequest,omitempty"`
	SettingsError   string           `json:"settingsError,omitempty"`
	// AwaitingOwner counts what awaits the owner on its assets that are
	// not archived, as Asset.AwaitingOwner does (a Latest with no verdict,
	// the threads an agent wrote on last), PendingRequests its pending
	// requests, and
	// Changed is when one of its assets was last active, "" for none.
	AwaitingOwner   int    `json:"awaitingOwner"`
	PendingRequests int    `json:"pendingRequests"`
	Changed         string `json:"changed"`
}

// ProjectSettings are a project's approved settings: the snapshot's
// Fingerprint, when (Approved) and by whom (ApprovedBy) it was approved,
// spiffa.json's text (File) and each file it names (Files, by the path as
// written in it), its Roots resolved to absolute folders, the names of its
// SceneStyles and the ids of its Profiles, sorted, and the text of its
// Guide ("" for none).
type ProjectSettings struct {
	Fingerprint string            `json:"fingerprint"`
	Approved    string            `json:"approved"`
	ApprovedBy  string            `json:"approvedBy"`
	File        string            `json:"file"`
	Files       map[string]string `json:"files"`
	Roots       []string          `json:"roots"`
	SceneStyles []string          `json:"sceneStyles"`
	Profiles    []string          `json:"profiles"`
	Guide       string            `json:"guide"`
}

// ProjectView is a project as an agent starts work on it (get_project):
// its Handle and Name, the text of its approved Guide ("" for none), the
// Decisions in its assets.json, the Profiles it sees, the names of its
// SceneStyles, the Folders it publishes from (AllowedFolders), and its
// pending SettingsRequest and SettingsError, "" for none.
type ProjectView struct {
	Handle          string         `json:"handle"`
	Name            string         `json:"name"`
	Guide           string         `json:"guide"`
	Decisions       []DecisionLine `json:"decisions"`
	Profiles        []Profile      `json:"profiles"`
	SceneStyles     []string       `json:"sceneStyles"`
	Folders         []string       `json:"folders"`
	SettingsRequest string         `json:"settingsRequest,omitempty"`
	SettingsError   string         `json:"settingsError,omitempty"`
}

// DecisionLine is a decision in a project's assets.json: the Asset it is
// on, its ID and its Text.
type DecisionLine struct {
	Asset string `json:"asset"`
	ID    string `json:"id"`
	Text  string `json:"text"`
}

// SettingsAsk is what a settings request asks the owner to allow: the
// spiffa.json at the HEAD of the main checkout of the project Handle (its
// handle when it was filed), whose snapshot After, with the fingerprint
// Fingerprint, replaces Before, the approved one when it was filed
// (projectfile.Snapshot{} for none). Widens is what it widens over Before
// ([] for nothing), and Heads the HEAD commit of each repository it was
// read from, by its top folder.
type SettingsAsk struct {
	Handle      string                 `json:"handle"`
	Fingerprint string                 `json:"fingerprint"`
	Before      projectfile.Snapshot   `json:"before"`
	After       projectfile.Snapshot   `json:"after"`
	Widens      []projectfile.Widening `json:"widens"`
	Heads       map[string]string      `json:"heads"`
}

// UseRule gives the entries of the assets whose names match the glob
// Match the use Use.
type UseRule struct {
	Match string `json:"match"`
	Use   string `json:"use"`
}

// Checkout is a folder of a project and the branch it is on, "" for none.
type Checkout struct {
	Folder string `json:"folder"`
	Branch string `json:"branch"`
}

// Error is the body of every answer that is not a success.
type Error struct {
	Error string `json:"error"`
}
