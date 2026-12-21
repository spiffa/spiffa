package store

import (
	"bytes"
	"encoding/base32"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTokensNameTheirAgent(t *testing.T) {
	s := openTest(t)
	token := must(t, s, func(tx *Tx) (string, error) { return tx.NewToken("claude-code") })
	other := must(t, s, func(tx *Tx) (string, error) { return tx.NewToken("claude-code") })
	if len(token) < 40 || token == other {
		t.Fatalf("tokens %q and %q, want two long random ones", token, other)
	}
	p, err := s.TokenPrincipal(t.Context(), token)
	if err != nil || p != (Principal{ID: "claude-code", Kind: "agent", Name: "Claude Code"}) {
		t.Fatalf("TokenPrincipal = %+v, %v", p, err)
	}
	var stored int
	if err := s.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM tokens WHERE token_hash = CAST(?1 AS BLOB) OR id = ?1", token).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("the token is stored as it is (%d, %v); only its hash may be", stored, err)
	}

	for name, tok := range map[string]string{"an unknown token": "nope", "an empty token": "", "a part of a token": token[:len(token)-1]} {
		if _, err := s.TokenPrincipal(t.Context(), tok); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
	mustExec(t, s, "UPDATE tokens SET revoked = ?", Now())
	if _, err := s.TokenPrincipal(t.Context(), token); !errors.Is(err, ErrNotFound) {
		t.Errorf("a revoked token: %v, want ErrNotFound", err)
	}

	for _, id := range []string{"owner", "nobody"} {
		if _, err := write(t, s, func(tx *Tx) (string, error) { return tx.NewToken(id) }); !errors.Is(err, ErrInvalid) {
			t.Errorf("a token for %s: %v, want ErrInvalid", id, err)
		}
	}

	owner, err := s.Principal(t.Context(), OwnerID)
	if err != nil || owner != (Principal{ID: "owner", Kind: "owner", Name: "You"}) {
		t.Fatalf("Principal(owner) = %+v, %v", owner, err)
	}
	// callers take the owner from Owner, without reading the database
	if Owner() != owner {
		t.Fatalf("Owner() = %+v, want the migration's %+v", Owner(), owner)
	}
	if _, err := s.Principal(t.Context(), "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Principal(nobody): %v, want ErrNotFound", err)
	}
}

// TokenWorks tells from the outside whether a token works, while a server has
// the database open and while none does, and leaves the home as it is.
func TestTokenWorks(t *testing.T) {
	home := filepath.Join(t.TempDir(), "a #home")
	if runtime.GOOS != "windows" { // which has no such name
		home += "?"
	}
	works := func(when, token string, want bool) {
		t.Helper()
		if got, err := TokenWorks(t.Context(), home, token); got != want || err != nil {
			t.Errorf("%s: %v, %v; want %v", when, got, err, want)
		}
	}
	works("without a home", "nope", false)
	if _, err := os.Stat(home); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("asking made the home: %v", err)
	}
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	var tokens [2]string
	for i := range tokens {
		tokens[i] = must(t, s, func(tx *Tx) (string, error) { return tx.NewToken("claude-code") })
	}
	mustExec(t, s, "UPDATE tokens SET revoked = ? WHERE token_hash = ?", Now(), secretHash(tokens[1]))
	ask := func(when string) {
		t.Helper()
		works("a token "+when, tokens[0], true)
		works("a revoked token "+when, tokens[1], false)
		works("an unknown token "+when, "nope", false)
	}
	ask("with the database open")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(home, "spiffa.db"))
	if err != nil {
		t.Fatal(err)
	}
	ask("with the database closed")
	if after, err := os.ReadFile(filepath.Join(home, "spiffa.db")); err != nil || !bytes.Equal(after, before) {
		t.Errorf("asking changed the database (%v)", err)
	}
	if err := os.WriteFile(filepath.Join(home, "spiffa.db"), []byte("no database at all, but long enough to be read as one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := TokenWorks(t.Context(), home, tokens[0]); err == nil || strings.Contains(err.Error(), tokens[0]) {
		t.Errorf("of a broken database: %v, want an error without the token", err)
	}
}

// claim is what ClaimPairingCode answers.
type claim struct{ deviceID, cookie string }

// pairedAt is the remote address the tests' devices pair on.
const pairedAt = "spiffa-test.trycloudflare.com"

func claimCode(tx *Tx, code, label string) (claim, error) {
	return claimCodeAt(tx, code, pairedAt, label)
}

func claimCodeAt(tx *Tx, code, host, label string) (claim, error) {
	id, cookie, err := tx.ClaimPairingCode(code, host, label, "Mozilla/5.0 (iPhone)")
	return claim{id, cookie}, err
}

func TestPairingCodesAreHashedSingleUseAndExpire(t *testing.T) {
	s := openTest(t)
	code := must(t, s, func(tx *Tx) (string, error) { return tx.NewPairingCode(OwnerID, 10*time.Minute) })
	if _, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(code); err != nil || len(code) != 26 {
		t.Fatalf("code %q: want 128 bits in base32 without padding (%v)", code, err)
	}
	var stored int
	if err := s.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM pairing_codes WHERE code_hash = CAST(? AS BLOB)", code).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("the code is stored as it is (%d, %v); only its hash may be", stored, err)
	}
	var expires string
	if err := s.Read().QueryRowContext(t.Context(), "SELECT expires FROM pairing_codes").Scan(&expires); err != nil {
		t.Fatal(err)
	}
	if at, err := time.Parse(TimeFormat, expires); err != nil || time.Until(at) < 9*time.Minute || time.Until(at) > 10*time.Minute {
		t.Errorf("the code expires at %s, want in 10 minutes", expires)
	}

	paired := must(t, s, func(tx *Tx) (claim, error) { return claimCode(tx, code, "Paired") })
	if paired.deviceID == "" || len(paired.cookie) < 40 {
		t.Fatalf("ClaimPairingCode = %+v, want a device and a long cookie", paired)
	}
	d, err := s.DeviceByCookie(t.Context(), paired.cookie, pairedAt)
	if err != nil || d.ID != paired.deviceID || d.Principal != Owner() || d.Label != "Paired" || d.UserAgent != "Mozilla/5.0 (iPhone)" || d.Created == "" || d.Revoked != "" || d.Host != pairedAt {
		t.Fatalf("DeviceByCookie = %+v, %v", d, err)
	}
	if err := s.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM devices WHERE cookie_hash = CAST(? AS BLOB)", paired.cookie).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("the cookie is stored as it is (%d, %v); only its hash may be", stored, err)
	}
	var usedBy string
	if err := s.Read().QueryRowContext(t.Context(), "SELECT used_by_device FROM pairing_codes WHERE used IS NOT NULL").Scan(&usedBy); err != nil || usedBy != paired.deviceID {
		t.Errorf("the used code names device %q (%v), want %s", usedBy, err, paired.deviceID)
	}

	expired := must(t, s, func(tx *Tx) (string, error) { return tx.NewPairingCode(OwnerID, -time.Second) })
	for name, c := range map[string]string{"a used code": code, "an expired code": expired, "an unknown code": "AAAAAAAAAAAAAAAAAAAAAAAAAA", "no code": ""} {
		if _, err := write(t, s, func(tx *Tx) (claim, error) { return claimCode(tx, c, "Tablet") }); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
	if n := count(t, s, "devices"); n != 1 {
		t.Errorf("%d devices after the refused claims, want 1", n)
	}
	for name, cookie := range map[string]string{"an unknown cookie": "nope", "no cookie": "", "the code": code} {
		if _, err := s.DeviceByCookie(t.Context(), cookie, pairedAt); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
}

func TestRevokedDevicesAndTokensStopWorking(t *testing.T) {
	s := openTest(t)
	pair := func(label string) claim {
		code := must(t, s, func(tx *Tx) (string, error) { return tx.NewPairingCode(OwnerID, time.Minute) })
		return must(t, s, func(tx *Tx) (claim, error) { return claimCode(tx, code, label) })
	}
	paired, tablet := pair("Paired"), pair("Tablet")
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.RevokeDevice(paired.deviceID) }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeviceByCookie(t.Context(), paired.cookie, pairedAt); !errors.Is(err, ErrNotFound) {
		t.Errorf("a revoked device's cookie: %v, want ErrNotFound", err)
	}
	if _, err := s.DeviceByCookie(t.Context(), tablet.cookie, pairedAt); err != nil {
		t.Errorf("the other device: %v", err)
	}
	// revoking again changes nothing; an unknown device is not there
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.RevokeDevice(paired.deviceID) }); err != nil {
		t.Errorf("revoking again: %v", err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.RevokeDevice("nope") }); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking an unknown device: %v, want ErrNotFound", err)
	}
	devices, err := s.Devices(t.Context())
	if err != nil || len(devices) != 2 || devices[0].Label != "Tablet" || devices[0].Revoked != "" || devices[1].Label != "Paired" || devices[1].Revoked == "" {
		t.Fatalf("Devices = %+v, %v; want both, the newest first, the paired device revoked", devices, err)
	}

	token := must(t, s, func(tx *Tx) (string, error) { return tx.NewToken("codex") })
	tokens, err := s.Tokens(t.Context())
	if err != nil || len(tokens) != 1 || tokens[0].PrincipalID != "codex" || tokens[0].Created == "" || tokens[0].LastUsed != "" || tokens[0].Revoked != "" {
		t.Fatalf("Tokens = %+v, %v", tokens, err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.RevokeToken(tokens[0].ID) }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TokenPrincipal(t.Context(), token); !errors.Is(err, ErrNotFound) {
		t.Errorf("a revoked token: %v, want ErrNotFound", err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.RevokeToken("nope") }); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking an unknown token: %v, want ErrNotFound", err)
	}
	if tokens, _ := s.Tokens(t.Context()); len(tokens) != 1 || tokens[0].Revoked == "" {
		t.Errorf("Tokens after the revoke = %+v", tokens)
	}
}

// A device's cookie works only at the remote address it paired on;
// one paired before addresses were kept works at none. Revoking the devices
// of other addresses than the new one leaves those paired there.
func TestDevicesWorkAtTheirAddressOnly(t *testing.T) {
	s := openTest(t)
	const moved = "moved-spiffa.trycloudflare.com"
	pair := func(host, label string) claim {
		code := must(t, s, func(tx *Tx) (string, error) { return tx.NewPairingCode(OwnerID, time.Minute) })
		return must(t, s, func(tx *Tx) (claim, error) { return claimCodeAt(tx, code, host, label) })
	}
	paired, old, there := pair(pairedAt, "Paired"), pair(pairedAt, "Old"), pair(moved, "There")
	mustExec(t, s, "UPDATE devices SET host = NULL WHERE id = ?", old.deviceID)
	if _, err := s.DeviceByCookie(t.Context(), paired.cookie, moved); !errors.Is(err, ErrNotFound) {
		t.Errorf("a cookie at another address: %v, want ErrNotFound", err)
	}
	for _, host := range []string{pairedAt, moved, ""} {
		if _, err := s.DeviceByCookie(t.Context(), old.cookie, host); !errors.Is(err, ErrNotFound) {
			t.Errorf("a device without an address at %q: %v, want ErrNotFound", host, err)
		}
	}
	if d, err := s.DeviceByCookie(t.Context(), there.cookie, moved); err != nil || d.ID != there.deviceID {
		t.Errorf("a cookie at its own address: %+v, %v", d, err)
	}
	revoked := must(t, s, func(tx *Tx) ([]string, error) { return tx.RevokeDevicesElsewhere(moved) })
	slices.Sort(revoked)
	want := []string{paired.deviceID, old.deviceID}
	slices.Sort(want)
	if !slices.Equal(revoked, want) {
		t.Errorf("RevokeDevicesElsewhere = %v, want the paired device and the old device %v", revoked, want)
	}
	if again := must(t, s, func(tx *Tx) ([]string, error) { return tx.RevokeDevicesElsewhere(moved) }); len(again) != 0 {
		t.Errorf("RevokeDevicesElsewhere again = %v, want none", again)
	}
	devices, err := s.Devices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range devices {
		if (d.Revoked != "") != (d.ID != there.deviceID) {
			t.Errorf("device %s revoked %q", d.Label, d.Revoked)
		}
	}
}

// A device unseen for 60 days, counted from its last sight, or from its
// pairing while it was never seen, is refused at once, before a collection
// revokes it; RevokeUnseenDevices then revokes those alone, and never again.
func TestDeviceUnseenFor60DaysIsRefused(t *testing.T) {
	s := openTest(t)
	now := time.Now()
	ago := func(d time.Duration) string { return timeText(now.Add(-d)) }
	const day = 24 * time.Hour
	var unseen []string
	for _, c := range []struct {
		label         string
		created, seen string // seen "" for never
		letIn         bool
	}{
		{"seen 60 days and a minute ago", ago(90 * day), ago(60*day + time.Minute), false},
		{"seen a minute less than 60 days ago", ago(90 * day), ago(60*day - time.Minute), true},
		{"seen 59 days ago", ago(90 * day), ago(59 * day), true},
		{"never seen, paired 61 days ago", ago(61 * day), "", false},
		{"never seen, paired 59 days ago", ago(59 * day), "", true},
	} {
		code := must(t, s, func(tx *Tx) (string, error) { return tx.NewPairingCode(OwnerID, time.Minute) })
		d := must(t, s, func(tx *Tx) (claim, error) { return claimCode(tx, code, c.label) })
		mustExec(t, s, "UPDATE devices SET created = ?, last_seen = ? WHERE id = ?", c.created, orNull(c.seen), d.deviceID)
		for range 2 { // a refusal is no sight
			if got, err := s.DeviceByCookie(t.Context(), d.cookie, pairedAt); c.letIn && (err != nil || got.ID != d.deviceID) ||
				!c.letIn && !errors.Is(err, ErrNotFound) {
				t.Errorf("%s: %+v, %v; want it let in %t", c.label, got, err, c.letIn)
			}
		}
		if !c.letIn {
			unseen = append(unseen, d.deviceID)
		}
	}
	revoked := must(t, s, func(tx *Tx) ([]string, error) { return tx.RevokeUnseenDevices(now) })
	slices.Sort(revoked)
	slices.Sort(unseen)
	if !slices.Equal(revoked, unseen) {
		t.Errorf("RevokeUnseenDevices = %v, want %v", revoked, unseen)
	}
	if again := must(t, s, func(tx *Tx) ([]string, error) { return tx.RevokeUnseenDevices(now) }); len(again) != 0 {
		t.Errorf("RevokeUnseenDevices again = %v, want none", again)
	}
	devices, err := s.Devices(t.Context())
	if err != nil || len(devices) != 5 {
		t.Fatalf("%d devices (%v), want all 5 listed", len(devices), err)
	}
	for _, d := range devices {
		if (d.Revoked != "") != slices.Contains(unseen, d.ID) {
			t.Errorf("%s: revoked %q", d.Label, d.Revoked)
		}
	}
}

// DeviceSeen writes a device's last sight and address, and TokenUsed a
// token's last use, each time: how often is the service's rule.
func TestLastUseWritten(t *testing.T) {
	s := openTest(t)
	code := must(t, s, func(tx *Tx) (string, error) { return tx.NewPairingCode(OwnerID, time.Minute) })
	paired := must(t, s, func(tx *Tx) (claim, error) { return claimCode(tx, code, "Paired") })
	tablet := must(t, s, func(tx *Tx) (claim, error) {
		code, err := tx.NewPairingCode(OwnerID, time.Minute)
		if err != nil {
			return claim{}, err
		}
		return claimCode(tx, code, "Tablet")
	})
	for _, ip := range []string{"203.0.113.7", "203.0.113.8"} {
		if err := s.DeviceSeen(t.Context(), paired.deviceID, ip); err != nil {
			t.Fatal(err)
		}
	}
	devices, err := s.Devices(t.Context())
	if err != nil || len(devices) != 2 {
		t.Fatalf("Devices = %+v, %v", devices, err)
	}
	if d := devices[1]; d.LastIP != "203.0.113.8" || d.LastSeen == "" {
		t.Errorf("the paired device %+v, want its last sight written", d)
	}
	if d := devices[0]; d.ID != tablet.deviceID || d.LastIP != "" || d.LastSeen != "" {
		t.Errorf("the tablet %+v, want it never seen", d)
	}

	token := must(t, s, func(tx *Tx) (string, error) { return tx.NewToken("claude-code") })
	for range 2 {
		mustExec(t, s, "UPDATE tokens SET last_used = NULL")
		if err := s.TokenUsed(t.Context(), token); err != nil {
			t.Fatal(err)
		}
		if tokens, _ := s.Tokens(t.Context()); len(tokens) != 1 || tokens[0].LastUsed == "" {
			t.Fatalf("Tokens after a use = %+v", tokens)
		}
	}
}

// A thread's first comment and a reply record the paired device they were
// written on.
func TestCommentsRecordTheirDevice(t *testing.T) {
	s, v := openWithVersion(t)
	code := must(t, s, func(tx *Tx) (string, error) { return tx.NewPairingCode(OwnerID, time.Minute) })
	paired := must(t, s, func(tx *Tx) (claim, error) { return claimCode(tx, code, "Paired") })
	th := must(t, s, func(tx *Tx) (Thread, error) {
		return tx.NewThread(NewThread{AssetID: v.AssetID, VersionID: v.ID, AuthorID: OwnerID, DeviceID: paired.deviceID, Body: "too yellow"})
	})
	fromPaired := must(t, s, func(tx *Tx) (Comment, error) {
		return tx.Reply(NewReply{ThreadID: th.ID, AuthorID: OwnerID, DeviceID: paired.deviceID, Body: "and too big"})
	})
	here := reply(t, s, th.ID, OwnerID, "from the local machine")
	for id, want := range map[string]string{th.Comments[0].ID: paired.deviceID, fromPaired.ID: paired.deviceID, here.ID: ""} {
		var device string
		if err := s.Read().QueryRowContext(t.Context(), "SELECT coalesce(device_id, '') FROM comments WHERE id = ?", id).Scan(&device); err != nil || device != want {
			t.Errorf("comment %s records device %q (%v), want %q", id, device, err, want)
		}
	}
}
