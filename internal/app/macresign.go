package app

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

// Dev builds come from CI with an ad hoc signature. macOS only shows widgets of a certificate-signed app and ties
// them to its signing team, so an update that replaced a locally signed install with the CI bundle would drop the
// user's widgets. Before MyGo's helper swaps the staged bundle in at exit, re-sign it with an identity of the
// installed app's team from the user's keychain. The private key never leaves this Mac and CI needs no certificate.

// signRunner runs a code-signing tool and returns its combined output.
type signRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

type resignKind uint8

const (
	resignStage    resignKind = iota + 1 // The staged update could not be found.
	resignIdentity                       // No valid identity of the installed app's team.
	resignKeychain                       // The keychain is locked or the user denied access.
	resignSign                           // codesign failed.
	resignVerify                         // The result does not match the installed app.
)

type resignError struct {
	kind   resignKind
	team   string
	detail string
}

func (e *resignError) Error() string {
	if e.detail == "" {
		return fmt.Sprintf("re-sign update (kind %d, team %s)", e.kind, e.team)
	}
	return fmt.Sprintf("re-sign update (kind %d, team %s): %s", e.kind, e.team, e.detail)
}

func (e *resignError) text(m locales.Messages) string {
	switch e.kind {
	case resignIdentity:
		return m.SettingsUpdateErrorIdentity(e.team)
	case resignKeychain:
		return m.SettingsUpdateErrorKeychain()
	case resignVerify:
		return m.SettingsUpdateErrorVerify()
	case resignStage:
		return m.SettingsUpdateErrorStage()
	}
	return m.SettingsUpdateErrorSign()
}

// codeSignature is what codesign -dvv reports about a bundle.
type codeSignature struct {
	team      string // Empty for ad hoc signatures.
	authority string // The leaf certificate's common name.
}

func readSignature(ctx context.Context, run signRunner, path string) (codeSignature, error) {
	out, err := run(ctx, "codesign", "-dvv", path)
	if err != nil {
		return codeSignature{}, fmt.Errorf("codesign -dvv %s: %w: %s", filepath.Base(path), err, bytes.TrimSpace(out))
	}
	return parseSignature(string(out)), nil
}

func parseSignature(out string) codeSignature {
	var s codeSignature
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "TeamIdentifier="); ok && v != "not set" {
			s.team = v
		}
		if v, ok := strings.CutPrefix(line, "Authority="); ok && s.authority == "" {
			s.authority = v
		}
		if line == "Signature=adhoc" {
			s.team, s.authority = "", ""
			return s
		}
	}
	return s
}

type signIdentity struct {
	hash, name, team string
}

var identityRow = regexp.MustCompile(`^\s*\d+\)\s+([0-9A-Fa-f]{40})\s+"(.*)"`)

// parseIdentities combines security find-identity (valid identities only) with the teams of the keychain's
// certificates, taken from each subject's organizational unit. An Apple Development name ends in the person's
// identifier rather than the team's, so the name alone cannot tell the team.
func parseIdentities(list string, certs []byte) []signIdentity {
	teams := map[string]string{}
	for {
		var block *pem.Block
		block, certs = pem.Decode(certs)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || len(cert.Subject.OrganizationalUnit) == 0 || time.Now().After(cert.NotAfter) {
			continue
		}
		sum := sha1.Sum(block.Bytes)
		teams[strings.ToUpper(hex.EncodeToString(sum[:]))] = cert.Subject.OrganizationalUnit[0]
	}
	var out []signIdentity
	for line := range strings.SplitSeq(list, "\n") {
		m := identityRow.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		hash := strings.ToUpper(m[1])
		if team := teams[hash]; team != "" && !slices.ContainsFunc(out, func(id signIdentity) bool { return id.hash == hash }) {
			out = append(out, signIdentity{hash: hash, name: m[2], team: team})
		}
	}
	return out
}

// pickIdentity prefers the certificate that signed the installed app, then any Apple Development or Developer ID
// identity of the same team. Another team would make macOS treat the update as a different app.
func pickIdentity(ids []signIdentity, sig codeSignature) (signIdentity, bool) {
	for _, id := range ids {
		if id.team == sig.team && id.name == sig.authority {
			return id, true
		}
	}
	for _, prefix := range []string{"Apple Development:", "Developer ID Application:", "Mac Developer:"} {
		for _, id := range ids {
			if id.team == sig.team && strings.HasPrefix(id.name, prefix) {
				return id, true
			}
		}
	}
	return signIdentity{}, false
}

func keychainIdentities(ctx context.Context, run signRunner) ([]signIdentity, error) {
	list, err := run(ctx, "security", "find-identity", "-v", "-p", "codesigning")
	if err != nil {
		return nil, fmt.Errorf("security find-identity: %w", err)
	}
	certs, err := run(ctx, "security", "find-certificate", "-a", "-p")
	if err != nil {
		return nil, fmt.Errorf("security find-certificate: %w", err)
	}
	return parseIdentities(string(list), certs), nil
}

// resignIdentityFor returns the identity that must sign updates of the installed bundle, or ok=false when the
// install is ad hoc signed and the CI signature can stay. It is called before the download, so a missing or expired
// certificate fails early and leaves the installed app untouched.
func resignIdentityFor(ctx context.Context, run signRunner, installed string) (id signIdentity, sig codeSignature, ok bool, err error) {
	sig, err = readSignature(ctx, run, installed)
	if err != nil {
		return id, sig, false, &resignError{kind: resignVerify, detail: err.Error()}
	}
	if sig.team == "" {
		return id, sig, false, nil
	}
	ids, err := keychainIdentities(ctx, run)
	if err != nil {
		return id, sig, false, &resignError{kind: resignIdentity, team: sig.team, detail: err.Error()}
	}
	id, found := pickIdentity(ids, sig)
	if !found {
		return id, sig, false, &resignError{kind: resignIdentity, team: sig.team}
	}
	return id, sig, true, nil
}

// stagedBundle finds the bundle MyGo's Updater left for its exit helper: <dir>/.<App>.app.update-*/app/<App>.app.
// MyGo keeps this layout private (updater.go, stageBundle), so a MyGo upgrade must keep TestStagedBundleLayout honest.
func stagedBundle(installed, version string, readVersion func(string) string) (string, error) {
	pattern := filepath.Join(filepath.Dir(installed), "."+filepath.Base(installed)+".update-*", "app", "*.app")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return "", err
	}
	var best string
	var bestTime time.Time
	for _, m := range matches {
		info, err := os.Stat(m)
		if err != nil || !info.IsDir() || readVersion(m) != version {
			continue
		}
		if best == "" || info.ModTime().After(bestTime) {
			best, bestTime = m, info.ModTime()
		}
	}
	if best == "" {
		return "", fmt.Errorf("no staged bundle of %s matches %s", version, pattern)
	}
	return best, nil
}

// nestedCode lists code inside Resources and Frameworks, deepest first, so each bundle is signed after its contents.
// PlugIns are returned separately: each extension keeps its own entitlements and is signed as a whole.
func nestedCode(bundle string) (nested, plugins []string, err error) {
	type item struct {
		path  string
		depth int
	}
	var items []item
	for _, root := range []string{"Resources", "Frameworks"} {
		dir := filepath.Join(bundle, "Contents", root)
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) && path == dir {
					return filepath.SkipDir
				}
				return err
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			code := false
			if d.IsDir() {
				switch strings.ToLower(filepath.Ext(path)) {
				case ".app", ".appex", ".bundle", ".framework", ".plugin", ".xpc":
					code = true
				}
			} else if d.Type().IsRegular() {
				code = isMachO(path)
			}
			if code && path != dir {
				items = append(items, item{path, strings.Count(path, string(filepath.Separator))})
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	slices.SortStableFunc(items, func(a, b item) int { return b.depth - a.depth })
	for _, it := range items {
		nested = append(nested, it.path)
	}
	entries, err := os.ReadDir(filepath.Join(bundle, "Contents", "PlugIns"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	for _, e := range entries {
		plugins = append(plugins, filepath.Join(bundle, "Contents", "PlugIns", e.Name()))
	}
	return nested, plugins, nil
}

func isMachO(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [4]byte
	if _, err := f.Read(b[:]); err != nil {
		return false
	}
	switch [4]byte(b) {
	case [4]byte{0xcf, 0xfa, 0xed, 0xfe}, [4]byte{0xce, 0xfa, 0xed, 0xfe}, // 64- and 32-bit little-endian
		[4]byte{0xca, 0xfe, 0xba, 0xbe}, [4]byte{0xbe, 0xba, 0xfe, 0xca}: // universal
		return true
	}
	return false
}

// keychainRefused tells a locked keychain or a denied access prompt from other codesign failures.
func keychainRefused(out []byte) bool {
	s := string(out)
	return strings.Contains(s, "errSecInternalComponent") || strings.Contains(s, "User interaction is not allowed") ||
		strings.Contains(s, "user canceled") || strings.Contains(s, "User canceled") || strings.Contains(s, "errSecAuthFailed")
}

// resignStaged re-signs the staged update in place of the CI's ad hoc signature, inside out, with the installed
// app's team. The bundle is moved out of the helper's path before any check that can fail: if a check fails or the
// app exits mid-way, the helper finds nothing to move in and puts the installed app back, so a half-signed or ad hoc
// bundle can never replace it.
func resignStaged(ctx context.Context, run signRunner, installed, version string, readVersion func(string) string) error {
	staged, err := stagedBundle(installed, version, readVersion)
	if err != nil {
		return &resignError{kind: resignStage, detail: err.Error()}
	}
	work := filepath.Join(filepath.Dir(filepath.Dir(staged)), "resign")
	_ = os.RemoveAll(work)
	if err := os.Mkdir(work, 0o755); err != nil {
		return &resignError{kind: resignStage, detail: err.Error()}
	}
	hidden := filepath.Join(work, filepath.Base(staged))
	if err := os.Rename(staged, hidden); err != nil {
		_ = os.RemoveAll(work)
		return &resignError{kind: resignStage, detail: err.Error()}
	}
	discard := func(err error) error {
		_ = os.RemoveAll(work)
		return err
	}
	// The identity was checked before the download, but the certificate can expire or be removed in the meantime.
	id, sig, ok, err := resignIdentityFor(ctx, run, installed)
	if err != nil {
		return discard(err)
	}
	if ok {
		if err := signBundle(ctx, run, hidden, id, sig); err != nil {
			return discard(err)
		}
	}
	if err := os.Rename(hidden, staged); err != nil {
		return discard(&resignError{kind: resignStage, team: sig.team, detail: err.Error()})
	}
	_ = os.RemoveAll(work)
	return nil
}

func signBundle(ctx context.Context, run signRunner, bundle string, id signIdentity, sig codeSignature) error {
	nested, plugins, err := nestedCode(bundle)
	if err != nil {
		return &resignError{kind: resignSign, team: sig.team, detail: err.Error()}
	}
	// Remember each component's entitlements so the result can be compared; --preserve-metadata keeps them, and a
	// mismatch would lose the widget sandbox exception or the executable memory that embedded Shiki's wazero needs.
	targets := append(slices.Clone(plugins), bundle)
	before := map[string]string{}
	for _, p := range targets {
		ent, err := entitlementsOf(ctx, run, p)
		if err != nil {
			return &resignError{kind: resignVerify, team: sig.team, detail: err.Error()}
		}
		before[p] = ent
	}
	base := []string{"--force", "--sign", id.hash, "--options", "runtime", "--timestamp=none", "--preserve-metadata=entitlements"}
	sign := func(path string, deep bool) error {
		args := slices.Clone(base)
		if deep {
			args = append(args, "--deep")
		}
		out, err := run(ctx, "codesign", append(args, path)...)
		if err == nil {
			return nil
		}
		if keychainRefused(out) {
			return &resignError{kind: resignKeychain, team: sig.team, detail: string(bytes.TrimSpace(out))}
		}
		return &resignError{kind: resignSign, team: sig.team, detail: fmt.Sprintf("%s: %v: %s", filepath.Base(path), err, bytes.TrimSpace(out))}
	}
	for _, p := range nested {
		if err := sign(p, false); err != nil {
			return err
		}
	}
	for _, p := range plugins {
		if err := sign(p, true); err != nil {
			return err
		}
	}
	if err := sign(bundle, false); err != nil {
		return err
	}
	if out, err := run(ctx, "codesign", "--verify", "--deep", "--strict", bundle); err != nil {
		return &resignError{kind: resignVerify, team: sig.team, detail: string(bytes.TrimSpace(out))}
	}
	for _, p := range targets {
		got, err := readSignature(ctx, run, p)
		if err != nil || got.team != sig.team {
			return &resignError{kind: resignVerify, team: sig.team, detail: fmt.Sprintf("%s: team %q", filepath.Base(p), got.team)}
		}
		ent, err := entitlementsOf(ctx, run, p)
		if err != nil || ent != before[p] {
			return &resignError{kind: resignVerify, team: sig.team, detail: filepath.Base(p) + ": entitlements changed"}
		}
	}
	return nil
}

// entitlementsOf returns a component's entitlements as codesign prints them, normalized for comparison.
func entitlementsOf(ctx context.Context, run signRunner, path string) (string, error) {
	out, err := run(ctx, "codesign", "-d", "--entitlements", "-", "--xml", path)
	if err != nil {
		return "", fmt.Errorf("codesign -d --entitlements %s: %w", filepath.Base(path), err)
	}
	// Older codesign versions prefix a header line; keep only the plist.
	s := string(out)
	if i := strings.Index(s, "<?xml"); i >= 0 {
		s = s[i:]
	} else if i := strings.Index(s, "<plist"); i >= 0 {
		s = s[i:]
	} else {
		s = ""
	}
	return strings.Join(strings.Fields(s), ""), nil
}
