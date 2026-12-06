package projectcontext

import "sort"

// Scope is how far a task's selected parts reach into a contract.
type Scope struct {
	// Own are the selected active parts with every part inside them.
	Own []string
	// Containers are the parts that contain an own part; their declared
	// dependencies apply to the parts inside them.
	Containers []string
	// Dependencies are the parts an own part or a container may use.
	Dependencies []string
	// Consumers are the parts that declare a dependency on an own part.
	Consumers []string
	// Others are the remaining active parts.
	Others []string
}

// Reached reports whether id is own, a container or a dependency: the parts
// a scoped view carries in full.
func (s Scope) Reached(id string) bool {
	for _, set := range [][]string{s.Own, s.Containers, s.Dependencies} {
		for _, x := range set {
			if x == id {
				return true
			}
		}
	}
	return false
}

// ScopeOf is the reach of the selected part IDs in c. Removed parts and
// unknown IDs are ignored.
func ScopeOf(c Contract, selected []string) Scope {
	byID := map[string]Component{}
	for _, v := range c.Components {
		if !v.Removed {
			byID[v.ID] = v
		}
	}
	contains := func(container, id string) bool {
		seen := map[string]bool{}
		for x := id; x != "" && !seen[x]; x = byID[x].Parent {
			if x == container {
				return true
			}
			seen[x] = true
		}
		return false
	}
	own, containers, deps, consumers := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, id := range selected {
		if _, ok := byID[id]; !ok {
			continue
		}
		for other := range byID {
			if contains(id, other) {
				own[other] = true
			}
		}
	}
	for id := range own {
		seen := map[string]bool{}
		for x := byID[id].Parent; x != "" && !seen[x]; x = byID[x].Parent {
			seen[x] = true
			if !own[x] {
				containers[x] = true
			}
		}
	}
	for id, v := range byID {
		if own[id] || containers[id] {
			for _, d := range v.Dependencies {
				if _, ok := byID[d]; ok && !own[d] && !containers[d] {
					deps[d] = true
				}
			}
		}
	}
	for id, v := range byID {
		if own[id] {
			continue
		}
		for _, d := range v.Dependencies {
			for target := range own {
				if contains(d, target) {
					consumers[id] = true
				}
			}
		}
	}
	s := Scope{Own: keys(own), Containers: keys(containers), Dependencies: keys(deps), Consumers: keys(consumers)}
	for id := range byID {
		if !own[id] && !containers[id] && !deps[id] {
			s.Others = append(s.Others, id)
		}
	}
	sort.Strings(s.Others)
	return s
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ComponentRef names a part outside a scoped view.
type ComponentRef struct {
	ID     string `json:"id"`
	Parent string `json:"parent,omitempty"`
}
