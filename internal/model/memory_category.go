package model

// MemoryCategory is the owner-facing label of a durable memory. It is stored
// in ext_meta_json.category; the MemoryKind enum and schema are unchanged.
type MemoryCategory string

const (
	MemoryCategoryDecision     MemoryCategory = "decision"
	MemoryCategoryRequirement  MemoryCategory = "requirement"
	MemoryCategoryPreference   MemoryCategory = "preference"
	MemoryCategoryArchitecture MemoryCategory = "architecture"
	MemoryCategoryDone         MemoryCategory = "done"
	MemoryCategoryNote         MemoryCategory = "note"

	// MemoryExtMetaCategory is the ext_meta_json key holding the category.
	MemoryExtMetaCategory = "category"

	MemoryTitleMaxBytes = 256
	// MemoryBodyMaxBytes bounds a memory body on every write surface
	// (MCP submit, CLI remember/edit, Web edit). Raised from 4096.
	MemoryBodyMaxBytes = 16 << 10
)

// MemoryCategories is the display order used by every surface.
func MemoryCategories() []MemoryCategory {
	return []MemoryCategory{MemoryCategoryDecision, MemoryCategoryRequirement, MemoryCategoryPreference, MemoryCategoryArchitecture, MemoryCategoryDone, MemoryCategoryNote}
}

// ParseMemoryCategory accepts exactly the six lowercase names.
func ParseMemoryCategory(s string) (MemoryCategory, bool) {
	switch c := MemoryCategory(s); c {
	case MemoryCategoryDecision, MemoryCategoryRequirement, MemoryCategoryPreference,
		MemoryCategoryArchitecture, MemoryCategoryDone, MemoryCategoryNote:
		return c, true
	}
	return "", false
}

// Kind is the MemoryKind written for a new record of this category:
// decision -> MemoryKindDecision; every other category -> MemoryKindSemantic.
func (c MemoryCategory) Kind() MemoryKind {
	if c == MemoryCategoryDecision {
		return MemoryKindDecision
	}
	return MemoryKindSemantic
}

// MemoryCategoryOf returns the record's category. Order:
//  1. ext_meta category if ParseMemoryCategory accepts it;
//  2. Source.Kind == "egm" -> architecture;
//  3. Kind == MemoryKindDecision -> decision;
//  4. otherwise note.
//
// store SQL (memoryCategorySQL) must implement the same rules.
func MemoryCategoryOf(r MemoryRecordV2) MemoryCategory {
	if raw, ok := r.ExtMeta[MemoryExtMetaCategory].(string); ok {
		if c, ok := ParseMemoryCategory(raw); ok {
			return c
		}
	}
	if r.Source.Kind == "egm" {
		return MemoryCategoryArchitecture
	}
	if r.Kind == MemoryKindDecision {
		return MemoryCategoryDecision
	}
	return MemoryCategoryNote
}

// MemoryOwnerConfirmed reports durable/verified with operator or policy
// authority (same predicate as projectcontext.EligibleAcceptedRecord).
func MemoryOwnerConfirmed(r MemoryRecordV2) bool {
	return (r.Lifecycle == MemoryDurable || r.Lifecycle == MemoryVerified) &&
		(r.Authority == AuthorityOperator || r.Authority == AuthorityPolicy)
}

// MemoryAwaitingConfirmation reports durable/verified, authority agent
// project memory that is not session history and has no access restriction:
// what the owner can confirm. Task memory, private memory and ACL-restricted
// memory never await confirmation; the owner cannot confirm them.
func MemoryAwaitingConfirmation(r MemoryRecordV2) bool {
	return (r.Lifecycle == MemoryDurable || r.Lifecycle == MemoryVerified) &&
		r.Authority == AuthorityAgent && !r.IsSessionHistory() &&
		r.Scope == string(ScopeProject) && r.ScopeID == r.ProjectID && r.ACLScope == ""
}
