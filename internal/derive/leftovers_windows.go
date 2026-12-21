package derive

// stopLeftovers has nothing to stop on Windows: a build command runs in a
// job object that kills all it holds when the server's handle to it closes
// (proc, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE), as it does when the server
// dies, and what the command starts joins the job. So a killed server's
// build leaves nothing running.
func (b *Builds) stopLeftovers(string) {}
