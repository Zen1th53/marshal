package cloud

import (
	"context"
	"regexp"
	"strings"
)

// clientSemanticVersion is a version the Cloud records as it is.
var clientSemanticVersion = regexp.MustCompile(`^\d+\.\d+\.\d+(?:[-+][A-Za-z0-9.-]{1,32})?$`)

// ClientVersion is the MARSHAL version as the Cloud records it: a bare
// semantic version, without the release tag's leading "v". Development builds
// use a fixed semantic version rather than arbitrary VCS/build text.
func ClientVersion(version string) string {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if !clientSemanticVersion.MatchString(version) {
		return "0.0.0-dev"
	}
	return version
}

// SetTelemetry is `marshal telemetry enable|disable` for the machine state in
// dir: the choice is saved first. A change to disabled tells the Cloud that
// registered this identity with one bounded opt-out event when the endpoint is
// enabled; an identity that was never registered sends nothing. An opt-out the
// Cloud did not receive stays pending and is retried at later starts; enable
// makes one more attempt before it replaces the identity and, when that also
// fails, keeps the old identity's opt-out pending (State.PendingOptOuts) so
// later starts still deliver it. version is the build's own version; it is
// normalized by ClientVersion.
func SetTelemetry(ctx context.Context, dir string, enabled bool, version string) (State, bool, error) {
	cfg := LoadConfig()
	if enabled {
		SendPendingOptOut(ctx, cfg, dir, ClientVersion(version), telemetryTimeout)
	}
	st, changed, err := NewStore(dir).SetTelemetryEnabled(ctx, enabled)
	if err != nil {
		return st, changed, err
	}
	if st.TelemetryDisabled && st.TelemetryOptOutPending {
		SendPendingOptOut(ctx, cfg, dir, ClientVersion(version), telemetryTimeout)
		if latest, err := NewStore(dir).Load(); err == nil {
			st = latest
		}
	}
	return st, changed, nil
}
