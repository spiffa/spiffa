package main

import (
	"context"
	"fmt"
)

// mainRef is the one ref releases run from.
const mainRef = "refs/heads/main"

type preflightOptions struct {
	Version             string // the version to release, as typed
	Makefile, Changelog string // what those files say
	Publish             bool   // the run makes a release, not only a draft

	// GitHub is asked whether the version is out already, and Ref, which the
	// run was started from, must be main. Without it only the files are
	// checked.
	GitHub *github
	Ref    string
}

// preflight checks that Version can be released from this checkout, before
// anything is built, and says whether it is a prerelease.
func preflight(ctx context.Context, o preflightOptions) (prerelease bool, err error) {
	prerelease, err = checkVersion(o.Version)
	if err != nil {
		return false, err
	}
	has, err := readVersion(o.Makefile)
	if err != nil {
		return false, err
	}
	if o.Version != has {
		return false, fmt.Errorf("the version %s is not the Makefile's VERSION %s", o.Version, has)
	}
	switch newest := newestSection(o.Changelog); newest {
	case o.Version:
	case "":
		return false, fmt.Errorf("CHANGELOG.md has no section for a version, so none for %s", o.Version)
	default:
		return false, fmt.Errorf("CHANGELOG.md's newest section is %s, not %s", newest, o.Version)
	}
	if _, err := changelogSection(o.Changelog, o.Version); err != nil {
		return false, err
	}
	// changes that no release's notes would name; a section that is missing
	// or empty is an error here, and has none
	if _, err := changelogSection(o.Changelog, "Unreleased"); err == nil && o.Publish {
		return false, fmt.Errorf("CHANGELOG.md still has an Unreleased section: rename it ## %s", o.Version)
	}
	if o.GitHub == nil {
		return prerelease, nil
	}

	if o.Ref != mainRef {
		return false, fmt.Errorf("releases run only from main, not from %q", o.Ref)
	}
	tag := "v" + o.Version
	exists, err := o.GitHub.tagExists(ctx, tag)
	if err != nil {
		return false, err
	}
	if exists {
		return false, fmt.Errorf("the tag %s exists already", tag)
	}
	// a token that may only read is shown no drafts: those are draft's to judge
	if _, err := o.GitHub.draftFor(ctx, tag); err != nil {
		return false, err
	}
	return prerelease, nil
}
