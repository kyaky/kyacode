// Package selfupdate owns `kyacode update`: reading the version marker,
// fetching and verifying a release binary from the asset source, and
// swapping it in place of the running binary.
//
// Trust model (the installers' own, kept identical): the asset source is
// AssetSource over https, and a binary is used ONLY after its .sha256
// sidecar verifies byte-for-byte. The version marker (<asset source>/latest,
// one line: the tag the flat tree was placed from) is written by Sync in
// the same placement as the flat binaries, and Sync refuses a placement
// whose pin dir the same run would prune, so the marker never names a tag
// the asset source does not carry. Downloads come from the tag's pin dir
// (<asset source>/<tag>/), never the flat tree: a Sync landing mid-update
// cannot swap the bytes under a download planned against the older tag.
//
// The swap never leaves the install without a working binary on POSIX:
// the new bytes are staged beside the target (an exclusively created
// temp file), checked by running their own `version` (whose first line
// must be exactly "kyacode <tag>"), then renamed over the target. On
// Windows a running executable cannot be replaced but can be renamed, so
// the running binary is moved aside to <name><oldSuffix> first and
// restored if placing the new one fails; the next update removes the
// moved-aside copy (only that exact name, which nothing else writes).
// Updates of one target are serialized by an OS lock on a file beside it
// (released when the process exits, however it exits), and the target's
// own version is re-read under the lock: the update proceeds only when
// the installed file is confirmed older than the marker's tag, so a
// concurrent update that already installed a newer release is never
// overwritten. On POSIX the new binary takes the installed one's mode,
// owner and group, or the update stops before the swap.
package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AssetSource is the asset source the installers download from (the same
// value as install.sh's ASSET_BASE and install.ps1's $AssetBase).
const AssetSource = "https://kyaky.ai/kyacode"

// EnvAssetSource overrides AssetSource (a self-hosted asset source, or a
// test double). It must be https://, or plain http:// to a loopback host
// only, and carry no credentials, query or fragment.
const EnvAssetSource = "KYACODE_ASSET_SOURCE"

// The owned budgets: the marker and the sidecar are a line each; the
// binary cap bounds a hostile or broken asset source (release binaries
// are ~10-40 MB).
const (
	markerLimit    = 256
	sidecarLimit   = 1 << 10
	binaryLimit    = 256 << 20
	markerTimeout  = 15 * time.Second
	binaryTimeout  = 5 * time.Minute
	versionTimeout = 15 * time.Second
)

// oldSuffix names the binary a windows update moved aside. It is a name
// only this package writes, so removing it never deletes a user's file.
const oldSuffix = ".kyacode-update-old"

// lockSuffix names the lock file that serializes updates of one target.
const lockSuffix = ".kyacode-update-lock"

// tagShape is the release tag: vX.Y.Z with each number at most nine
// digits, so every tag orders exactly the same way here and in Sync's
// JavaScript (whose Number is exact far beyond nine digits).
var tagShape = regexp.MustCompile(`^v(\d{1,9})\.(\d{1,9})\.(\d{1,9})$`)

// Source resolves the asset source: EnvAssetSource when set, else
// AssetSource. A trailing slash is trimmed.
func Source() (string, error) {
	b := strings.TrimSpace(os.Getenv(EnvAssetSource))
	if b == "" {
		return AssetSource, nil
	}
	b = strings.TrimRight(b, "/")
	if err := checkSource(b, true); err != nil {
		return "", fmt.Errorf("%s: %w", EnvAssetSource, err)
	}
	return b, nil
}

// checkSource admits https://, and http:// only to a loopback host (no
// network path between the two ends to tamper on). A configured source
// (strict) must also carry no credentials (a download error would print
// them) and no query or fragment (paths are appended to it).
func checkSource(raw string, strict bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("not an absolute URL")
	}
	if strict {
		if u.User != nil {
			return fmt.Errorf("must not carry credentials")
		}
		if u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(raw, "?") || strings.Contains(raw, "#") {
			return fmt.Errorf("must not carry a query or fragment")
		}
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
		return fmt.Errorf("must be https:// (plain http:// is accepted for loopback hosts only)")
	default:
		return fmt.Errorf("must be https://")
	}
}

func client(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		// A redirect may change host (a CDN) but never downgrade to a
		// scheme checkSource would refuse.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return redirectRefusal{"too many redirects"}
			}
			// The previous hop's URL may be a signed link: never hand it
			// to the next host as a Referer.
			req.Header.Del("Referer")
			if err := checkSource(req.URL.String(), false); err != nil {
				return redirectRefusal{err.Error()}
			}
			return nil
		},
	}
}

// get fetches one URL, refusing a non-200 and reading at most limit
// bytes; a body over the limit is an error, never a silent truncation.
func get(ctx context.Context, c *http.Client, u string, limit int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "kyacode-update")
	resp, err := c.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("download %s: %s", u, transportCause(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("download %s: HTTP %d", u, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("download %s: %s", u, transportCause(err))
	}
	if int64(len(body)) > limit {
		return nil, resp.StatusCode, fmt.Errorf("download %s: larger than the %d-byte budget", u, limit)
	}
	return body, resp.StatusCode, nil
}

// redirectRefusal is CheckRedirect's own refusal: its text is ours and
// carries no URL.
type redirectRefusal struct{ reason string }

func (r redirectRefusal) Error() string { return "redirect refused: " + r.reason }

// transportCause renders a transport failure WITHOUT any URL: after a
// redirect the client's errors can carry the hop's URL (a signed CDN
// link's query among it), which must not reach a terminal or CI log. Only
// known-safe classes are rendered; the caller names the configured,
// credential-free URL.
func transportCause(err error) string {
	var rr redirectRefusal
	if errors.As(err, &rr) {
		return rr.Error()
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Timeout() {
		return "timed out"
	}
	if errors.Is(err, context.Canceled) {
		return "interrupted"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "cannot resolve " + dns.Name
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return op.Op + " failed: " + op.Err.Error()
	}
	return "the request failed (redirect, TLS or protocol error)"
}

// Latest reads the version marker and returns its tag (a tag Compare can
// order, never just a string of the right shape).
func Latest(ctx context.Context, source string) (string, error) {
	body, _, err := get(ctx, client(markerTimeout), source+"/latest", markerLimit)
	if err != nil {
		return "", fmt.Errorf("read the version marker: %w", err)
	}
	tag := strings.TrimSpace(string(body))
	if _, ok := parse(tag); !ok {
		return "", fmt.Errorf("read the version marker: %s/latest holds %q, not a vX.Y.Z tag", source, cut(tag))
	}
	return tag, nil
}

// cut bounds a remote string quoted inside an error sentence.
func cut(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}

// Compare orders two vX.Y.Z tags: negative when a < b, zero when equal,
// positive when a > b. ok is false when either is not a clean tag (a
// source build's v0.0.0-dev, a pre-release suffix, an out-of-range
// number): no order is claimed.
func Compare(a, b string) (cmp int, ok bool) {
	pa, oka := parse(a)
	pb, okb := parse(b)
	if !oka || !okb {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func parse(tag string) ([3]int, bool) {
	m := tagShape.FindStringSubmatch(tag)
	if m == nil {
		return [3]int{}, false
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// AssetName is the release-asset name for a platform: the release
// grammar kyacode-<goos>-<goarch>, .exe on windows (release.yml's
// producer rule, the installers' consumer rule).
func AssetName(goos, goarch string) string {
	name := "kyacode-" + goos + "-" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// Fetch downloads tag's binary for the asset from the tag's pin dir and
// verifies it against its .sha256 sidecar, which must hold exactly one
// record naming this asset. Nothing is returned that did not verify.
func Fetch(ctx context.Context, source, tag, asset string) ([]byte, error) {
	if _, ok := parse(tag); !ok {
		return nil, fmt.Errorf("refusing to fetch %q: not a vX.Y.Z tag", tag)
	}
	dir := source + "/" + tag + "/"
	sidecar, status, err := get(ctx, client(markerTimeout), dir+asset+".sha256", sidecarLimit)
	if err != nil {
		if status == http.StatusNotFound {
			return nil, fmt.Errorf("%s publishes no %s for this platform (%w)", tag, asset, err)
		}
		return nil, err
	}
	want, err := parseSidecar(string(sidecar), asset)
	if err != nil {
		return nil, err
	}
	body, _, err := get(ctx, client(binaryTimeout), dir+asset, binaryLimit)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("checksum mismatch for %s %s (published %s, downloaded %s) - refusing to install", asset, tag, want, got)
	}
	return body, nil
}

// parseSidecar reads a shasum-format sidecar: exactly one non-empty
// record, "<sha256 hex> <asset>" (an optional * binary-mode marker on the
// name), naming exactly this asset.
func parseSidecar(text, asset string) (string, error) {
	var records []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			records = append(records, line)
		}
	}
	if len(records) != 1 {
		return "", fmt.Errorf("the checksum file for %s holds %d records, want exactly one", asset, len(records))
	}
	fields := strings.Fields(records[0])
	if len(fields) != 2 {
		return "", fmt.Errorf("the checksum file for %s is not \"<sha256>  %s\" (%q)", asset, asset, cut(records[0]))
	}
	want := strings.ToLower(fields[0])
	if _, err := hex.DecodeString(want); err != nil || len(want) != 64 {
		return "", fmt.Errorf("the checksum file for %s carries no sha256 (%q)", asset, cut(fields[0]))
	}
	if strings.TrimPrefix(fields[1], "*") != asset {
		return "", fmt.Errorf("the checksum file for %s names %q instead", asset, cut(fields[1]))
	}
	return want, nil
}

// Target resolves the file to replace: the running executable with
// symlinks resolved, so a symlinked install updates the real file and
// keeps the link.
func Target() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate the running kyacode: %w", err)
	}
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", exe, err)
	}
	return real, nil
}

// CleanMovedAside removes the binary an earlier windows update moved
// aside (only this package's own name for it). Called on every update
// run, before any version decision, so an up-to-date run still cleans.
func CleanMovedAside(target string) {
	_ = os.Remove(target + oldSuffix)
}

// errLockBusy reports a lock another process holds.
var errLockBusy = errors.New("lock held")

// errOwner is the refusal when the staged binary cannot take the
// install's owner.
func errOwner(uid int, err error) error {
	return fmt.Errorf("the install belongs to uid %d and the new binary cannot be given that owner (%v) - run kyacode update as that user", uid, err)
}

// Lock takes the update lock for target: an OS lock on a file beside it,
// which the OS releases when the process exits however it exits (an
// interrupt that ends the process cannot leave a held lock, and a file
// left behind is simply locked again). A lock held by another live
// update is refused. An existing lock file is opened without following a
// symlink; a lock file this run creates (exclusively) is handed, through
// its descriptor, to the install's owner, so a run as root leaves a file
// the owner can reopen. The returned release drops the lock and removes
// the file.
func Lock(target string) (release func(), err error) {
	path := target + lockSuffix
	for attempt := 0; attempt < 3; attempt++ {
		f, created, err := openLock(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // the holder released (removed) it between our two opens: retry
		}
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				if _, lerr := os.Lstat(path); lerr == nil {
					return nil, fmt.Errorf("cannot open the update lock %s (%v) - if no update is running, it was left by another user's interrupted update and can be removed", path, err)
				}
			}
			return nil, writeHint(filepath.Dir(target), err)
		}
		if err := tryLock(f); err != nil {
			f.Close()
			if errors.Is(err, errLockBusy) {
				return nil, fmt.Errorf("another kyacode update is running on %s", target)
			}
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		// The path must still name the file we locked: a previous holder
		// may have removed it between our open and our lock.
		held, herr := f.Stat()
		now, nerr := os.Lstat(path)
		if herr == nil && nerr == nil && os.SameFile(held, now) {
			if created {
				if ti, err := os.Stat(target); err == nil {
					giveOwner(f, ti)
				}
			}
			return func() { releaseLock(f, path) }, nil
		}
		f.Close()
	}
	return nil, fmt.Errorf("lock %s: the lock file kept changing under us", path)
}

// openLock opens the lock file: created exclusively when absent (created
// reports it), else the existing file, never through a symlink.
func openLock(path string) (f *os.File, created bool, err error) {
	f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err == nil {
		return f, true, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return nil, false, err
	}
	f, err = os.OpenFile(path, os.O_RDWR|noFollow, 0)
	if err != nil {
		return nil, false, err
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, false, fmt.Errorf("%s is not a regular file", path)
	}
	return f, false, nil
}

// writeHint wraps a failed write into the target's directory with what
// to do about it.
func writeHint(dir string, err error) error {
	return fmt.Errorf("cannot write into %s (%w) - update as the user that owns it, or rerun the installer", dir, err)
}

// rename is os.Rename; tests replace it to drive the swap's failure paths.
var rename = os.Rename

// InstalledVersion runs target's `version` and returns the tag on its
// first line ("kyacode <tag>"), or an error when it does not answer so.
func InstalledVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(string(out), "\n")
	first = strings.TrimSuffix(first, "\r")
	tag, ok := strings.CutPrefix(first, "kyacode ")
	if !ok || tag == "" || strings.ContainsAny(tag, " \t") {
		return "", fmt.Errorf("version answered %q", cut(first))
	}
	return tag, nil
}

// Install replaces target with body, which must report tag. The caller
// holds the update lock. On any failure before the swap the target is
// left as it was and the staged copy removed; goos selects the swap: a
// direct rename over the target, or on windows the move-aside of the
// running binary first (see the package doc for the one window where
// the binary sits only at <target><oldSuffix>).
func Install(ctx context.Context, target string, body []byte, tag, goos string) error {
	dir := filepath.Dir(target)
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".kyacode-update-*"+filepath.Ext(target))
	if err != nil {
		return writeHint(dir, err)
	}
	staged := f.Name()
	placed := false
	defer func() {
		if !placed {
			_ = os.Remove(staged)
		}
	}()
	if _, err := f.Write(body); err != nil {
		f.Close()
		return writeHint(dir, err)
	}
	if err := f.Close(); err != nil {
		return writeHint(dir, err)
	}
	// The installed binary's own permissions carry over exactly (on
	// windows only the read-only bit exists, and it carries over too).
	if err := os.Chmod(staged, info.Mode().Perm()); err != nil {
		return err
	}
	if err := matchOwner(staged, info); err != nil {
		return err
	}
	got, err := InstalledVersion(ctx, staged)
	if err != nil {
		return fmt.Errorf("the downloaded %s does not run on this machine: %w", tag, err)
	}
	if got != tag {
		return fmt.Errorf("the downloaded binary reports %s, not %s - refusing to install", cut(got), tag)
	}
	if goos != "windows" {
		if err := rename(staged, target); err != nil {
			return writeHint(dir, err)
		}
		placed = true
		return nil
	}
	old := target + oldSuffix
	_ = os.Remove(old)
	if err := rename(target, old); err != nil {
		return fmt.Errorf("move the running %s aside: %w (close other running kyacode instances and retry; if access is denied, update as a user who may write to %s)", target, err, dir)
	}
	if err := rename(staged, target); err != nil {
		if rerr := rename(old, target); rerr != nil {
			return fmt.Errorf("place the new binary: %w; restoring the previous one also failed (%v) - it is at %s, rename it back to %s", err, rerr, old, target)
		}
		return fmt.Errorf("place the new binary: %w (the previous binary was restored)", err)
	}
	placed = true
	_ = os.Remove(old) // fails while this process runs; the next update removes it
	return nil
}
