package install

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/svc"
)

// noManager is the manager where no service runs the server: a command that
// needs the server starts it (client.Ensure). An earlier install's log-on task
// on Windows goes; units and a LaunchAgent stay, which install says.
type noManager struct {
	in *installer
	// why there is none, as install says it.
	why string
	// another is the Spiffa whose service has the name here, nil for none.
	another *svc.Another
}

func (noManager) name() string { return "" }

func (noManager) check([]job) error { return nil }

func (m noManager) install(jobs []job) error {
	if m.another != nil {
		whose := m.another.Whose()
		m.in.say("%s runs as the service here; start this one with spiffa start.", strings.ToUpper(whose[:1])+whose[1:])
		if m.in.empties(m.another.Home) {
			m.in.say("%s", m.in.emptyWords())
		}
	} else {
		m.in.say("No service runs the server (%s): Spiffa starts when a command needs it.", m.why)
	}
	for _, j := range jobs {
		if err := m.in.keepProcess(j); err != nil {
			return err
		}
	}
	var units, there []string
	for _, it := range slices.Clone(m.in.rec.Items) {
		if it.Kind == kindTask && it.Path == nativeTaskName {
			// else two would start the server at log on: the task, which shows
			// a window, and what the user wants in its place, such as the app
			if err := m.in.removeTask(it); err != nil {
				return err
			}
			if err := m.in.forget(it); err != nil {
				return err
			}
			continue
		}
		switch it.Kind {
		case kindUnit:
			units = append(units, filepath.Base(it.Path))
		case kindLaunchd:
			there = append(there, "LaunchAgent "+m.in.service(it).Name)
		case kindTask:
			there = append(there, fmt.Sprintf("Windows task %q", it.Path))
		}
	}
	if len(units) > 0 {
		there = append([]string{"systemd units " + strings.Join(units, " and ")}, there...)
	}
	if len(there) == 0 {
		return nil
	}
	as, them := "it is", "it"
	if len(units)+len(there) > 1 {
		as, them = "they are", "them"
	}
	m.in.say("Left an earlier install's %s as %s: spiffa uninstall removes %s.", strings.Join(there, " and "), as, them)
	return nil
}
