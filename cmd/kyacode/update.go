package main

// cmdUpdate is `kyacode update`: read the version marker, and when it
// names a release newer than this build, fetch that release's binary for
// this platform from the asset source, verify it, and swap it in place of
// the running binary (the selfupdate module owns every step and its
// trust model). A source build carries no release stamp to compare and
// is refused, with the installer line, before any request.

import (
	"fmt"
	"runtime"

	"kyacode/internal/selfupdate"
)

func cmdUpdate(ch channels) error {
	fmt.Fprintf(ch.stdout, "current version: %s\n", Version)
	if _, ok := selfupdate.Compare(Version, Version); !ok {
		return fmt.Errorf("this kyacode is a source build (%s) and cannot update itself - install a release: curl -fsSL %s/install.sh | sh (Windows: irm %s/install.ps1 | iex)", Version, selfupdate.AssetSource, selfupdate.AssetSource)
	}
	source, err := selfupdate.Source()
	if err != nil {
		return err
	}
	target, err := selfupdate.Target()
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		selfupdate.CleanMovedAside(target)
	}
	// main's interrupt context: the first Ctrl-C (or SIGTERM/SIGHUP)
	// cancels the requests and probes at once; the OS lock is released on
	// exit either way.
	ctx := commandCtx
	fmt.Fprintln(ch.stdout, "checking for updates...")
	latest, err := selfupdate.Latest(ctx, source)
	if err != nil {
		return err
	}
	cmp, ok := selfupdate.Compare(Version, latest)
	switch {
	case !ok:
		return fmt.Errorf("cannot order %s against the published %s", Version, latest)
	case cmp == 0:
		fmt.Fprintf(ch.stdout, "kyacode is up to date (%s)\n", Version)
		return nil
	case cmp > 0:
		fmt.Fprintf(ch.stdout, "this build (%s) is newer than the published %s - nothing to update\n", Version, latest)
		return nil
	}
	fmt.Fprintf(ch.stdout, "new version available: %s\n", latest)
	release, err := selfupdate.Lock(target)
	if err != nil {
		return err
	}
	defer release()
	// Under the lock, the installed file is the truth: a concurrent update
	// may have replaced it since this process started. Proceed only on a
	// confirmed older install; anything else (a probe that fails, an
	// unorderable answer) stops rather than risk replacing a newer binary
	// with an older one.
	installed, err := selfupdate.InstalledVersion(ctx, target)
	if err != nil {
		return fmt.Errorf("cannot confirm the installed version of %s (%v) - not updating", target, err)
	}
	if c, ok := selfupdate.Compare(installed, latest); !ok {
		return fmt.Errorf("%s reports %s, which cannot be ordered against %s - not updating", target, installed, latest)
	} else if c >= 0 {
		fmt.Fprintf(ch.stdout, "%s already holds %s (updated by another run) - nothing to update\n", target, installed)
		return nil
	}
	asset := selfupdate.AssetName(runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(ch.stdout, "downloading %s %s ...\n", asset, latest)
	body, err := selfupdate.Fetch(ctx, source, latest, asset)
	if err != nil {
		return err
	}
	if err := selfupdate.Install(ctx, target, body, latest, runtime.GOOS); err != nil {
		return err
	}
	fmt.Fprintf(ch.stdout, "updated %s from %s to %s\n", target, Version, latest)
	return nil
}
