package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// ExecuteNativeCodexConversation uses native storage for a scoped conversation;
// it never substitutes the governed task home for the provider's history home.
func (r *Runtime) ExecuteNativeCodexConversation(ctx context.Context, operation, target string, tail []string) (string, error) {
	if operation != "resume" && operation != "fork" {
		return "", fmt.Errorf("unsupported native conversation operation")
	}
	checkArgs := append([]string{"exec", operation, target}, tail...)
	dialect := ObserveProviderDialect(ctx, "codex")
	if err := dialect.Check(ProviderArgOperation("codex", checkArgs), false); err != nil {
		return "", err
	}
	conversation, err := r.ResolveNativeConversation(ctx, "codex", target)
	if err != nil {
		return "", err
	}
	binary, err := project.FindBinary("codex")
	if err != nil {
		return "", err
	}
	if roleTurnOverACP("codex") {
		return r.askNativeCodex(ctx, operation, conversation.SourceID, binary, tail)
	}
	args := append([]string{"exec", operation, conversation.SourceID}, tail...)
	childCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(childCtx, binary, args...)
	cmd.Dir = r.ProjectRoot()
	cmd.Env = os.Environ()
	out, err := workerlaunch.ProbeCombinedOutput(cmd)
	if err != nil {
		return "", fmt.Errorf("native codex %s failed: %w", operation, err)
	}
	result := string(out)
	// The Marshal build passes the provider's own commands through without
	// the governed build's qualification label.
	if !isExtremeBuild && dialect.Operation(ProviderArgOperation("codex", args)).Status == ProviderUnknown {
		result = "UNKNOWN — unqualified pass-through: codex " + operation + "\n" + result
	}
	return result, nil
}

// askNativeCodex puts one message to an earlier conversation over the adapter,
// in the read-only sandbox that "codex exec" has too.
func (r *Runtime) askNativeCodex(ctx context.Context, operation, session, binary string, tail []string) (string, error) {
	if operation != "resume" {
		return "", notCarried("codex exec " + operation)
	}
	if len(tail) != 1 || strings.HasPrefix(tail[0], "-") || strings.TrimSpace(tail[0]) == "" {
		return "", fmt.Errorf("%w: put one message in quotes after the conversation, without options", model.ErrInvalid)
	}
	t := roleTurn{provider: "codex", binary: binary, dir: r.ProjectRoot(), env: os.Environ(), session: session, prompt: tail[0], tell: r.tellOwner}
	about, question, err := t.question()
	if err != nil {
		return "", err
	}
	question.Prompt, question.Tries = tail[0], 1
	ctx, cancel := context.WithTimeout(ctx, nativeCodexAnswerWait)
	defer cancel()
	_, answer, err := t.send(ctx, about, question)
	return answer, err
}

// nativeCodexAnswerWait bounds the start of the adapter and one answer.
const nativeCodexAnswerWait = 5 * time.Minute
