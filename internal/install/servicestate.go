package install

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/svc"
)

// ServiceState is how the service is that install set up for the server of
// cfg (ServiceSummary), as its manager says it, such as "active"; "" when
// there is none, or its manager cannot be asked from here. A service that
// does not run the server is an error: its file, its program or its task is
// gone, its manager does not know it, it is stopped (svc.ErrStopped), or it
// fails (svc.ErrFailing), with where its log is, or another Spiffa's has its
// name there (svc.Another).
func ServiceState(ctx context.Context, cfg config.Config) (string, error) {
	in, err := open(ctx, Env{Server: cfg})
	if err != nil {
		return "", err
	}
	items := slices.Clone(in.rec.Items)
	for _, it := range in.theirs {
		items = append(items, it.Item)
	}
	for _, it := range items {
		service := in.service(it)
		switch {
		case it.Kind == kindTask && it.Path == nativeTaskName:
			if err := gone("program", it.Program); err != nil {
				return "", err
			}
			return nativeTaskState(ctx, cfg)
		case it.Kind == kindUnit && service.Name == serverUnit, it.Kind == kindLaunchd && service.Name == launchdLabel:
		default:
			continue
		}
		if err := cmp.Or(gone("file", service.File), gone("program", service.Program)); err != nil {
			return "", err
		}
		if service.Was != "" {
			return "", fmt.Errorf("it is still the one of %s, which is not there: run spiffa install", service.Was)
		}
		if service.Kind.Session(ctx) != nil {
			return "", nil
		}
		state, err := service.State(ctx)
		if errors.Is(err, svc.ErrFailing) {
			err = fmt.Errorf("%w; %s says why", err, service.Logs(cfg.Home))
		}
		return state, err
	}
	return "", nil
}

// gone is the error of a service whose file or program, as what names it, is
// not at path; nil for one that an older install did not record.
func gone(what, path string) error {
	if path == "" {
		return nil
	}
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("its %s %s is gone", what, path)
	}
	return err
}

// nativeTaskState is ServiceState of the task that starts Spiffa on Windows
// itself.
func nativeTaskState(ctx context.Context, cfg config.Config) (string, error) {
	env, err := FromOS(cfg, io.Discard)
	if err != nil {
		return "", err
	}
	in, err := open(ctx, env)
	if err != nil {
		return "", err
	}
	there, err := in.taskExists(nativeTaskName)
	if err == nil && !there {
		err = errors.New("Task Scheduler has no such task")
	}
	return "", err
}
