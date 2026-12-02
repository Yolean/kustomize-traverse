package config

// PublishConfig is the host side of PortForwards for providers whose
// container runtime publishes them (docker, applecontainer). Embedded
// rather than declared per provider so the key means one thing in
// both schemas.
type PublishConfig struct {
	// BindAddress is where the runtime publishes PortForwards on the
	// host. The default is loopback, as for qemu's user-mode forwards:
	// a published port is otherwise reachable from every network the
	// host is on, the k3s API included.
	BindAddress string `yaml:"bindAddress,omitempty" json:"bindAddress,omitempty" jsonschema:"description=IPv4 address the host port forwards (portForwards) listen on. Default 127.0.0.1. 0.0.0.0 exposes them on every interface of the host."`
}

// DefaultBindAddress is the host address published ports listen on
// when bindAddress is not set.
const DefaultBindAddress = "127.0.0.1"

func (p *PublishConfig) applyPublishDefaults() {
	if p.BindAddress == "" {
		p.BindAddress = DefaultBindAddress
	}
}

func (p *PublishConfig) validatePublish() error {
	if !isIPv4Literal(p.BindAddress) {
		return errInvalid("bindAddress must be an IPv4 address such as 127.0.0.1 or 0.0.0.0, got %q", p.BindAddress)
	}
	return nil
}
