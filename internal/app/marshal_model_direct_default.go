//go:build governed

package app

import "os"

// directRoleArgs is the command line of a call to the provider's own program,
// without what the knowledge tools add. cleanup ends what it needs.
func (m *MarshalCLI) directRoleArgs(prompt, schema, modelID, reviewDir string, outsideArgs []string) (args []string, cleanup func(), err error) {
	if m.Provider == "claude" {
		args = []string{"-p", prompt, "--output-format", "json", "--json-schema", schema, "--restricted", "--strict-mcp-config"}
		if reviewDir != "" {
			args = append(args, "--add-dir="+reviewDir, "--allowedTools", claudePagesRule(reviewDir))
		}
		if modelID != "" {
			args = append(args, "--model", modelID)
		}
		if m.ConversationID != "" {
			args = append(args, "--resume", m.ConversationID)
		}
		// A reviewer or verifier judging "copy the first line of <outside
		// file>" must be able to read that file; Claude's print mode refuses
		// reads outside its directory unless it is added.
		return append(args, outsideArgs...), func() {}, nil
	}
	file, err := os.CreateTemp("", "marshal-model-schema-*.json")
	if err != nil {
		return nil, nil, err
	}
	cleanup = func() { _ = os.Remove(file.Name()) }
	_, err = file.WriteString(schema)
	if closed := file.Close(); err == nil {
		err = closed
	}
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	var modelFlag []string
	if modelID != "" {
		modelFlag = []string{"-m", modelID}
	}
	if m.ConversationID == "" {
		args = append(append([]string{"exec"}, modelFlag...), "--json", "-s", "read-only", "--output-schema", file.Name(), "-")
	} else {
		args = append(append([]string{"exec", "resume"}, modelFlag...), "--json", "-c", `sandbox_mode="read-only"`, "--output-schema", file.Name(), m.ConversationID, "-")
	}
	return args, cleanup, nil
}
