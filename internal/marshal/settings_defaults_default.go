//go:build governed

package marshal

func buildDefaultSettings() Settings {
	return Settings{AcceptanceMode: AcceptMarshalThenUser, ReworkLimit: 2, Control: ControlFree, ReviewPolicy: DefaultReviewPolicy()}
}
