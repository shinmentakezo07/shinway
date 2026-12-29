package management

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWarpBaseDataDirEnvPrecedence(t *testing.T) {
	t.Setenv("SHINWAY_WARP_DATA_DIR", "/custom/warp")
	t.Setenv("DATA_DIR", "/data")
	if got := warpBaseDataDir(); got != "/custom/warp" {
		t.Fatalf("warpBaseDataDir = %q, want /custom/warp", got)
	}

	t.Setenv("SHINWAY_WARP_DATA_DIR", "")
	if got := warpBaseDataDir(); got != "/data" {
		t.Fatalf("warpBaseDataDir with DATA_DIR = %q, want /data", got)
	}
}

func TestResolveWarpLauncherEnvAndPath(t *testing.T) {
	emptyDir := t.TempDir()
	t.Setenv("PATH", emptyDir)
	t.Setenv("SHINWAY_WARP_SIDECAR_CMD", "/custom/launcher.sh")
	if got := resolveWarpLauncher(); got != "/custom/launcher.sh" {
		t.Fatalf("launcher = %q, want /custom/launcher.sh", got)
	}

	t.Setenv("SHINWAY_WARP_SIDECAR_CMD", "")
	fakeBin := filepath.Join(emptyDir, "shinway-warp-start")
	if errWrite := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755); errWrite != nil {
		t.Fatalf("write fake launcher: %v", errWrite)
	}
	if got := resolveWarpLauncher(); got != fakeBin {
		t.Fatalf("launcher = %q, want %s", got, fakeBin)
	}
}
