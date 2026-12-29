//go:build windows

package management

import "os/exec"

func configureWarpSidecarProcess(cmd *exec.Cmd) {}

func terminateWarpSidecarProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

func forceKillWarpSidecarProcess(cmd *exec.Cmd) {
	terminateWarpSidecarProcess(cmd)
}
