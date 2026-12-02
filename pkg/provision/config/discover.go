package config

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

// DiscoverProvider picks a default provider name from
// AllProviders by inspecting the host. Returns "" when nothing
// matches; the caller then errors out asking the user to set
// `provider:` explicitly. This is the runtime probe used when
// `y-cluster-provision.yaml` omits `provider:`.
//
// Heuristic, top to bottom:
//
//  1. multipass CLI present + daemon reachable -> multipass
//  2. macOS + container CLI + services running -> applecontainer
//  3. Linux + /dev/kvm + qemu-system-x86_64    -> qemu
//  4. docker CLI present + `docker info` OK    -> docker
//
// multipass wins ahead of the rest because:
//
//   - On macOS it was the first path to a real VM (the qemu
//     provisioner errors out without /dev/kvm), and a host that has
//     it keeps getting the provider it got before applecontainer.
//   - On Linux, multipass isn't installed by default -- the user has
//     explicitly chosen it, so honouring that choice is the least
//     surprising thing.
//
// applecontainer wins over docker on macOS: its services run only
// once the user has started them, and it keeps a VM boundary per
// cluster at a smaller host footprint than Docker Desktop's VM.
//
// qemu wins over docker on Linux because it has the full
// disk-and-appliance feature surface (cloud-init seed,
// persistent disk, snapshots) that the docker provisioner
// doesn't implement.
//
// 100 % test coverage is impractical because the inputs are
// kernel-level (/dev/kvm) and external commands (`multipass
// version`, `docker info`). The function is deliberately a flat
// sequence of probes you can read top to bottom; each probe lives
// in its own helper. Tests that need to control the outcome (e.g.
// "what does LoadProvision do when discovery returns empty?")
// override the package-level DiscoverProviderFn.
func DiscoverProvider() string { return DiscoverProviderFn() }

// DiscoverProviderFn is the implementation called by
// DiscoverProvider. Tests reassign it to control discovery
// without surgery on the kernel or the docker daemon. Restore
// to defaultDiscoverProvider when done.
var DiscoverProviderFn = defaultDiscoverProvider

// discoverOnce/discoverResult memoize defaultDiscoverProvider's
// outcome for the process lifetime. probeProvider shells out to
// `docker info` under a 2 s timeout, which can flake under load --
// one call times out while the very next one, warmed up, succeeds.
// Without memoization that makes discovery non-idempotent even
// though the host hasn't changed.
var (
	discoverOnce   sync.Once
	discoverResult string
)

func defaultDiscoverProvider() string {
	discoverOnce.Do(func() { discoverResult = probeProvider() })
	return discoverResult
}

func probeProvider() string {
	if multipassReachable() {
		return ProviderMultipass
	}
	if runtime.GOOS == "darwin" && applecontainerReachable() {
		return ProviderApplecontainer
	}
	if runtime.GOOS == "linux" && hasKVM() && hasBinary("qemu-system-x86_64") {
		return ProviderQEMU
	}
	if dockerReachable() {
		return ProviderDocker
	}
	return ""
}

// hasKVM reports whether /dev/kvm exists. KVM is what the qemu
// provisioner relies on for accelerated VMs; the cluster takes
// many minutes to bring up under tcg emulation, which is below
// our usable threshold.
func hasKVM() bool {
	_, err := os.Stat("/dev/kvm")
	return err == nil
}

// hasBinary reports whether `name` resolves on $PATH.
func hasBinary(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// dockerReachable reports whether `docker info` returns
// successfully within 2 s. The CLI presence check is cheaper
// than the daemon round-trip, so we short-circuit if the binary
// isn't even installed.
func dockerReachable() bool {
	if !hasBinary("docker") {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "docker", "info").Run() == nil
}

// multipassReachable reports whether `multipass version` returns
// successfully within 2 s. Same shape as dockerReachable -- short-
// circuit when the binary is absent so we don't pay the daemon
// round-trip on hosts where multipass isn't installed.
func multipassReachable() bool {
	if !hasBinary("multipass") {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "multipass", "version").Run() == nil
}

// applecontainerReachable reports whether Apple's container CLI is
// installed and `container system status` says its services run.
func applecontainerReachable() bool {
	if !hasBinary("container") {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "container", "system", "status").Run() == nil
}
