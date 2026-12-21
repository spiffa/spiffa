package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// sumsFile lists the hashes of a release's other files.
const sumsFile = "SHA256SUMS"

// releaseFiles names every file a release of version holds, in name order:
// the Windows installer and SHA256SUMS, and with macos the .dmg too. There is
// no file for Linux, where people build Spiffa from source.
func releaseFiles(version string, macos bool) []string {
	if !macos {
		return []string{sumsFile, "Spiffa_" + version + "_x64-setup.exe"}
	}
	return []string{
		sumsFile,
		"Spiffa_" + version + "_universal.dmg",
		"Spiffa_" + version + "_x64-setup.exe",
	}
}

// checkNames tells what names lacks of a release's files of version, and
// what it has beside them.
func checkNames(version string, macos bool, names []string) []error {
	var wrong []error
	want := releaseFiles(version, macos)
	for _, name := range want {
		if !slices.Contains(names, name) {
			wrong = append(wrong, fmt.Errorf("%s is missing", name))
		}
	}
	for _, name := range names {
		if !slices.Contains(want, name) {
			wrong = append(wrong, fmt.Errorf("unexpected file %s", name))
		}
	}
	return wrong
}

// namesIn lists everything in dir by name, folders too.
func namesIn(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

type draftOptions struct {
	Version   string
	Commit    string // what the files were built from, and GitHub puts the tag on
	Dir       string // holds releaseFiles(Version, MacOS), and nothing else
	MacOS     bool   // the release has the .dmg
	Changelog string // what CHANGELOG.md says
	GitHub    *github
}

// draft makes the draft release of Version with the files of Dir, or turns
// the one that is there into it, files and all. A draft makes no tag and
// only the maintainer sees it.
func draft(ctx context.Context, o draftOptions) (release, error) {
	prerelease, err := checkVersion(o.Version)
	if err != nil {
		return release{}, err
	}
	g := *o.GitHub
	notes, err := releaseNotes(o.Changelog, o.Version, g.repo)
	if err != nil {
		return release{}, err
	}
	names, err := namesIn(o.Dir)
	if err != nil {
		return release{}, err
	}
	if err := errors.Join(checkNames(o.Version, o.MacOS, names)...); err != nil {
		return release{}, fmt.Errorf("%s: %w", o.Dir, err)
	}

	in := releaseInput{
		TagName: "v" + o.Version, TargetCommitish: o.Commit, Name: "Spiffa " + o.Version,
		Body: notes, Draft: true, Prerelease: prerelease,
	}
	old, err := g.draftFor(ctx, in.TagName)
	if err != nil {
		return release{}, err
	}
	var r release
	if old == nil {
		r, err = g.createRelease(ctx, in)
	} else {
		// the old files go first: a run that breaks off here leaves a draft
		// that publish refuses, never one of this commit with another's files
		for _, a := range old.Assets {
			if err := g.deleteAsset(ctx, a.ID); err != nil {
				return release{}, err
			}
		}
		r, err = g.updateRelease(ctx, old.ID, in)
	}
	if err != nil {
		return release{}, err
	}
	for _, name := range releaseFiles(o.Version, o.MacOS) {
		if err := g.uploadAsset(ctx, r, filepath.Join(o.Dir, name)); err != nil {
			return release{}, fmt.Errorf("uploading %s: %w", name, err)
		}
	}
	return r, nil
}
