package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// secretHash is a secret as the database keeps it: a token, a pairing code
// or a device's cookie by its SHA-256, so the database never holds one that
// works.
func secretHash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// randomBytes is n random bytes.
func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails: crypto/rand panics instead
	return b
}

// NewToken makes a token for an agent principal and returns it. It is 256
// random bits; only its hash is stored, so this is the one time it is seen.
func (tx *Tx) NewToken(principalID string) (string, error) {
	var kind string
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT kind FROM principals WHERE id = ?", principalID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) || kind != "" && kind != "agent" {
		return "", invalidf("%s is not an agent: tokens are for agents", principalID)
	}
	if err != nil {
		return "", fmt.Errorf("reading principal %s: %w", principalID, err)
	}
	token := base64.RawURLEncoding.EncodeToString(randomBytes(32))
	err = tx.exec("INSERT INTO tokens (id, principal_id, token_hash, created) VALUES (?, ?, ?, ?)", newID(), principalID, secretHash(token), Now())
	if err != nil {
		return "", fmt.Errorf("making a token for %s: %w", principalID, err)
	}
	return token, nil
}

// TokenPrincipal returns the principal a token was made for. A token that
// was never made, or was revoked, is an ErrNotFound.
func (s *Store) TokenPrincipal(ctx context.Context, token string) (Principal, error) {
	var p Principal
	err := s.read.QueryRowContext(ctx, `SELECT p.id, p.kind, p.display_name FROM tokens t JOIN principals p ON p.id = t.principal_id
		WHERE t.token_hash = ? AND t.revoked IS NULL`, secretHash(token)).Scan(&p.ID, &p.Kind, &p.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, notFound("unknown token")
	}
	if err != nil {
		return Principal{}, fmt.Errorf("reading a token: %w", err)
	}
	return p, nil
}

// TokenWorks tells whether token is one that the Spiffa of home made for an
// agent and did not revoke. It only reads the database there, which a server
// may have open; a home without one has made no token.
func TokenWorks(ctx context.Context, home, token string) (bool, error) {
	path := filepath.Join(home, "spiffa.db")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+readerParams+"&mode=ro")
	if err != nil {
		return false, fmt.Errorf("opening %s: %w", path, err)
	}
	defer db.Close()
	var works bool
	err = db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM tokens WHERE token_hash = ? AND revoked IS NULL)", secretHash(token)).Scan(&works)
	if err != nil {
		return false, fmt.Errorf("reading the tokens in %s: %w", path, err)
	}
	return works, nil
}

// Token is an agent's token as it is listed: never the token or its hash.
type Token struct {
	ID          string
	PrincipalID string
	Created     string
	LastUsed    string // "" until it is used
	Revoked     string // "" while it works
}

// Tokens lists every token, revoked ones too, the newest first.
func (s *Store) Tokens(ctx context.Context) ([]Token, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT id, principal_id, created, coalesce(last_used, ''), coalesce(revoked, '')
		FROM tokens ORDER BY created DESC, rowid DESC`)
	if err != nil {
		return nil, fmt.Errorf("listing tokens: %w", err)
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.PrincipalID, &t.Created, &t.LastUsed, &t.Revoked); err != nil {
			return nil, fmt.Errorf("listing tokens: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing tokens: %w", err)
	}
	return out, nil
}

// RevokeToken stops a token from working, at once. Revoking it again
// changes nothing; a token that is not there is an ErrNotFound.
func (tx *Tx) RevokeToken(id string) error {
	return tx.revoke("tokens", "token", id)
}

// revoke marks the device or token id in table revoked now, unless it is
// already.
func (tx *Tx) revoke(table, what, id string) error {
	res, err := tx.tx.ExecContext(tx.ctx, "UPDATE "+table+" SET revoked = coalesce(revoked, ?) WHERE id = ?", Now(), id)
	if err != nil {
		return fmt.Errorf("revoking %s %s: %w", what, id, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("revoking %s %s: %w", what, id, err)
	} else if n == 0 {
		return notFound("no " + what + " " + id)
	}
	return nil
}

// pairingCodes writes a pairing code: base32 without padding, which a link
// carries as it is.
var pairingCodes = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewPairingCode makes a code that pairs one device for a principal within
// ttl, and returns it. It is 128 random bits; only its hash is stored, so
// this is the one time it is seen.
func (tx *Tx) NewPairingCode(principalID string, ttl time.Duration) (string, error) {
	code := pairingCodes.EncodeToString(randomBytes(16))
	now := time.Now()
	err := tx.exec("INSERT INTO pairing_codes (code_hash, principal_id, created, expires) VALUES (?, ?, ?, ?)",
		secretHash(code), principalID, timeText(now), timeText(now.Add(ttl)))
	if err != nil {
		return "", fmt.Errorf("making a pairing code: %w", err)
	}
	return code, nil
}

// EndPairingCodes has no pairing code work that was made until now.
func (tx *Tx) EndPairingCodes() error {
	now := Now()
	if err := tx.exec("UPDATE pairing_codes SET expires = ? WHERE used IS NULL AND expires > ?", now, now); err != nil {
		return fmt.Errorf("ending the pairing codes: %w", err)
	}
	return nil
}

// PairingCodeWorks tells whether ClaimPairingCode would take a code now: one
// NewPairingCode made that is neither used nor expired.
func (s *Store) PairingCodeWorks(ctx context.Context, code string) (bool, error) {
	var works bool
	err := s.read.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pairing_codes WHERE code_hash = ? AND used IS NULL AND expires > ?)",
		secretHash(code), Now()).Scan(&works)
	if err != nil {
		return false, fmt.Errorf("looking a pairing code up: %w", err)
	}
	return works, nil
}

// ClaimPairingCode pairs a device with a code NewPairingCode made, once and
// before the code expires: it adds the device, labelled label, for the
// code's principal, at the remote address host, and returns its ID
// and its cookie. The cookie is 256 random bits; only its hash is stored. A
// code that was used, is out of date or was never made is an ErrNotFound.
func (tx *Tx) ClaimPairingCode(code, host, label, userAgent string) (deviceID, cookie string, err error) {
	now := Now()
	var principalID string
	err = tx.tx.QueryRowContext(tx.ctx, `UPDATE pairing_codes SET used = ? WHERE code_hash = ? AND used IS NULL AND expires > ?
		RETURNING principal_id`, now, secretHash(code), now).Scan(&principalID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", notFound("no such pairing code")
	}
	if err != nil {
		return "", "", fmt.Errorf("claiming a pairing code: %w", err)
	}
	deviceID, cookie = newID(), base64.RawURLEncoding.EncodeToString(randomBytes(32))
	err = tx.exec("INSERT INTO devices (id, principal_id, label, cookie_hash, user_agent, created, host) VALUES (?, ?, ?, ?, ?, ?, ?)",
		deviceID, principalID, label, secretHash(cookie), orNull(userAgent), now, host)
	if err == nil {
		err = tx.exec("UPDATE pairing_codes SET used_by_device = ? WHERE code_hash = ?", deviceID, secretHash(code))
	}
	if err != nil {
		return "", "", fmt.Errorf("pairing a device: %w", err)
	}
	return deviceID, cookie, nil
}

// Device is a browser that is paired for remote access, for a principal.
type Device struct {
	ID        string
	Principal Principal
	Label     string
	UserAgent string
	Created   string
	LastSeen  string // "" until it is first seen
	LastIP    string
	Revoked   string // "" while it may come in
	Host      string // the remote address it paired on; "" for none kept
}

const deviceColumns = `SELECT d.id, p.id, p.kind, p.display_name, d.label, coalesce(d.user_agent, ''), d.created,
	coalesce(d.last_seen, ''), coalesce(d.last_ip, ''), coalesce(d.revoked, ''), coalesce(d.host, '')
	FROM devices d JOIN principals p ON p.id = d.principal_id`

func scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var d Device
	err := row.Scan(&d.ID, &d.Principal.ID, &d.Principal.Kind, &d.Principal.Name, &d.Label, &d.UserAgent, &d.Created,
		&d.LastSeen, &d.LastIP, &d.Revoked, &d.Host)
	return d, err
}

// DeviceUnseenLimit is how long a device may go unseen, from its last sight,
// or from its pairing while it was never seen: after it the device is
// refused, and the next garbage collection revokes it (RevokeUnseenDevices).
// So a cookie on a device that was lost or given away stops working.
const DeviceUnseenLimit = 60 * 24 * time.Hour

// DeviceByCookie returns the device a cookie was made for, when it paired
// at the remote address host. A cookie that was never made, or whose device
// was revoked, paired at another address or went unseen for
// DeviceUnseenLimit, is an ErrNotFound.
func (s *Store) DeviceByCookie(ctx context.Context, cookie, host string) (Device, error) {
	d, err := scanDevice(s.read.QueryRowContext(ctx, deviceColumns+` WHERE d.cookie_hash = ? AND d.host = ? AND d.revoked IS NULL
		AND coalesce(d.last_seen, d.created) > ?`, secretHash(cookie), host, timeText(time.Now().Add(-DeviceUnseenLimit))))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, notFound("unknown device")
	}
	if err != nil {
		return Device{}, fmt.Errorf("reading a device: %w", err)
	}
	return d, nil
}

// Devices lists every device, revoked ones too, the newest first.
func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.read.QueryContext(ctx, deviceColumns+" ORDER BY d.created DESC, d.rowid DESC")
	if err != nil {
		return nil, fmt.Errorf("listing devices: %w", err)
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, fmt.Errorf("listing devices: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing devices: %w", err)
	}
	return out, nil
}

// RevokeDevice stops a device from coming in, at once. Revoking it again
// changes nothing; a device that is not there is an ErrNotFound.
func (tx *Tx) RevokeDevice(id string) error {
	return tx.revoke("devices", "device", id)
}

// RevokeDevicesElsewhere revokes every device that may come in and paired
// at another address than host, the remote address now, or at one not kept,
// and returns their IDs: there every device pairs again.
func (tx *Tx) RevokeDevicesElsewhere(host string) ([]string, error) {
	return tx.revokeDevices("revoking the devices of other addresses", "host IS NOT ?", host)
}

// RevokeUnseenDevices revokes every device that may come in and went unseen
// for DeviceUnseenLimit before now, and returns their IDs. It deletes none,
// so the list of devices tells of them.
func (tx *Tx) RevokeUnseenDevices(now time.Time) ([]string, error) {
	return tx.revokeDevices("revoking the devices unseen for long", "coalesce(last_seen, created) <= ?", timeText(now.Add(-DeviceUnseenLimit)))
}

// revokeDevices revokes the devices that may come in and match where, an SQL
// condition on arg, and returns their IDs; doing says what for, in errors.
func (tx *Tx) revokeDevices(doing, where string, arg any) ([]string, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, "UPDATE devices SET revoked = ? WHERE revoked IS NULL AND "+where+" RETURNING id", Now(), arg)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", doing, err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("%s: %w", doing, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", doing, err)
	}
	return ids, nil
}

// DeviceSeen records that a device came in now from address ip.
func (s *Store) DeviceSeen(ctx context.Context, id, ip string) error {
	err := s.Write(ctx, func(tx *Tx) error {
		return tx.exec("UPDATE devices SET last_seen = ?, last_ip = ? WHERE id = ?", Now(), orNull(ip), id)
	})
	if err != nil {
		return fmt.Errorf("noting device %s: %w", id, err)
	}
	return nil
}

// TokenUsed records that a token was used now.
func (s *Store) TokenUsed(ctx context.Context, token string) error {
	err := s.Write(ctx, func(tx *Tx) error {
		return tx.exec("UPDATE tokens SET last_used = ? WHERE token_hash = ?", Now(), secretHash(token))
	})
	if err != nil {
		return fmt.Errorf("noting a token's use: %w", err)
	}
	return nil
}
