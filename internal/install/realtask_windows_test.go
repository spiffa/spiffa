package install

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/hostos"
)

// Windows' own Task Scheduler takes the task as install defines it, for this
// Windows user alone, lists it, runs it and deletes it. The task is the
// test's, by a name that says so, and it only writes a file in the test's
// folder, with no window; it is gone when the test ends.
func TestWindowsTakesTheTask(t *testing.T) {
	root := t.TempDir()
	system32, err := hostos.System32()
	if err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	in, err := open(t.Context(), Env{OS: "windows", System32: system32, Server: config.Config{Home: filepath.Join(root, "home")}, Out: &said})
	if err != nil {
		t.Fatal(err)
	}
	ran := filepath.Join(root, "ran Ö.txt")
	made := task{name: fmt.Sprintf("Spiffa test %d", os.Getpid()), description: "A test of Spiffa's makes and removes this.",
		program: filepath.Join(system32, "conhost.exe"), args: `--headless cmd.exe /c echo ran> "` + ran + `"`, file: "spiffa-test-task.xml"}
	t.Cleanup(func() {
		last, err := open(context.Background(), in.env)
		if err == nil {
			err = last.removeTask(Item{Kind: kindTask, Path: made.name})
		}
		if err != nil {
			t.Errorf("removing the test's task %q: %v", made.name, err)
		}
	})
	if there, err := in.taskExists(made.name); err != nil || there {
		t.Fatalf("before the test the task is there %t, %v", there, err)
	}
	if err := in.makeTask(made); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(said.String(), "did not make the task") {
		t.Errorf("Windows refused the task for this user alone:\n%s", &said)
	}
	// whose a task is, is told by what it runs
	if runs := in.taskRuns(made.name); !sameCommand(runs, made.command()) || sameCommand(runs, made.program+" --headless cmd.exe") {
		t.Errorf("Windows says that the task runs %q, want %q", runs, made.command())
	}
	if runs := in.taskRuns(made.name + " of nobody"); runs != "" {
		t.Errorf("a task that is not there runs %q", runs)
	}
	other := made
	other.args = "--headless cmd.exe /c echo another"
	stranger := *in // another home, whose install.json lists no task
	stranger.rec = record{}
	if runs, anothers := stranger.anothersTask(other); !anothers {
		t.Errorf("a task that runs %q is not told as another's", runs)
	}
	if runs, anothers := in.anothersTask(other); anothers {
		t.Errorf("a task that runs %q, as recorded, is told as another's", runs)
	}
	if err := in.removeTask(Item{Kind: kindTask, Path: made.name, Content: other.command()}); err != nil || !strings.Contains(said.String(), "Kept the Windows task") {
		t.Errorf("removing a task that another took: %v\n%s", err, &said)
	}
	if _, err := in.run(in.schtasks(), "/Run", "/TN", made.name); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if data, err := os.ReadFile(ran); err == nil && strings.TrimSpace(string(data)) == "ran" {
			break
		} else if time.Now().After(until) {
			t.Fatalf("the task has not run: %q, %v", data, err)
		}
	}
	if err := in.removeTask(Item{Kind: kindTask, Path: made.name}); err != nil {
		t.Fatal(err)
	}
	if there, err := in.taskExists(made.name); err != nil || there {
		t.Errorf("after its removal the task is there %t, %v", there, err)
	}
}
