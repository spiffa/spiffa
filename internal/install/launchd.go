package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/svc"
)

// The labels of the launchd agents that run the server and the quick tunnel,
// each with .plist the name of its file.
const (
	launchdLabel       = config.AppID + ".server"
	launchdTunnelLabel = config.AppID + ".tunnel"
)

// launchdLabels are the agents' labels by their job.
var launchdLabels = map[string]string{serverJobName: launchdLabel, tunnelJobName: launchdTunnelLabel}

// throttleSec is how long after its last start launchd starts an agent
// again at the earliest, whatever its job asks: launchd's own least.
const throttleSec = 10

// launchd runs the jobs as agents of this user's log-in session on macOS.
type launchd struct{ in *installer }

func (launchd) name() string { return string(svc.Launchd) }

func (m launchd) check(jobs []job) error {
	for _, j := range jobs {
		if _, err := m.plist(j); err != nil {
			return err
		}
	}
	return nil
}

// plist is the agent's item of j, its property list, as install writes and
// records it.
func (m launchd) plist(j job) (Item, error) {
	label, ok := launchdLabels[j.name]
	if !ok {
		return Item{}, fmt.Errorf("there is no launchd agent for the job %s", j.name)
	}
	logFile := filepath.Join(m.in.env.Server.Home, "server.log")
	if j.name == tunnelJobName {
		logFile = TunnelLog(m.in.env.Server.Home)
	}
	text, err := plistText(label, j, logFile)
	item := Item{Kind: kindLaunchd, Path: filepath.Join(m.in.env.LaunchAgents, label+".plist"), Content: text}
	if j.name == serverJobName {
		item.Program = j.program
	}
	return item, err
}

// install writes the jobs' agents and loads them, which starts them, now
// and at every log in. One that runs something older (Item.Restart), whose
// program was replaced or whose property list changed, is loaded anew, and
// so is one whose file was not there, as launchd may have an agent of its
// label still. One that is as it was and loaded runs on.
func (m launchd) install(jobs []job) error {
	in := m.in
	// launchd writes the agents' output there, and makes no folder for it
	if err := os.MkdirAll(in.env.Server.Home, 0o700); err != nil {
		return err
	}
	for _, j := range jobs {
		item, err := m.plist(j)
		if err != nil {
			return err
		}
		earlier, recorded := in.earlier(item)
		_, missing := os.Lstat(item.Path)
		item.Restart = missing != nil || recorded && (earlier.Restart || earlier.Content != item.Content)
		was := in.service(item).Was
		if _, err := in.file(item); err != nil {
			return err
		}
		agent := in.service(item)
		switch {
		case item.Restart:
			err = in.stopping("launchd", func() error { return agent.Reload(in.ctx) })
		case !agent.Loaded(in.ctx):
			err = agent.Load(in.ctx)
		}
		if err != nil {
			return fmt.Errorf("launchd: %w", err)
		}
		if err := in.restarted(item); err != nil {
			return err
		}
		in.tookAlong(launchdLabel, was)
	}
	if len(jobs) > 1 {
		in.say("The server and the quick tunnel run as the LaunchAgents %s and %s, from now on and at every log in.", launchdLabel, launchdTunnelLabel)
	} else {
		in.say("The server runs as the LaunchAgent %s, from now on and at every log in.", launchdLabel)
	}
	return nil
}

// removeAgent unloads an agent, which stops what it runs, unless launchd runs
// another Spiffa's under its label, and removes its file while it is as
// spiffa wrote it.
func (in *installer) removeAgent(it Item) error {
	if err := in.stopAgent(it); err != nil {
		return err
	}
	return in.removeService(it)
}

// stopAgent unloads an agent, unless launchd runs another Spiffa's under its
// label.
func (in *installer) stopAgent(it Item) error {
	err := in.stopping("launchd", func() error { return in.service(it).Stop(in.ctx) })
	if another, ok := errors.AsType[svc.Another](err); ok {
		in.say("Left launchd as it is: %v.", another)
	} else if err != nil {
		return fmt.Errorf("launchd: %w", err)
	}
	return nil
}

// plistText is the property list of the launchd agent label, which runs j
// from the log in on, starts it again when it ends, or only when it ends
// with an error for a job that has an end of its own (job.exitNoRestart),
// and appends its output to logFile. A value that XML cannot hold, such as a
// control character, is refused.
func plistText(label string, j job, logFile string) (string, error) {
	var b strings.Builder
	var bad error
	str := func(s string) string {
		if bad == nil && (!utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool {
			return r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xfffe || r == 0xffff
		})) {
			bad = fmt.Errorf("a launchd agent cannot hold %q: it has a control character or is not UTF-8", s)
		}
		return "<string>" + xmlText(s) + "</string>\n"
	}
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	` + str(label) + `	<key>ProgramArguments</key>
	<array>
`)
	program, args := j.command()
	for _, arg := range append([]string{program}, args...) {
		b.WriteString("\t\t" + str(arg))
	}
	b.WriteString("\t</array>\n")
	if len(j.env) > 0 {
		b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
		for _, v := range j.env {
			b.WriteString("\t\t<key>" + xmlText(v.name) + "</key>\n\t\t" + str(v.value))
		}
		b.WriteString("\t</dict>\n")
	}
	if j.stopSec != 0 {
		fmt.Fprintf(&b, "\t<key>ExitTimeOut</key>\n\t<integer>%d</integer>\n", j.stopSec)
	}
	keepAlive := "<true/>"
	if j.exitNoRestart != 0 {
		keepAlive = "<dict>\n\t\t<key>SuccessfulExit</key>\n\t\t<false/>\n\t</dict>"
	}
	fmt.Fprintf(&b, `	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	%s
	<key>ThrottleInterval</key>
	<integer>%d</integer>
	<key>StandardOutPath</key>
	%s	<key>StandardErrorPath</key>
	%s</dict>
</plist>
`, keepAlive, throttleSec, str(logFile), str(logFile))
	return b.String(), bad
}
