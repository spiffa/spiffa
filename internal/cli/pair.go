package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/config"
)

// pair prints a one-time link that pairs a device for remote access, and
// its QR code for the device's camera. Only the owner
// pairs devices: a pairing link is full access from the internet, which an
// agent misled by something it read could pass on. With remote access off it
// asks in the owner's terminal whether to turn it on first.
func (c *command) pair(ctx context.Context) error {
	if c.agent != "" {
		return errors.New("pairing links are made by the owner only: run spiffa pair in your own terminal")
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	if c.terminal {
		a, err := c.remoteAccess(ctx, http.MethodGet, "")
		if err != nil {
			return err
		}
		if a.Mode == string(config.RemoteOff) && a.Fixed == "" {
			if !c.agree("Remote access is off. "+means(a), "Turn it on?") {
				return nil
			}
			if err := c.turnOn(ctx); err != nil {
				return err
			}
		}
	}
	var p api.Pairing
	err := c.client.Do(ctx, http.MethodPost, "/api/pairing", nil, &p)
	if he, ok := errors.AsType[*client.HTTPError](err); ok && he.Status == http.StatusConflict {
		return errors.New(c.withTunnelHint(he.Message))
	}
	if err != nil {
		return err
	}
	qr, err := qrcode.New(p.URL, qrcode.Medium)
	if err != nil {
		return fmt.Errorf("making the QR code: %w", err)
	}
	until := p.Expires
	if t, err := time.Parse(time.RFC3339, p.Expires); err == nil {
		until = t.Local().Format("15:04")
	}
	// the light modules as blocks: on a dark terminal the code is dark on light
	c.println(p.URL, "", strings.TrimRight(qr.ToSmallString(false), "\n"), "",
		"Open the link on a device of yours by "+until+"; it works once.")
	return nil
}
