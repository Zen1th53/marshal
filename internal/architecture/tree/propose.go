package tree

import "github.com/Zen1th53/marshal/internal/architecture/tree/proposal"

// Proposal is the one way that fits a project after a study.
type Proposal = proposal.Proposal

// Link is one break between two folders at one place.
type Link = proposal.Link

// Starting is the choice that gives a project its root card.
const Starting = proposal.Start

// Growing leaves old folders without cards in place.
const Growing = proposal.Grow

// Divides finds the folder below which the code of a project divides.
func Divides(sources []string) string { return proposal.Root(sources) }

// Propose makes the proposal from what a study found below root.
func Propose(root string, sources []string, breaks []Link, links, unknown int, held bool) Proposal {
	return proposal.Build(root, sources, breaks, links, unknown, held)
}
