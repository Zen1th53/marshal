//go:build governed

package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The governed edition of the earlier releases had default values of its own.
// They stay what they were when such a project is opened now.
func TestGovernedProjectFromEarlierReleaseKeepsItsSavedValues(t *testing.T) {
	const settings = `{"manual_build_minutes":45,"AcceptanceMode":"marshal-then-user","ReworkLimit":2,` +
		`"Budget":{"Tokens":{"Task":0,"Plan":0},"WallTime":{"Task":0,"Plan":0},"Money":{"Task":0,"Plan":0}},"Control":"free",` +
		`"ReviewPolicy":{"finalProvider":"any","finalModel":"required","crossReview":"required","design":"on-demand","conformance":"enforce"},`
	for release, row := range map[string]string{
		"0.9.2": settings + `"ProviderLimits":{}}`,
		"1.0.7": settings + `"review_provider":"any","ProviderLimits":{}}`,
	} {
		t.Run(release, func(t *testing.T) {
			repo := runtimeRepo(t)
			layout, err := Bootstrap(t.Context(), repo.Path())
			if err != nil {
				t.Fatal(err)
			}
			makeEarlierState(t, layout.Database, row)
			r, notice := openWithNotice(t, repo.Path())
			got, err := r.store.GetMarshalSettings(t.Context(), localProjectID)
			if err != nil {
				t.Fatal(err)
			}
			if v := got.Value; got.Revision != 3 || v.AcceptanceMode != marshal.AcceptMarshalThenUser || v.ManualBuildMinutes != 45 ||
				v.WorkerStallMinutes != 0 || v.ReworkLimit != 2 || v.Control != marshal.ControlFree {
				t.Errorf("saved settings changed: %+v", got)
			}
			if notice != "" {
				t.Errorf("notice = %q", notice)
			}
		})
	}
}
