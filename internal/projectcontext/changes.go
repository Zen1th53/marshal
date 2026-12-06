package projectcontext

import (
	"fmt"
	"slices"
	"sort"
)

type Change string

const (
	ChangeExisting Change = "existing"
	ChangeNew      Change = "new"
	ChangeChanged  Change = "changed"
	ChangeRemoved  Change = "removed"
)

type ComponentChange struct {
	Component
	Change Change     `json:"change"`
	Before *Component `json:"before,omitempty"`
}

// ContractConnection is the drawing's view of the connection between two
// parts, one per pair. In a legacy contract it is the typed
// Contract.Connections entry, or a bare dependency with empty Carries. In a
// compiled contract it joins what Marshal extracted for the pair with what a
// model stated for it, and says which is which: the embedded Connection is
// the model's statement when there is one (Kind runtime), else Marshal's
// import connection.
type ContractConnection struct {
	Connection
	// Origin says where a compiled contract's connection comes from; a
	// legacy contract's connection has none.
	Origin string `json:"origin,omitempty"`
	// Imports is what Marshal extracted for the pair: the imported names
	// the code uses most. Only an extracted connection has it.
	Imports string `json:"imports,omitempty"`
}

const (
	// OriginExtracted is a dependency Marshal read from the code's imports.
	OriginExtracted = "extracted"
	// OriginPlanned is a use stated as planned that the code does not have
	// yet.
	OriginPlanned = "planned"
	// OriginStated is a runtime connection a model or the owner states;
	// no import stands behind it.
	OriginStated = "stated"
)

func (c Connection) ID() string { return c.From + "--" + c.To }

type ConnectionChange struct {
	ContractConnection
	Change Change              `json:"change"`
	Before *ContractConnection `json:"before,omitempty"`
}

type Changes struct {
	BaseRevision int64              `json:"base_revision"`
	Components   []ComponentChange  `json:"components"`
	Connections  []ConnectionChange `json:"connections"`
}

// ContractConnections lists every drawn connection, one per pair of parts.
// A legacy contract draws each Contract.Connections entry, plus each
// dependency that has none, with an empty (undescribed) Carries so it stays
// visible. A compiled contract draws every dependency Marshal extracted,
// every planned dependency and every stated runtime connection.
func ContractConnections(c Contract) []ContractConnection {
	byID := map[string]ContractConnection{}
	if c.Compiled != nil {
		stated, imports := map[string]Connection{}, map[string]Connection{}
		for _, edge := range c.Connections {
			if edge.Kind == ConnectionImport {
				imports[edge.ID()] = edge
			} else {
				stated[edge.ID()] = edge
			}
		}
		draw := func(from, to, origin string) {
			edge := ContractConnection{Connection: Connection{From: from, To: to}, Origin: origin}
			if extracted, found := imports[edge.ID()]; found && origin == OriginExtracted {
				edge.Connection, edge.Imports = extracted, extracted.Carries
			}
			if said, found := stated[edge.ID()]; found {
				edge.Connection = said
			}
			byID[edge.ID()] = edge
		}
		for _, part := range c.Components {
			if part.Removed {
				continue
			}
			for _, dep := range part.Dependencies {
				draw(part.ID, dep, OriginExtracted)
			}
			for _, dep := range part.PlannedDependencies {
				if _, drawn := byID[Connection{From: part.ID, To: dep}.ID()]; !drawn {
					draw(part.ID, dep, OriginPlanned)
				}
			}
		}
		for id, edge := range stated {
			if _, drawn := byID[id]; !drawn {
				byID[id] = ContractConnection{Connection: edge, Origin: OriginStated}
			}
		}
	} else {
		for _, edge := range c.Connections {
			byID[edge.ID()] = ContractConnection{Connection: edge}
		}
		for _, part := range c.Components {
			if part.Removed {
				continue
			}
			for _, dep := range part.Dependencies {
				edge := ContractConnection{Connection: Connection{From: part.ID, To: dep}}
				if _, found := byID[edge.ID()]; !found {
					byID[edge.ID()] = edge
				}
			}
		}
	}
	result := make([]ContractConnection, 0, len(byID))
	for _, edge := range byID {
		result = append(result, edge)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID() < result[j].ID() })
	return result
}

// ContractChanges compares whole project revisions. Absent entries are kept
// in the result so the browser can draw removals against the accepted project.
// A zero accepted contract is the baseline; all its proposed parts are new.
func ContractChanges(accepted, proposed Contract) Changes {
	result := Changes{BaseRevision: accepted.Revision, Components: []ComponentChange{}, Connections: []ConnectionChange{}}
	oldParts, nextParts := map[string]Component{}, map[string]Component{}
	oldLogic, nextLogic := accepted.LifecyclesByComponent(), proposed.LifecyclesByComponent()
	for _, part := range accepted.Components {
		oldParts[part.ID] = part
	}
	for _, part := range proposed.Components {
		nextParts[part.ID] = part
		entry := ComponentChange{Component: part, Change: ChangeNew}
		if before, found := oldParts[part.ID]; found && !before.Removed {
			entry.Change = ChangeExisting
			if part.Responsibility != before.Responsibility || part.Parent != before.Parent || !samePaths(part.Paths, before.Paths) ||
				!slices.EqualFunc(oldLogic[part.ID], nextLogic[part.ID], sameLifecycle) {
				entry.Change, entry.Before = ChangeChanged, &before
			}
		}
		if part.Removed {
			entry.Change = ChangeRemoved
			if before, found := oldParts[part.ID]; found {
				entry.Before = &before
			}
		}
		result.Components = append(result.Components, entry)
	}
	for id, part := range oldParts {
		if _, found := nextParts[id]; !found && !part.Removed {
			result.Components = append(result.Components, ComponentChange{Component: part, Change: ChangeRemoved, Before: &part})
		}
	}
	oldEdges, nextEdges := map[string]ContractConnection{}, map[string]bool{}
	for _, edge := range ContractConnections(accepted) {
		oldEdges[edge.ID()] = edge
	}
	for _, edge := range ContractConnections(proposed) {
		// Connections to removed parts disappear with those parts.
		if nextParts[edge.From].Removed || nextParts[edge.To].Removed {
			continue
		}
		nextEdges[edge.ID()] = true
		entry := ConnectionChange{ContractConnection: edge, Change: ChangeNew}
		if before, found := oldEdges[edge.ID()]; found {
			entry.Change = ChangeExisting
			// Where a connection comes from is compared between two compiled
			// revisions only: adopting the compiled rules changes no
			// connection by itself.
			if before.Carries != edge.Carries || before.Protocol != edge.Protocol || before.Access != edge.Access || (before.Origin != "" && edge.Origin != "" && before.Origin != edge.Origin) {
				entry.Change, entry.Before = ChangeChanged, &before
			}
		}
		result.Connections = append(result.Connections, entry)
	}
	for id, edge := range oldEdges {
		if !nextEdges[id] {
			result.Connections = append(result.Connections, ConnectionChange{ContractConnection: edge, Change: ChangeRemoved, Before: &edge})
		}
	}
	sort.Slice(result.Components, func(i, j int) bool { return result.Components[i].ID < result.Components[j].ID })
	sort.Slice(result.Connections, func(i, j int) bool { return result.Connections[i].ID() < result.Connections[j].ID() })
	return result
}

func sameLifecycle(a, b Lifecycle) bool {
	return a.ID == b.ID && a.Source == b.Source &&
		slices.Equal(a.Steps, b.Steps) && slices.Equal(a.Transitions, b.Transitions)
}

func samePaths(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

// ValidateContractRevision prevents a goal-sized fragment replacing the project.
// A removed component must be retained with removed:true for owner review.
func ValidateContractRevision(accepted, proposed Contract) error {
	if accepted.ID != proposed.ID || proposed.Revision != accepted.Revision+1 {
		return fmt.Errorf("%w: submit the next revision of project contract %s", ErrInvalid, accepted.ID)
	}
	kept := map[string]bool{}
	for _, part := range proposed.Components {
		kept[part.ID] = true
	}
	for _, part := range accepted.Components {
		if !part.Removed && !kept[part.ID] {
			return fmt.Errorf("%w: keep accepted component %s; to remove it, include it with removed:true", ErrInvalid, part.ID)
		}
	}
	removed := map[string]bool{}
	for _, part := range proposed.Components {
		removed[part.ID] = part.Removed
	}
	for _, part := range proposed.Components {
		if !part.Removed && removed[part.Parent] {
			return fmt.Errorf("%w: component %s still belongs to removed component %s; move or remove it explicitly", ErrInvalid, part.ID, part.Parent)
		}
	}
	return nil
}
