package cli

import (
	"context"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/setup"
)

// install installs this spiffa on the local machine (install.Install), then
// what thumbnails and previews need (setupInstalled): last, so that a
// download holds up nothing else. How other devices reach it, which --remote
// sets, is the owner's to say: an agent misled by something it read could open
// it to the internet.
func (c *command) install(ctx context.Context) error {
	var remote config.RemoteMode
	if mode, given := c.value("remote"); given {
		if c.agent != "" {
			return errRemoteOwners
		}
		var err error
		if remote, err = config.ParseRemoteMode("--remote", mode); err != nil {
			return err
		}
	}
	env, err := install.FromOS(c.cfg, c.stdout)
	if err != nil {
		return err
	}
	env.NotePrograms = func(ctx context.Context) bool { return setup.NotePrograms(ctx, c.cfg, c.stdout) }
	agents, _ := c.value("agents")
	err = install.Install(ctx, env, install.Options{
		NoService: c.has("no-service"),
		NoWindows: c.has("no-windows"),
		Agents:    agents,
		WSLConfig: c.has("wslconfig"),
		Remote:    remote,
		// the service of an empty Spiffa, where this home was before it was moved
		TakeService: c.has("take-service"),
	})
	if err != nil {
		return err
	}
	program := c.cfg.Layout.Exe
	// the service it may have just set up runs the server
	if service, ok := install.ServerService(c.cfg); ok {
		c.client.UseService(service)
		program = service.Program
	}
	return c.setupInstalled(ctx, program)
}

// uninstall removes what install wrote and is still as written
// (install.Uninstall).
func (c *command) uninstall(ctx context.Context) error {
	env, err := install.FromOS(c.cfg, c.stdout)
	if err != nil {
		return err
	}
	return install.Uninstall(ctx, env)
}
