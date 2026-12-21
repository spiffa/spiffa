package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// connect makes sure this version's server runs, and makes the client's
// requests the agent's the command runs as, when it runs as one.
func (c *command) connect(ctx context.Context) error {
	if err := c.client.Ensure(ctx); err != nil {
		return err
	}
	if c.agent == "" {
		return nil
	}
	token, err := c.agentToken(ctx, c.agent)
	if err != nil {
		return err
	}
	c.client.UseToken(token)
	return nil
}

// tokenPath is the file that keeps an agent's token.
func (c *command) tokenPath(agent string) string {
	return filepath.Join(c.cfg.Home, "agents", agent+".token")
}

// agentToken is an agent's token, read from its file. When there is none
// yet, the server, which must be running, makes one for the owner, this
// process, and the file keeps it, readable by this user only, in a folder
// only this user opens. Commands that make it at once make one: the others
// read it.
func (c *command) agentToken(ctx context.Context, agent string) (string, error) {
	if err := store.CheckAgent(agent); err != nil {
		return "", err
	}
	path := c.tokenPath(agent)
	if token, err := readToken(path); !errors.Is(err, fs.ErrNotExist) {
		return token, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("creating %s: %w", dir, err)
	}
	unlock, err := filelock.Lock(ctx, filepath.Join(dir, ".lock"))
	if err != nil {
		return "", err
	}
	defer unlock()
	if token, err := readToken(path); !errors.Is(err, fs.ErrNotExist) {
		return token, err
	}
	var made api.NewToken
	if err := c.client.Do(ctx, http.MethodPost, "/api/tokens", service.TokenInput{Agent: agent}, &made); err != nil {
		return "", err
	}
	return made.Token, keepToken(path, made.Token)
}

// readToken reads a token file.
func readToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", fmt.Errorf("%s holds no token; delete it and spiffa makes a new one", path)
	}
	return token, nil
}

// keepToken writes a token file at once, readable by this user only.
func keepToken(path, token string) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*") // mode 0600
	if err != nil {
		return fmt.Errorf("keeping the token: %w", err)
	}
	_, err = f.WriteString(token + "\n")
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return fmt.Errorf("keeping the token in %s: %w", path, err)
	}
	return nil
}

// errTokenUsage is the usage of spiffa token.
var errTokenUsage = errors.New("usage: spiffa token --headers-json --agent NAME | spiffa token list | spiffa token revoke ID")

// errTokensOwnerOnly refuses an agent that would list or revoke tokens.
var errTokensOwnerOnly = errors.New("only the owner can manage tokens")

// token prints an agent's Authorization header, which MCP clients send (their
// headersHelper), with its token made once; or lists or revokes the agents'
// tokens, which only the owner may: an agent is refused before it would get
// a token. It never prints a token otherwise.
func (c *command) token(ctx context.Context) error {
	args := c.opts.args
	manage := (len(args) == 1 && args[0] == "list") || (len(args) == 2 && args[0] == "revoke")
	switch {
	case c.has("headers-json"):
		return c.headersJSON(ctx)
	case manage && c.agent != "":
		return errTokensOwnerOnly
	case len(args) == 1 && args[0] == "list":
		if err := c.connect(ctx); err != nil {
			return err
		}
		var tokens []api.Token
		if err := c.client.Do(ctx, http.MethodGet, "/api/tokens", nil, &tokens); err != nil {
			return err
		}
		for _, t := range tokens {
			line := t.ID + "  " + t.Agent + "  made " + stamp(t.Created)
			if t.LastUsed != "" {
				line += "  last used " + stamp(t.LastUsed)
			} else {
				line += "  never used"
			}
			if t.Revoked != "" {
				line += "  revoked " + stamp(t.Revoked)
			}
			c.println(line)
		}
		return nil
	case len(args) == 2 && args[0] == "revoke":
		if err := c.connect(ctx); err != nil {
			return err
		}
		if err := c.client.Do(ctx, http.MethodDelete, "/api/tokens/"+url.PathEscape(args[1]), nil, nil); err != nil {
			return err
		}
		c.println("token " + args[1] + " revoked")
		return nil
	}
	return errTokenUsage
}

// headersJSON prints {"Authorization": "Bearer <token>"} for the agent
// --agent names, else the one the command runs as. The token is read from
// its file without a server; only a new one needs the server.
func (c *command) headersJSON(ctx context.Context) error {
	agent, ok := c.value("agent")
	if !ok {
		agent = c.agent
	}
	if agent == "" {
		return errors.New("token --headers-json needs --agent NAME")
	}
	if err := store.CheckAgent(agent); err != nil {
		return err
	}
	if _, err := os.Stat(c.tokenPath(agent)); errors.Is(err, fs.ErrNotExist) {
		if err := c.client.Ensure(ctx); err != nil {
			return err
		}
	}
	token, err := c.agentToken(ctx, agent)
	if err != nil {
		return err
	}
	data, err := json.Marshal(map[string]string{"Authorization": "Bearer " + token})
	if err != nil {
		return err
	}
	c.println(string(data))
	return nil
}
