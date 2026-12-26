package architecture

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

type StudyOffer struct {
	Study, Later   string
	Show, Deferred bool
}

// OfferStudy is for projects already known to have code and no Marshal
// tree. Only the first caller shows the invitation outside Architecture.
func (p *Project) OfferStudy() (StudyOffer, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := os.Stat(filepath.Join(p.keep, "study.json")); err == nil {
		return StudyOffer{}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return StudyOffer{}, err
	}
	offer := StudyOffer{Study: "Study this project", Later: "Not now"}
	if err := os.MkdirAll(p.keep, 0700); err != nil {
		return StudyOffer{}, err
	}
	name := filepath.Join(p.keep, "study-offer")
	file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		data, err := os.ReadFile(name)
		offer.Deferred = string(data) == offer.Later
		return offer, err
	}
	if err != nil {
		return StudyOffer{}, err
	}
	offer.Show = true
	return offer, file.Close()
}

func (p *Project) DeferStudy() error {
	return replace(filepath.Join(p.keep, "study-offer"), []byte("Not now"))
}

type TreeProposal = tree.Proposal
type TreePolicy = tree.Policy

type Study struct {
	Revision int
	Reading  TreeReading
	Sources  []string
	Proposal TreeProposal `json:"-"`
	Policy   TreePolicy
}

// StudyWith uses the normal drawing stream. After success the map is
// available through MapAt and the proposal through LastStudy.
func (p *Project) StudyWith(ctx context.Context, who Worker) <-chan Event {
	return p.stream(ctx, func(tell func(Event)) (Finished, string, error) {
		if _, err := p.LastStudy(); err == nil {
			return Finished{}, "The project study is ready.", nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return Finished{}, "", errors.New("The saved study could not be read.")
		}
		facts, note, err := p.create(ctx, "", who, tell, true)
		if err != nil {
			return Finished{}, "", errors.New("The project study could not be completed.")
		}
		return facts, note, nil
	})
}

func (p *Project) saveStudy(s Study) error {
	if err := p.keepBaseline(s.Reading); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return replace(filepath.Join(p.keep, "study.json"), data)
}

func (p *Project) LastStudy() (Study, error) {
	data, err := os.ReadFile(filepath.Join(p.keep, "study.json"))
	if err != nil {
		return Study{}, err
	}
	var s Study
	if err := json.Unmarshal(data, &s); err != nil {
		return Study{}, err
	}
	s.Proposal = tree.Recommend(s.Sources, s.Reading)
	return s, nil
}

// ChooseTree accepts only a decision from the saved proposal.
func (p *Project) ChooseTree(choice string) (TreePolicy, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.LastStudy()
	if err != nil {
		return TreePolicy{}, err
	}
	policy := s.Proposal.Policy(choice)
	if policy.Choice == "" || s.Policy.Choice != "" && s.Policy.Choice != choice {
		return TreePolicy{}, errors.New("Choose a current proposal.")
	}
	s.Policy = policy
	if err := p.saveStudy(s); err != nil {
		return TreePolicy{}, err
	}
	return policy, nil
}

// GrowBranch is for an explicit feature after adoption. Lookup sees
// current folders while the check keeps its original baseline.
func (p *Project) GrowBranch(ctx context.Context, request string, n TreeNeeds) (TreeResult, error) {
	s, err := p.LastStudy()
	if err != nil {
		return TreeResult{}, err
	}
	if !s.Policy.CheckNewBranches {
		return TreeResult{Choice: s.Policy.Choice}, nil
	}
	list, uses, unread, err := p.code(ctx, "")
	if err != nil {
		return TreeResult{}, err
	}
	before, err := p.inspectTree(ctx, list, uses, unread)
	if err != nil {
		return TreeResult{}, err
	}
	return tree.Existing(ctx, p.folder, request, before, s.Policy, n)
}
