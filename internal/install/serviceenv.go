package install

import (
	"context"
	"os"
	"path/filepath"

	"github.com/spiffa/spiffa/internal/config"
)

// ServiceConfig is cfg with the tools that the server finds which this
// home's service runs (ServerService), and that server's PATH: the service's
// is its own, and it has none of this window's variables. ok is false without
// such a service, and where its manager runs another Spiffa's.
func ServiceConfig(ctx context.Context, cfg config.Config) (its config.Config, path string, ok bool) {
	service, ok := ServerService(cfg)
	if !ok || service.Ours(ctx) != nil {
		return cfg, "", false
	}
	variables, err := service.Kind.Variables(service.File)
	if err != nil {
		return cfg, "", false
	}
	its, err = cfg.As(service.Program, func(name string) string { return variables[name] })
	return its, variables["PATH"], err == nil
}

// Lasting is the path that a service is to run the program at path by, which
// this window found: path, unless it is in a folder that goes when the window
// does, as a version manager makes for each shell; then by the folder that
// one leads to, if that stays.
func Lasting(path string) string {
	return lasting(path, temporaryFolders())
}

func lasting(path string, temporary []string) string {
	if path == "" || !isTemporary(path, temporary) {
		return path
	}
	if real, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil && !isTemporary(real, temporary) {
		return filepath.Join(real, filepath.Base(path))
	}
	return path
}

// temporaryFolders are the folders whose files do not stay.
func temporaryFolders() []string { return []string{"/tmp", "/var/tmp", "/run", os.TempDir()} }
