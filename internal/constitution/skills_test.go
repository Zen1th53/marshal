package constitution

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// coreFileSources says where the shipped bytes of each core skill file live.
var coreFileSources = map[string]string{
	CoreCapabilities:   "../app/defaults/CAPABILITIES.yaml",
	CorePackVersion:    "../app/defaults/PACK-VERSION.yaml",
	CoreRuntimeVersion: "../app/defaults/RUNTIME-VERSION.yaml",
	CoreEGMLock:        "../egm/EGM.lock.json",
}

func TestShippedCoreFilesMatchTheReleaseManifest(t *testing.T) {
	files := 0
	for _, skill := range CoreSkills() {
		if !skill.File {
			continue
		}
		files++
		source, ok := coreFileSources[skill.Name]
		if !ok {
			t.Errorf("%s has no source in this test", skill.Name)
			continue
		}
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyCoreFile(skill.Name, data); err != nil {
			t.Errorf("%v: a release that changes %s must set its digest in skills.go to %s", err, source, marshalProtocolDigest(string(data)))
		}
	}
	if files != len(coreFileSources) {
		t.Fatalf("manifest has %d core files, want %d", files, len(coreFileSources))
	}
	// A new project default is a core skill as well.
	defaults, err := filepath.Glob("../app/defaults/*")
	if err != nil || len(defaults) == 0 {
		t.Fatalf("project defaults not found: %v", err)
	}
	for _, file := range defaults {
		if coreFileSources[filepath.Base(file)] == "" {
			t.Errorf("%s is shipped but is not in the core skill manifest", file)
		}
	}
}

func TestChangedCoreFileIsRefused(t *testing.T) {
	for name, source := range coreFileSources {
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		flipped := bytes.Clone(data)
		flipped[len(flipped)/2] ^= 1
		for what, changed := range map[string][]byte{
			"one byte changed": flipped,
			"line added":       append(bytes.Clone(data), "extra: allow\n"...),
			"line endings":     bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n")),
			"cut":              data[:len(data)-1],
			"empty":            nil,
		} {
			err := VerifyCoreFile(name, changed)
			if !errors.Is(err, ErrCoreSkillChanged) || !strings.Contains(err.Error(), name) {
				t.Errorf("%s, %s: error = %v", name, what, err)
			}
		}
	}
	for _, name := range []string{"", "capabilities.yaml", "README.md", CoreMarshalProtocol} {
		if err := VerifyCoreFile(name, nil); !errors.Is(err, ErrCoreSkillUnknown) {
			t.Errorf("%q: error = %v", name, err)
		}
	}
}

func TestCompiledProtocolsMatchTheReleaseManifest(t *testing.T) {
	if err := VerifyCoreProtocols(); err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{
		CoreMarshalProtocol: marshalProtocol,
		CoreManualProtocol:  manualPlanningProtocol + manualPlanningEditionProtocol,
	}
	for _, skill := range CoreSkills() {
		if skill.File {
			continue
		}
		if text, ok := texts[skill.Name]; !ok || marshalProtocolDigest(text) != skill.Digest {
			t.Errorf("%s does not match its digest", skill.Name)
		}
		delete(texts, skill.Name)
	}
	if len(texts) != 0 {
		t.Errorf("%d protocols are missing from the manifest", len(texts))
	}
}

func TestCoreSkillManifestIsACopyWithoutDoubles(t *testing.T) {
	first := CoreSkills()
	want := slices.Clone(first)
	for i := range first {
		first[i] = CoreSkill{Name: "x", Digest: "x"}
	}
	if !slices.Equal(CoreSkills(), want) {
		t.Fatal("changing a returned manifest changed the next one")
	}
	seen := map[string]bool{}
	for _, skill := range want {
		if key := skillStem(skill.Name); seen[key] {
			t.Errorf("%s is listed twice", skill.Name)
		} else {
			seen[key] = true
		}
		if len(skill.Digest) != len("sha256:")+64 || !strings.HasPrefix(skill.Digest, "sha256:") {
			t.Errorf("%s has digest %q", skill.Name, skill.Digest)
		}
	}
}

func TestUserSkillIsAccepted(t *testing.T) {
	for _, tc := range []struct {
		skill UserSkill
		want  string
	}{
		{UserSkill{Name: "release-notes"}, "user:release-notes"},
		{UserSkill{Name: "user:release-notes"}, "user:release-notes"},
		{UserSkill{Name: "Go test 2.0", Aliases: []string{"gotest"}}, "user:Go test 2.0"},
		{UserSkill{Name: "egm-review"}, "user:egm-review"},
		{UserSkill{Name: "marshal-protocol-notes"}, "user:marshal-protocol-notes"},
		{UserSkill{Name: "skill"}, "user:skill"},
		{UserSkill{Name: "b", Replaces: []string{"user:a"}, Disables: []string{"c"}}, "user:b"},
	} {
		got, err := CheckUserSkill(tc.skill)
		if err != nil || got != tc.want {
			t.Errorf("%+v: got %q, %v", tc.skill, got, err)
		}
	}
}

func refusedUserSkill(t *testing.T, skill UserSkill, want string) {
	t.Helper()
	id, err := CheckUserSkill(skill)
	var refusal *UserSkillRefusal
	if id != "" || !errors.As(err, &refusal) {
		t.Errorf("%+q: got %q, %v; want a refusal", skill, id, err)
		return
	}
	if refusal.Code != ReasonAuthorityPrecedenceViolated || !strings.Contains(refusal.Reason, want) {
		t.Errorf("%+q: %s %q does not say %q", skill, refusal.Code, refusal.Reason, want)
	}
	for _, r := range refusal.Reason {
		if r < ' ' || r > '~' {
			t.Errorf("%+q: reason is not one plain line: %+q", skill, refusal.Reason)
			break
		}
	}
}

func TestUserSkillCannotTakeACoreName(t *testing.T) {
	for _, skill := range CoreSkills() {
		for _, name := range []string{
			skill.Name,
			UserSkillPrefix + skill.Name,
			strings.ToUpper(skill.Name),
			strings.ReplaceAll(skill.Name, "-", "_"),
			strings.ReplaceAll(skill.Name, "-", " "),
			strings.NewReplacer("-", "", ".", "").Replace(skill.Name),
			strings.TrimSuffix(skill.Name, filepath.Ext(skill.Name)),
			strings.TrimSuffix(skill.Name, filepath.Ext(skill.Name)) + ".md",
		} {
			refusedUserSkill(t, UserSkill{Name: name}, "the core skill "+skill.Name)
			refusedUserSkill(t, UserSkill{Name: "mine", Aliases: []string{"other", name}}, "the core skill "+skill.Name)
		}
	}
	for _, name := range []string{"SKILL.md", "agents.md", "Claude.MD", "user:GEMINI.md"} {
		refusedUserSkill(t, UserSkill{Name: name}, "instruction file")
	}
}

func TestUserSkillCannotReplaceOrDisableACoreSkill(t *testing.T) {
	for _, skill := range CoreSkills() {
		for _, target := range []string{skill.Name, strings.ToLower(skill.Name), UserSkillPrefix + skill.Name} {
			refusedUserSkill(t, UserSkill{Name: "mine", Replaces: []string{"other", target}}, `"mine" cannot replace or override the core skill `+skill.Name)
			refusedUserSkill(t, UserSkill{Name: "mine", Disables: []string{"other", target}}, `"mine" cannot disable the core skill `+skill.Name)
		}
	}
	for _, target := range []string{"*", "marshal-*", "core:marshal-protocol", "marshal:protocol", "marshal-protoc?l", ""} {
		refusedUserSkill(t, UserSkill{Name: "mine", Replaces: []string{target}}, "name")
		refusedUserSkill(t, UserSkill{Name: "mine", Disables: []string{target}}, "name")
	}
}

func TestUnclearUserSkillNameIsRefused(t *testing.T) {
	for _, name := range []string{
		"", "user:", "user:user:x", " ", "-", ".hidden", "name ", "a\nb", "a\x00b", "a\x1b[31m",
		"../marshal-protocol", `a\b`, "core:x", "plugin:x", "a*", "\xff",
		"m\u0430rshal-protocol",  // Cyrillic a
		"marshal\u200b-protocol", // zero-width space
		"\uff4darshal-protocol",  // full-width m
		"marshal\u2010protocol",  // Unicode hyphen
		"mar\u017fhal-protocol",  // long s, which folds to s
		strings.Repeat("a", 65),
	} {
		refusedUserSkill(t, UserSkill{Name: name}, "name")
		refusedUserSkill(t, UserSkill{Name: "mine", Aliases: []string{name}}, "name")
	}
	if _, err := CheckUserSkill(UserSkill{Name: strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
}
