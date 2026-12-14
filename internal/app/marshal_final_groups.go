package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/hostgit"
)

type finalPacketKey struct{}
type finalOutsideKey struct{}
type finalPage struct {
	path   string
	digest [32]byte
}

func finalPageReference(path string, digest [32]byte) string {
	return fmt.Sprintf("Read the complete review material in %s (sha256:%x) before judging.", path, digest)
}

func (p *finalPage) write(body string) (string, error) {
	if err := os.WriteFile(p.path, []byte(body), 0400); err != nil {
		return "", err
	}
	p.digest = sha256.Sum256([]byte(body))
	return finalPageReference(p.path, p.digest), nil
}
func (p finalPage) verify() error {
	data, err := os.ReadFile(p.path)
	if err != nil {
		return err
	}
	if sha256.Sum256(data) != p.digest {
		return errors.New("final review material changed during review")
	}
	return nil
}

type finalParts struct {
	original    string
	prompts     []string
	schema, dir string
	pages       []finalPage
	packet      bool
	sessions    map[string]bool
}

func (p *finalParts) close() {
	if p.dir != "" {
		_ = os.RemoveAll(p.dir)
	}
}
func (p *finalParts) directory() error {
	if p.dir != "" {
		return nil
	}
	dir, err := os.MkdirTemp("", "final-review-")
	p.dir = dir
	return err
}
func (p *finalParts) turn(ctx context.Context, m *MarshalCLI, i int, out any) error {
	// The selected prompt already includes the measured knowledge snapshot.
	ctx = context.WithValue(ctx, finalOutsideKey{}, p.original)
	knowledge := m.ProjectContext
	m.ProjectContext = nil
	defer func() { m.ProjectContext = knowledge }()
	if i > 0 {
		m.ConversationID = ""
	}
	if p.packet {
		p.pages = append(p.pages, finalPage{path: filepath.Join(p.dir, fmt.Sprintf("packet-%020d.txt", i))})
		ctx = context.WithValue(ctx, finalPacketKey{}, &p.pages[len(p.pages)-1])
	}
	if err := m.turnWithReviewPages(ctx, p.prompts[i], p.schema, out, p.dir); err != nil {
		return err
	}
	for _, page := range p.pages {
		if err := page.verify(); err != nil {
			return err
		}
	}
	if len(p.prompts) > 1 && m.ConversationID != "" {
		if p.sessions[m.ConversationID] {
			return errors.New("final review group reused a session")
		}
		p.sessions[m.ConversationID] = true
	}
	return nil
}

func finalRunDiff(ctx context.Context, dir, base, head string) (string, error) {
	if base == "" || head == "" || dir == "" {
		return "", nil
	}
	cmd, err := hostgit.Command(ctx, dir, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--no-color", base, head, "--")
	if err != nil {
		return "", err
	}
	raw, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("final review diff: %w", err)
	}
	if !utf8.Valid(raw) {
		return "", errors.New("final review diff is not UTF-8")
	}
	return string(raw), nil
}

type finalFit func(string) (bool, error)

// Only split after the complete patch with the minimum required context
// fails. Prefer file boundaries, then lines, then UTF-8 boundaries. The
// cursor always advances by exactly the bytes included in the request.
func finalGroups(diff string, render func(int, string) string, fits finalFit) ([]string, error) {
	var prompts []string
	for start := 0; start < len(diff); {
		rest := diff[start:]
		lo, hi := 0, min(len(rest), marshalModelEnvelopeBytes)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			chunk := trimUTF8Prefix(rest, mid)
			ok, err := fits(render(start, chunk))
			if err != nil {
				return nil, err
			}
			if ok {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		chunk := trimUTF8Prefix(rest, lo)
		if len(chunk) < len(rest) {
			if pos := strings.LastIndex(chunk, "\ndiff --git "); pos >= 0 {
				chunk = chunk[:pos+1]
			} else if pos := strings.LastIndexByte(chunk, '\n'); pos >= 0 {
				chunk = chunk[:pos+1]
			}
		}
		if chunk == "" {
			return nil, errors.New("cannot include a complete character in final review")
		}
		prompt := render(start, chunk)
		ok, err := fits(prompt)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New("final review group encoding changed")
		}
		prompts = append(prompts, prompt)
		start += len(chunk)
	}
	return prompts, nil
}
