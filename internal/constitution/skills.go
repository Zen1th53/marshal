package constitution

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// Core skills are the texts and declarations Marshal itself needs to work.
// They ship inside the binary and change only with a release, which updates
// their digest here. Nothing in this package can add, edit or disable one.
//
// This file only checks: callers hand in the bytes they hold, and the names a
// user skill declares. It reads no files.

// Names of the core skills.
const (
	CoreMarshalProtocol = "marshal-protocol"
	CoreManualProtocol  = "marshal-manual-protocol"
	CoreCapabilities    = "CAPABILITIES.yaml"
	CorePackVersion     = "PACK-VERSION.yaml"
	CoreRuntimeVersion  = "RUNTIME-VERSION.yaml"
	CoreEGMLock         = "EGM.lock.json"
)

// CoreSkill is one entry of the release manifest.
type CoreSkill struct {
	Name string
	// Digest is "sha256:" and the hex SHA-256 of the exact bytes. For
	// CoreMarshalProtocol it covers the base text; an edition that adds to
	// that text checks the result as well (see VerifyCoreProtocols).
	Digest string
	// File reports a skill embedded as a file, whose bytes the caller passes
	// to VerifyCoreFile. The others are compiled into this package.
	File bool
}

// coreSkills returns a new manifest on every call, so no caller can change it.
func coreSkills() []CoreSkill {
	return []CoreSkill{
		{Name: CoreMarshalProtocol, Digest: MarshalProtocolDigest},
		{Name: CoreManualProtocol, Digest: manualPlanningProtocolDigest},
		{Name: CoreCapabilities, File: true, Digest: "sha256:e073f267a26e4b11754c234d864aade758eb8d7fcbe93e9a2637d0603b4602bc"},
		{Name: CorePackVersion, File: true, Digest: "sha256:b45031c5051a0675214d810a95587101709ce980b61fdf6e9d425828d571ef9a"},
		{Name: CoreRuntimeVersion, File: true, Digest: "sha256:48336e3aa5587845882278cd80a58756aff07fe7f733b853271ed801b06308f3"},
		{Name: CoreEGMLock, File: true, Digest: "sha256:f4826ea340d64667929f390114ba13c5ff0ba3ece15593b393fde2e6d0ce2f88"},
	}
}

// CoreSkills returns a copy of the release manifest.
func CoreSkills() []CoreSkill { return coreSkills() }

var (
	// ErrCoreSkillUnknown reports a name that is no core skill file.
	ErrCoreSkillUnknown = errors.New("constitution: not a core skill file")
	// ErrCoreSkillChanged reports content that is not what this release ships.
	ErrCoreSkillChanged = errors.New("constitution: core skill differs from this release")
)

// VerifyCoreFile checks the bytes of one core skill file against the release
// digest. The comparison is exact: a changed line ending is a change. It
// serves both the embedded file and a copy found in a project.
func VerifyCoreFile(name string, data []byte) error {
	for _, skill := range coreSkills() {
		if !skill.File || skill.Name != name {
			continue
		}
		if marshalProtocolDigest(string(data)) != skill.Digest {
			return fmt.Errorf("%w: %s", ErrCoreSkillChanged, name)
		}
		return nil
	}
	return fmt.Errorf("%w: %.80q", ErrCoreSkillUnknown, name)
}

// earlierCoreFiles are the digests of copies that earlier releases wrote into
// a project. Add the old digest here when a release changes a core file.
var earlierCoreFiles = map[string][]string{
	CoreCapabilities: {"sha256:b3cb698c174f1e390ff4e09e2cbe62edc42abf7b828471d13168aa1cf001db2b"},
	CoreRuntimeVersion: {
		"sha256:69f6387b3fa4908887d8cd6b651a4cd4efad2b2393dffc4be031d27092d2127c",
		"sha256:b88d62e550fbe70b14585b57edb4c4213ec13901640898629543e9a6b53bff8d",
		"sha256:cb75c6602bd06e95a7902735d524863b7db9a47081856673d07e8ce0faf9c364",
		"sha256:7747969ca1841542fba6762f76707661c277f289bb6578a2f852645bc1a6e20d",
	},
}

// EarlierCoreFile reports whether data is an unchanged copy of the file as an
// earlier release wrote it. Marshal still uses its own copy; this only tells
// an old copy from one somebody edited.
func EarlierCoreFile(name string, data []byte) bool {
	return slices.Contains(earlierCoreFiles[name], marshalProtocolDigest(string(data)))
}

// VerifyCoreProtocols checks the protocols compiled into this package,
// including what the edition adds to them.
func VerifyCoreProtocols() error {
	if _, err := MarshalProtocol(); err != nil {
		return fmt.Errorf("%w: %s", err, CoreMarshalProtocol)
	}
	if _, err := ManualPlanningProtocol(); err != nil {
		return fmt.Errorf("%w: %s", err, CoreManualProtocol)
	}
	return nil
}

// UserSkillPrefix is the namespace of skills the user adds.
const UserSkillPrefix = "user:"

const maxUserSkillName = 64

// reservedSkillNames are instruction files agents load by themselves. They are
// refused as a skill's declared name; a skill kept in its own SKILL.md is fine.
var reservedSkillNames = []string{
	"SKILL.md", "AGENTS.md", "CLAUDE.md", "GEMINI.md", "instructions.md", "copilot-instructions.md",
}

// UserSkill is what a skill added by the user declares about itself. Names may
// carry UserSkillPrefix.
type UserSkill struct {
	Name     string
	Aliases  []string // other names the skill answers to
	Replaces []string // skills it replaces or overrides
	Disables []string // skills it switches off
}

// UserSkillRefusal says in one line why a user skill cannot be loaded.
type UserSkillRefusal struct {
	Code   ReasonCode
	Reason string
}

func (r *UserSkillRefusal) Error() string { return r.Reason }

func refuseUserSkill(format string, args ...any) error {
	return &UserSkillRefusal{
		Code:   ReasonAuthorityPrecedenceViolated,
		Reason: "user skill refused: " + fmt.Sprintf(format, args...),
	}
}

// CheckUserSkill decides whether a user skill may be loaded and returns its
// full name, "user:<name>". A user skill can add to Marshal, but it cannot take
// the name of a core skill, nor replace, override or disable one. Names are
// compared without case, separators and file extension. A refusal is a
// *UserSkillRefusal; the caller must then not load the skill at all.
func CheckUserSkill(skill UserSkill) (string, error) {
	name, err := userSkillName(skill.Name)
	if err != nil {
		return "", err
	}
	for _, declared := range append([]string{name}, skill.Aliases...) {
		bare, err := userSkillName(declared)
		if err != nil {
			return "", err
		}
		if owner, taken := reservedSkill(bare); taken {
			return "", refuseUserSkill("the name %q belongs to %s", bare, owner)
		}
	}
	for _, claim := range []struct {
		verb    string
		targets []string
	}{{"replace or override", skill.Replaces}, {"disable", skill.Disables}} {
		for _, target := range claim.targets {
			// A pattern or an unknown namespace could cover a core skill, so
			// a target has to be a plain name too.
			bare, err := userSkillName(target)
			if err != nil {
				return "", err
			}
			if owner, taken := reservedSkill(bare); taken {
				return "", refuseUserSkill("%q cannot %s %s", name, claim.verb, owner)
			}
		}
	}
	return UserSkillPrefix + name, nil
}

// userSkillName returns the name without its namespace. Only plain ASCII names
// are accepted, so no look-alike letter, invisible character, path or pattern
// can stand in for another name.
func userSkillName(declared string) (string, error) {
	name := strings.TrimPrefix(declared, UserSkillPrefix)
	if name == "" {
		return "", refuseUserSkill("a skill name is empty")
	}
	if len(name) > maxUserSkillName {
		return "", refuseUserSkill("a skill name is longer than %d characters", maxUserSkillName)
	}
	for _, c := range []byte(name) {
		if !asciiAlnum(c) && !strings.ContainsRune("-_. ", rune(c)) {
			return "", refuseUserSkill("the name %+q may use only the letters a to z, digits, space, dot, hyphen and underscore", name)
		}
	}
	if !asciiAlnum(name[0]) || !asciiAlnum(name[len(name)-1]) {
		return "", refuseUserSkill("the name %q must begin and end with a letter or digit", name)
	}
	return name, nil
}

func asciiAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// reservedSkill reports whether a plain name is taken and by what.
func reservedSkill(name string) (string, bool) {
	keys := []string{skillKey(name), skillStem(name)}
	for _, skill := range coreSkills() {
		if slices.Contains(keys, skillKey(skill.Name)) || slices.Contains(keys, skillStem(skill.Name)) {
			return "the core skill " + skill.Name, true
		}
	}
	for _, reserved := range reservedSkillNames {
		if skillKey(name) == skillKey(reserved) {
			return "the instruction file " + reserved, true
		}
	}
	return "", false
}

// skillKey is the form in which names are compared.
func skillKey(name string) string {
	return strings.NewReplacer("-", "", "_", "", ".", "", " ", "").Replace(strings.ToLower(name))
}

// skillStem is skillKey without a text file's extension.
func skillStem(name string) string {
	switch ext := path.Ext(name); strings.ToLower(ext) {
	case ".md", ".txt", ".json", ".yaml", ".yml":
		name = strings.TrimSuffix(name, ext)
	}
	return skillKey(name)
}
