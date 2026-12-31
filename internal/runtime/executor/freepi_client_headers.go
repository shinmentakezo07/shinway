package executor

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"

	freepiauth "github.com/shinmentakezo07/shinway/v7/internal/auth/freepi"
)

// free-pi-cli 0.6.50 talks to /v1/chat/completions through pi-ai 1.2.0, which
// uses the OpenAI JS SDK 7.19.0 and Node's fetch. These constants mirror the
// fingerprint those layers put on every completion request.
const (
	freePiOpenAISDKVersion   = "7.19.0"
	freePiNodeRuntimeVersion = "v22.15.0"
	freePiToolErrorsHeader   = "v1:"
)

// applyFreePiClientHeaders adds the transport/fingerprint headers the official
// CLI sends on completions: the pi-ai User-Agent, OpenAI JS SDK X-Stainless
// fields, Node fetch defaults, and the always-on tool-outcomes agent header.
func applyFreePiClientHeaders(attrs map[string]string) {
	if attrs == nil {
		return
	}
	attrs["header:User-Agent"] = freePiUserAgent()
	attrs["header:Accept"] = "application/json"
	attrs["header:Accept-Language"] = "*"
	attrs["header:Sec-Fetch-Mode"] = "cors"
	attrs["header:X-Stainless-Retry-Count"] = "0"
	attrs["header:X-Stainless-Lang"] = "js"
	attrs["header:X-Stainless-Package-Version"] = freePiOpenAISDKVersion
	attrs["header:X-Stainless-OS"] = freePiStainlessOS()
	attrs["header:X-Stainless-Arch"] = freePiStainlessArch()
	attrs["header:X-Stainless-Runtime"] = "node"
	attrs["header:X-Stainless-Runtime-Version"] = freePiNodeRuntimeVersion
	attrs["header:x-freepi-tool-errors"] = freePiToolErrorsHeader
	if arm := freepiauth.ClientCostExperiment(); arm != "" {
		attrs["header:x-freepi-cost-exp"] = arm
	} else {
		delete(attrs, "header:x-freepi-cost-exp")
	}
}

// applyFreePiFetchHeaders adds the headers Node's fetch (undici) puts on the
// CLI's direct /ads/next, /ads/impression and Gravity-pixel requests.
func applyFreePiFetchHeaders(reqHeader interface {
	Set(key, value string)
}) {
	if reqHeader == nil {
		return
	}
	reqHeader.Set("Accept", "*/*")
	reqHeader.Set("Accept-Language", "*")
	reqHeader.Set("Sec-Fetch-Mode", "cors")
	reqHeader.Set("User-Agent", "node")
}

func freePiUserAgent() string {
	return "pi (" + freePiClientOS() + " " + freePiOSRelease() + "; " + freePiClientArch() + ")"
}

var freePiReleaseOnce = sync.OnceValue(resolveFreePiOSRelease)

func freePiOSRelease() string {
	return freePiReleaseOnce()
}

func resolveFreePiOSRelease() string {
	if data, errRead := os.ReadFile("/proc/sys/kernel/osrelease"); errRead == nil {
		if release := strings.TrimSpace(string(data)); release != "" {
			return release
		}
	}
	if out, errRun := exec.Command("uname", "-r").Output(); errRun == nil {
		if release := strings.TrimSpace(string(out)); release != "" {
			return release
		}
	}
	return "unknown"
}

func freePiStainlessOS() string {
	switch freePiClientOS() {
	case "darwin":
		return "MacOS"
	case "win32":
		return "Windows"
	case "freebsd":
		return "FreeBSD"
	case "openbsd":
		return "OpenBSD"
	case "linux":
		return "Linux"
	case "android":
		return "Android"
	default:
		if runtime.GOOS == "" {
			return "Unknown"
		}
		return "Other:" + strings.ToLower(freePiClientOS())
	}
}

func freePiStainlessArch() string {
	switch freePiClientArch() {
	case "x64", "arm64", "arm", "x32":
		return freePiClientArch()
	default:
		return "other:" + freePiClientArch()
	}
}
