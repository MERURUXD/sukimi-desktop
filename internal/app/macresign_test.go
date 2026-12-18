package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseSignature(t *testing.T) {
	signed := parseSignature("Executable=/x\nIdentifier=io.example\nAuthority=Apple Development: Test (PERSON1)\nAuthority=Apple Worldwide Developer Relations Certification Authority\nTeamIdentifier=TEAM123\n")
	if signed.team != "TEAM123" || signed.authority != "Apple Development: Test (PERSON1)" {
		t.Fatalf("certificate signature = %+v", signed)
	}
	if s := parseSignature("Identifier=io.example\nSignature=adhoc\nTeamIdentifier=not set\n"); s.team != "" || s.authority != "" {
		t.Fatalf("ad hoc signature = %+v", s)
	}
}

func testCert(t *testing.T, cn, team string, notAfter time.Time) (pemBytes []byte, hash string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn, OrganizationalUnit: []string{team}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum(der)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), strings.ToUpper(hex.EncodeToString(sum[:]))
}

func TestPickIdentityKeepsTheInstalledTeam(t *testing.T) {
	year := time.Now().Add(365 * 24 * time.Hour)
	mine, mineHash := testCert(t, "Apple Development: Test (PERSON1)", "TEAM123", year)
	other, otherHash := testCert(t, "Apple Development: Other (PERSON2)", "OTHER99", year)
	old, oldHash := testCert(t, "Apple Development: Old (PERSON3)", "TEAM123", time.Now().Add(-time.Hour))
	list := "  1) " + otherHash + " \"Apple Development: Other (PERSON2)\"\n" +
		"  2) " + oldHash + " \"Apple Development: Old (PERSON3)\"\n" +
		"  3) " + mineHash + " \"Apple Development: Test (PERSON1)\"\n     3 valid identities found\n"
	ids := parseIdentities(list, slices.Concat(other, old, mine))
	if len(ids) != 2 {
		t.Fatalf("expired certificates must not be offered: %+v", ids)
	}
	id, ok := pickIdentity(ids, codeSignature{team: "TEAM123", authority: "Apple Development: Test (PERSON1)"})
	if !ok || id.hash != mineHash {
		t.Fatalf("picked %+v, %v; want the installed team's certificate", id, ok)
	}
	if _, ok := pickIdentity(ids, codeSignature{team: "MISSING1"}); ok {
		t.Fatal("an identity of another team was accepted")
	}
}

// fakeSign stands in for codesign and security. Signed components remember the team, like the real tools.
type fakeSign struct {
	t        *testing.T
	team     map[string]string
	ent      map[string]string
	calls    []string
	listing  string
	certs    []byte
	refuse   bool // codesign reports a denied keychain prompt
	dropEnts bool // signing loses the entitlements
	hash     string
}

func (f *fakeSign) run(_ context.Context, name string, args ...string) ([]byte, error) {
	path := args[len(args)-1]
	switch {
	case name == "security" && args[0] == "find-identity":
		return []byte(f.listing), nil
	case name == "security":
		return f.certs, nil
	case name == "codesign" && args[0] == "-dvv":
		if team := f.team[path]; team != "" {
			return []byte("Authority=Apple Development: Test (PERSON1)\nTeamIdentifier=" + team + "\n"), nil
		}
		return []byte("Signature=adhoc\nTeamIdentifier=not set\n"), nil
	case name == "codesign" && args[0] == "-d":
		return []byte("Executable=" + path + "\n<?xml version=\"1.0\"?><plist>" + f.ent[path] + "</plist>"), nil
	case name == "codesign" && args[0] == "--verify":
		return nil, nil
	case name == "codesign" && args[0] == "--force":
		f.calls = append(f.calls, strings.Join(args, " "))
		if f.refuse {
			return []byte(path + ": errSecInternalComponent"), errors.New("exit status 1")
		}
		if !slices.Contains(args, f.hash) {
			f.t.Errorf("signed with another identity: %q", args)
		}
		f.team[path] = "TEAM123"
		if f.dropEnts {
			f.ent[path] = ""
		}
		return nil, nil
	}
	f.t.Fatalf("unexpected command %s %q", name, args)
	return nil, nil
}

// stageFixture lays out an installed app and MyGo's staged update next to it.
func stageFixture(t *testing.T, signedInstall bool) (installed, staged string, f *fakeSign) {
	t.Helper()
	dir := t.TempDir()
	installed = filepath.Join(dir, "Sukimi.app")
	staged = filepath.Join(dir, ".Sukimi.app.update-123", "app", "Sukimi.app")
	put := func(path string, data []byte) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	macho := []byte{0xcf, 0xfa, 0xed, 0xfe, 0, 0}
	put(filepath.Join(installed, "Contents", "MacOS", "Sukimi"), macho)
	put(filepath.Join(staged, "Contents", "MacOS", "Sukimi"), macho)
	put(filepath.Join(staged, "Contents", "Resources", "upscale", "libonnxruntime.dylib"), macho)
	put(filepath.Join(staged, "Contents", "Resources", "icon.png"), []byte("png"))
	put(filepath.Join(staged, "Contents", "PlugIns", "SukimiWidgets.appex", "Contents", "MacOS", "SukimiWidgets"), macho)
	pemBytes, hash := testCert(t, "Apple Development: Test (PERSON1)", "TEAM123", time.Now().Add(time.Hour))
	f = &fakeSign{t: t, team: map[string]string{}, ent: map[string]string{}, certs: pemBytes, hash: hash,
		listing: "  1) " + hash + " \"Apple Development: Test (PERSON1)\"\n"}
	if signedInstall {
		f.team[installed] = "TEAM123"
	}
	// Entitlements are read where the bundle sits while signing: moved out of the helper's path.
	hidden := filepath.Join(dir, ".Sukimi.app.update-123", "resign", "Sukimi.app")
	f.ent[filepath.Join(hidden, "Contents", "PlugIns", "SukimiWidgets.appex")] = "<key>com.apple.security.app-sandbox</key><true/>"
	f.ent[hidden] = "<key>com.apple.security.cs.allow-unsigned-executable-memory</key><true/>"
	return installed, staged, f
}

func sameVersion(v string) func(string) string { return func(string) string { return v } }

func TestResignStagedSignsInsideOutWithTheInstalledTeam(t *testing.T) {
	installed, staged, f := stageFixture(t, true)
	if err := resignStaged(t.Context(), f.run, installed, "0.1.1-dev.2", sameVersion("0.1.1-dev.2")); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 3 {
		t.Fatalf("codesign calls = %q", f.calls)
	}
	for i, want := range []string{"libonnxruntime.dylib", "SukimiWidgets.appex", "Sukimi.app"} {
		if !strings.HasSuffix(f.calls[i], want) || !strings.Contains(f.calls[i], "--options runtime") || !strings.Contains(f.calls[i], "--preserve-metadata=entitlements") {
			t.Fatalf("call %d = %q, want %s signed with hardened runtime and its entitlements", i, f.calls[i], want)
		}
	}
	if !strings.Contains(f.calls[1], "--deep") {
		t.Fatalf("the widget extension must be signed as a whole: %q", f.calls[1])
	}
	if _, err := os.Stat(filepath.Join(staged, "Contents", "MacOS", "Sukimi")); err != nil {
		t.Fatalf("the signed bundle is not back where MyGo's helper expects it: %v", err)
	}
}

func TestResignStagedFailureNeverLeavesTheCIBundleForTheHelper(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind resignKind
		set  func(*fakeSign)
	}{
		{"钥匙串拒绝", resignKeychain, func(f *fakeSign) { f.refuse = true }},
		{"权限丢失", resignVerify, func(f *fakeSign) { f.dropEnts = true }},
		{"证书缺失", resignIdentity, func(f *fakeSign) { f.listing = "     0 valid identities found\n" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installed, staged, f := stageFixture(t, true)
			tc.set(f)
			err := resignStaged(t.Context(), f.run, installed, "0.1.1-dev.2", sameVersion("0.1.1-dev.2"))
			var re *resignError
			if !errors.As(err, &re) || re.kind != tc.kind {
				t.Fatalf("err = %v, want kind %d", err, tc.kind)
			}
			if tc.kind == resignIdentity {
				// The check runs before anything moves; Install also runs it before downloading.
				if _, err := os.Stat(staged); err != nil {
					t.Fatalf("a failed preflight moved the staged bundle: %v", err)
				}
				return
			}
			if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the ad hoc bundle is still where MyGo's helper would swap it in: %v", err)
			}
			if _, err := os.Stat(filepath.Join(installed, "Contents", "MacOS", "Sukimi")); err != nil {
				t.Fatalf("the installed app was touched: %v", err)
			}
		})
	}
}

func TestResignStagedLeavesAdHocInstallsAlone(t *testing.T) {
	installed, staged, f := stageFixture(t, false)
	if err := resignStaged(t.Context(), f.run, installed, "0.1.1-dev.2", sameVersion("0.1.1-dev.2")); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("an ad hoc install was re-signed: %q", f.calls)
	}
	if _, err := os.Stat(staged); err != nil {
		t.Fatal(err)
	}
}

func TestStagedBundleMatchesTheVersion(t *testing.T) {
	installed, staged, _ := stageFixture(t, true)
	if _, err := stagedBundle(installed, "0.1.1-dev.3", sameVersion("0.1.1-dev.2")); err == nil {
		t.Fatal("a staged bundle of another version was accepted")
	}
	got, err := stagedBundle(installed, "0.1.1-dev.2", sameVersion("0.1.1-dev.2"))
	if err != nil || got != staged {
		t.Fatalf("stagedBundle = %q, %v", got, err)
	}
}

// TestStagedBundleLayout pins the private layout of MyGo's staged macOS update that stagedBundle relies on.
func TestStagedBundleLayout(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/egoist/mygo").Output()
	if err != nil {
		t.Skipf("cannot locate the MyGo module: %v", err)
	}
	src, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(out)), "updater.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"os.MkdirTemp(filepath.Dir(target), workPattern(target))",
		"return \".\" + name + \".update-\"",
		"unpacked := filepath.Join(work, \"app\")",
		"if mv \"$new\" \"$target\"; then",
		"mv \"$work/old\" \"$target\"",
	} {
		if !strings.Contains(string(src), want) {
			t.Fatalf("MyGo's staged update layout changed (%q is gone); update stagedBundle and resignStaged", want)
		}
	}
}
