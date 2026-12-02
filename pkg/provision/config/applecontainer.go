package config

// ApplecontainerConfig is the on-disk shape of
// `y-cluster-provision.yaml` when `provider: applecontainer`: k3s as a
// container on Apple's container tool (macOS 26), where every
// container is its own Virtualization.framework VM. Like docker it
// publishes PortForwards on the host and runs the rancher/k3s image
// resolved from K3s.Version (pkg/provision/docker.ResolveImage).
type ApplecontainerConfig struct {
	CommonConfig  `yaml:",inline" json:",inline"`
	PublishConfig `yaml:",inline" json:",inline"`

	// Dir is filled at load time. Not part of the schema.
	Dir string `yaml:"-" json:"-" jsonschema:"-"`
}

// SetDir satisfies configfile.DirAware.
func (c *ApplecontainerConfig) SetDir(dir string) { c.Dir = dir }

// ApplyDefaults satisfies configfile.Defaulter.
func (c *ApplecontainerConfig) ApplyDefaults() {
	if c.Provider == "" {
		c.Provider = ProviderApplecontainer
	}
	applyTagDefaults(c)
	c.applyCommonDefaults()
	c.applyPublishDefaults()
}

// Validate checks the discriminator and requires the guest:6443
// forward the host reaches the API server through.
func (c *ApplecontainerConfig) Validate() error {
	if err := c.validateCommon(ProviderApplecontainer); err != nil {
		return err
	}
	for i, pf := range c.PortForwards {
		// Unlike docker, `container run -p` cannot pick a free host port.
		if pf.Host == "" {
			return errInvalid("portForwards[%d] (guest %s) needs a host port; applecontainer cannot assign one", i, pf.Guest)
		}
	}
	if err := c.validatePublish(); err != nil {
		return err
	}
	return c.requireHostAPIPort()
}
