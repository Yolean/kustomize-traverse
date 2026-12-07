package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplecontainer_ApplyDefaults_Empty(t *testing.T) {
	c := &ApplecontainerConfig{}
	c.ApplyDefaults()
	if c.Provider != ProviderApplecontainer {
		t.Fatalf("Provider: %q", c.Provider)
	}
	if c.Name != "y-cluster" || c.Context != "local" {
		t.Fatalf("Name/Context: %q/%q", c.Name, c.Context)
	}
	if c.HostAPIPort() != "6443" {
		t.Fatalf("HostAPIPort: %q", c.HostAPIPort())
	}
	if c.Memory != "8192" || c.CPUs != "4" {
		t.Fatalf("Memory/CPUs: %q/%q", c.Memory, c.CPUs)
	}
	if c.BindAddress != DefaultBindAddress {
		t.Fatalf("BindAddress: %q, want loopback", c.BindAddress)
	}
	if c.K3s.Version == "" {
		t.Fatal("K3s.Version was not defaulted from pin file")
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("defaults should validate: %v", err)
	}
}

func TestApplecontainer_Validate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(*ApplecontainerConfig)
		wantErr string
	}{
		{"wrong provider", func(c *ApplecontainerConfig) { c.Provider = ProviderDocker }, "applecontainer"},
		{"no 6443 forward", func(c *ApplecontainerConfig) { c.PortForwards = []PortForward{{Host: "28080", Guest: "80"}} }, "6443"},
		{"hostname bind", func(c *ApplecontainerConfig) { c.BindAddress = "localhost" }, "bindAddress"},
		{"IPv6 bind", func(c *ApplecontainerConfig) { c.BindAddress = "::1" }, "bindAddress"},
		{"fractional memory", func(c *ApplecontainerConfig) { c.Memory = "4g" }, "memory"},
		{"server config", func(c *ApplecontainerConfig) { c.K3s.ServerConfig = map[string]any{"node-label": []any{"a=b"}} }, "serverConfig"},
		{"empty host port", func(c *ApplecontainerConfig) { c.PortForwards = append(c.PortForwards, PortForward{Guest: "8080"}) }, "host port"},
		{"all interfaces", func(c *ApplecontainerConfig) { c.BindAddress = "0.0.0.0" }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &ApplecontainerConfig{}
			c.ApplyDefaults()
			tc.mutate(c)
			err := c.Validate()
			if tc.wantErr == "" && err != nil {
				t.Fatalf("unexpected %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("want error naming %s, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestLoadProvision_Applecontainer(t *testing.T) {
	dir := t.TempDir()
	yaml := "provider: applecontainer\nmemory: \"4096\"\nbindAddress: 0.0.0.0\nportForwards:\n" +
		"- {host: '26443', guest: '6443'}\n- {host: '28080', guest: '80'}\n"
	if err := os.WriteFile(filepath.Join(dir, ProvisionFilename), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadProvision(dir)
	if err != nil {
		t.Fatal(err)
	}
	c, ok := got.(*ApplecontainerConfig)
	if !ok {
		t.Fatalf("type %T", got)
	}
	if c.Memory != "4096" || c.BindAddress != "0.0.0.0" || c.HostAPIPort() != "26443" || len(c.PortForwards) != 2 {
		t.Fatalf("loaded %+v", c)
	}
}
