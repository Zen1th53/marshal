package cloud

import (
	"os"
	"strings"
)

// EnvEndpoint overrides the default Community Cloud endpoint.
const EnvEndpoint = "MARSHAL_CLOUD_ENDPOINT"

// DefaultEndpoint is the Community Cloud endpoint.
const DefaultEndpoint = "https://marshal.blackhat.uz"

// Config is the resolved client configuration.
type Config struct {
	// Endpoint is the Cloud endpoint. Empty disables the client entirely.
	Endpoint string
	// DevelopmentBuild means the production endpoint was resolved but dropped
	// because this binary is not a published release (or is a test binary).
	DevelopmentBuild bool
}

// LoadConfig resolves configuration from the environment.
//
// Only a release binary talks to the production Community Cloud. A
// development build (or a test binary) that would resolve to it is switched
// off instead, so it never registers, heartbeats or is counted as an
// installation. Pointing MARSHAL_CLOUD_ENDPOINT at another server still works.
func LoadConfig() Config {
	endpoint := resolveEndpoint(os.Getenv(EnvEndpoint))
	if endpoint != "" && IsProductionEndpoint(endpoint) && !productionAllowed() {
		return Config{DevelopmentBuild: true}
	}
	return Config{Endpoint: endpoint}
}

// An unset endpoint uses the Community Cloud. An explicit off value disables it.
func resolveEndpoint(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return DefaultEndpoint
	}
	switch strings.ToLower(value) {
	case "off", "none", "disabled", "0", "false":
		return ""
	}
	return value
}

// Enabled reports whether a Cloud endpoint is configured.
func (c Config) Enabled() bool { return c.Endpoint != "" }
