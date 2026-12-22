// This file belongs to the mouse9527/multica fork (not present upstream).
package main

// Binary-update restarts under the daemon's own macOS LaunchAgent.
//
// The fork had this handoff first; since the v0.17.0 sync (M-1009) it is
// upstream's (MUL-10580): the plist's KeepAlive {SuccessfulExit=false} and
// launchAgentJobEnv marker, the daemonHandoffExitStatus exit, and the bootout
// before a forced stop all live in the upstream files. What stays here is how
// the marker is read:
//
//   - It is read once at start and removed from the environment. The daemon
//     parents every agent CLI, and a `multica daemon start` from an agent's
//     shell would otherwise inherit the marker, exit for a launchd that does
//     not supervise it, and stay down.
//   - launchd sets XPC_SERVICE_NAME to the job's label, so both must name this
//     profile's label.
//   - The marker earlier fork releases wrote is still accepted. launchd keeps
//     the environment of the plist it loaded until the next login, so after an
//     update the new binary can run under a job that carries only the old name,
//     and that job has the same KeepAlive. Without this it would fall back to
//     spawning a successor and leave launchd.

import "os"

// legacyLaunchAgentJobEnv is the marker plists of fork releases before the
// v0.17.0 sync carry. New plists carry launchAgentJobEnv only.
const legacyLaunchAgentJobEnv = "MULTICA_DAEMON_LAUNCH_AGENT"

// takeLaunchAgentSupervision reports whether this process was started by the
// profile's own LaunchAgent, then removes the markers from the environment.
// Call it once, early in the foreground daemon.
func takeLaunchAgentSupervision(profile string) bool {
	label := launchAgentLabel(profile)
	marked := false
	for _, name := range []string{launchAgentJobEnv, legacyLaunchAgentJobEnv} {
		marked = marked || os.Getenv(name) == label
		_ = os.Unsetenv(name)
	}
	return marked && os.Getenv("XPC_SERVICE_NAME") == label
}
