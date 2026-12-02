//go:build e2e && applecontainer

// applecontainer e2e. Provisions k3s as a container on Apple's
// container tool, checks the platform, node access and image load,
// stops and starts the cluster with a PVC's file across it, and tears
// down. Needs macOS 26 with the container services running and
// KUBECONFIG; test.sh sets the tag only when `container system status`
// succeeds.
package e2e

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/Yolean/y-cluster/pkg/applecontainerexec"
	"github.com/Yolean/y-cluster/pkg/provision/applecontainer"
	"github.com/Yolean/y-cluster/pkg/provision/certmanager"
	"github.com/Yolean/y-cluster/pkg/provision/config"
	"github.com/Yolean/y-cluster/pkg/provision/docker"
)

// requireApplecontainer fails, rather than skips, a run that set the
// tag on a host that cannot run it, for the reason requireDocker
// gives.
func requireApplecontainer(t *testing.T) string {
	t.Helper()
	if err := applecontainer.CheckPrerequisites(); err != nil {
		t.Fatalf("the applecontainer build tag is set but: %v", err)
	}
	kcfgPath := os.Getenv("KUBECONFIG")
	if kcfgPath == "" {
		t.Fatal("the applecontainer build tag is set but KUBECONFIG is not; point it at a throwaway file")
	}
	return kcfgPath
}

func kubectlE2E(ctx context.Context, ctxName string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "kubectl", append([]string{"--context=" + ctxName}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func waitNodeReady(t *testing.T, ctx context.Context, ctxName string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		out, err := kubectlE2E(ctx, ctxName, "get", "nodes", "-o", `jsonpath={.items[0].status.conditions[?(@.type=="Ready")].status}`)
		if err == nil && out == "True" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("node not Ready within %s: %s (%v)", timeout, out, err)
		}
		time.Sleep(2 * time.Second)
	}
}

const pvcManifest = `apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: e2e-survives
spec:
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 10Mi
---
apiVersion: v1
kind: Pod
metadata:
  name: e2e-survives-writer
spec:
  restartPolicy: Never
  containers:
  - name: w
    image: busybox:1.37
    command: [sh, -c, "echo survived > /data/marker"]
    volumeMounts:
    - name: d
      mountPath: /data
  volumes:
  - name: d
    persistentVolumeClaim:
      claimName: e2e-survives
`

func TestApplecontainer_ProvisionStopStartTeardown(t *testing.T) {
	requireApplecontainer(t)
	logger, _ := zap.NewDevelopment()

	cfg := &config.ApplecontainerConfig{}
	cfg.Name = "y-cluster-e2e-ac"
	cfg.Context = "y-cluster-e2e-ac"
	cfg.Memory = "4096"
	cfg.PortForwards = []config.PortForward{{Host: "36643", Guest: "6443"}}
	cfg.Registries = config.Registries{
		Configs: map[string]config.RegistryConfig{
			"y-cluster-e2e-mirror.invalid": {Auth: &config.RegistryAuth{Username: "oauth2accesstoken", Password: `lit'eral$-"token`}},
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}

	pctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	started := time.Now()
	cluster, err := applecontainer.Provision(pctx, *cfg, logger)
	if err != nil {
		t.Fatalf("provision after %s: %v", time.Since(started).Round(time.Second), err)
	}
	t.Logf("provisioned %s in %s", cfg.Name, time.Since(started).Round(time.Second))
	t.Cleanup(func() { _ = cluster.Teardown(false) })

	ctx, cancelCtx := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancelCtx()

	out, err := cluster.NodeExec(ctx, "cat /etc/rancher/k3s/registries.yaml", nil)
	if err != nil || !strings.Contains(string(out), `lit'eral$-"token`) {
		t.Fatalf("registries.yaml: %s (%v)", out, err)
	}

	// As on docker: an idle stdin must not hold NodeExec, nor a
	// command its expired context.
	neverEnds, neverEndsW := io.Pipe()
	t.Cleanup(func() { _ = neverEndsW.Close() })
	done := make(chan error, 1)
	go func() { _, err := cluster.NodeExec(ctx, "true", neverEnds); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("NodeExec of `true` with an idle stdin: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Error("NodeExec blocked on the caller's stdin after the process exited")
	}
	shortCtx, cancelShort := context.WithTimeout(ctx, 2*time.Second)
	t0 := time.Now()
	_, err = cluster.NodeExec(shortCtx, "sleep 120", nil)
	cancelShort()
	if err == nil || time.Since(t0) > 20*time.Second {
		t.Errorf("NodeExec under a 2s context: %v after %s", err, time.Since(t0).Round(time.Second))
	}

	waitNodeReady(t, ctx, cfg.Context, 2*time.Minute)
	if ip, err := kubectlE2E(ctx, cfg.Context, "get", "nodes", "-o", `jsonpath={.items[0].status.addresses[?(@.type=="InternalIP")].address}`); err != nil || ip != applecontainer.NodeIP {
		t.Errorf("node InternalIP %q (%v), want %s", ip, err, applecontainer.NodeIP)
	}
	if ready, err := kubectlE2E(ctx, cfg.Context, "get", "clusterissuer", certmanager.CAIssuer,
		"-o", `jsonpath={.status.conditions[?(@.type=="Ready")].status}`); err != nil || ready != "True" {
		t.Fatalf("ClusterIssuer %s Ready: %q (%v)", certmanager.CAIssuer, ready, err)
	}

	assertClusterFeatures(t, cfg.Context, "applecontainer")

	manifest := t.TempDir() + "/pvc.yaml"
	if err := os.WriteFile(manifest, []byte(pvcManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := kubectlE2E(ctx, cfg.Context, "apply", "-f", manifest); err != nil {
		t.Fatalf("apply pvc: %s: %v", out, err)
	}
	if out, err := kubectlE2E(ctx, cfg.Context, "wait", "pod/e2e-survives-writer",
		"--for=jsonpath={.status.phase}=Succeeded", "--timeout=3m"); err != nil {
		t.Fatalf("writer pod: %s: %v", out, err)
	}
	marker := "cat /data/yolean/default_e2e-survives/marker"

	bin := buildBinary(t)
	runYCluster(t, bin, "stop", "--context="+cfg.Context)
	if state, err := applecontainerexec.State(ctx, cfg.Name); err != nil || state != "stopped" {
		t.Fatalf("after stop: state %q (%v)", state, err)
	}
	started = time.Now()
	runYCluster(t, bin, "start", "--context="+cfg.Context)
	t.Logf("start returned in %s", time.Since(started).Round(time.Millisecond))
	waitNodeReady(t, ctx, cfg.Context, 2*time.Minute)
	t.Logf("node Ready %s after start", time.Since(started).Round(time.Millisecond))
	if out, err := cluster.NodeExec(ctx, marker, nil); err != nil || strings.TrimSpace(string(out)) != "survived" {
		t.Fatalf("PVC file after stop and start: %q (%v)", out, err)
	}

	if err := cluster.Teardown(false); err != nil {
		t.Fatal(err)
	}
	if exists, err := applecontainerexec.Exists(ctx, cfg.Name); err != nil || exists {
		t.Fatalf("container after teardown: exists=%v (%v)", exists, err)
	}
	vols, err := applecontainerexec.Run(ctx, nil, "volume", "list", "--quiet")
	if err != nil {
		t.Fatal(err)
	}
	for purpose := range docker.VolumeTargets {
		if name := docker.VolumeName(cfg.Name, purpose); strings.Contains(string(vols), name) {
			t.Errorf("volume %s left after teardown", name)
		}
	}
}
