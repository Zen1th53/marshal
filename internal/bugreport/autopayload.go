package bugreport

import "fmt"

// AutoPayload builds the v1 automatic crash payload for rec. It copies only
// the contract's fields: the project root, the command name, the exit code
// and anything else in the record stay on this machine. The result is
// validated; an error means the record cannot be sent as it is.
func AutoPayload(rec FailureRecord) (Payload, error) {
	if !ValidReportID(rec.ID) {
		return Payload{}, fmt.Errorf("%w: report_id", ErrInvalidPayload)
	}
	stack := FilterStack(rec.Stack)
	env := rec.Env
	p := Payload{
		Schema:        PayloadSchema,
		ReportID:      rec.ID,
		Sig:           Sig(rec.Kind, rec.ErrorClass, stack),
		Kind:          rec.Kind,
		ErrorClass:    rec.ErrorClass,
		Version:       token(env.Version, 32),
		Commit:        normaliseCommit(env.Commit),
		BuildDate:     normaliseDate(env.BuildDate),
		Edition:       env.Edition,
		SchemaVersion: token(env.SchemaVersion, 16),
		OS:            normaliseOS(env.OS),
		Arch:          normaliseArch(env.Arch),
		WSL:           env.WSL,
		GoVersion:     normaliseGoVersion(env.GoVersion),
		TmuxVersion:   token(env.TmuxVersion, 16),
		TermProgram:   termProgram(env.TermProgram),
		Providers:     normaliseProviders(env.Providers),
		Stack:         stack,
		OccurredAt:    minuteUTC(rec.OccurredAt),
	}
	if p.Edition == "" {
		p.Edition = editionName
	}
	if err := p.Validate(); err != nil {
		return Payload{}, err
	}
	return p, nil
}
