package archconform

import (
	"path"
	"regexp"
	"strings"
)

type jsVitestConfig struct {
	include, exclude []*regexp.Regexp
}

func (s *Snapshot) readJSVitestConfigs() error {
	var files []string
	counts := map[string]int{}
	for _, file := range s.files {
		ext := path.Ext(file)
		if path.Base(file) != "vitest.config"+ext {
			continue
		}
		switch ext {
		case ".ts", ".mts", ".cts", ".js", ".mjs", ".cjs":
			files = append(files, file)
			counts[path.Dir(file)]++
		}
	}
	if len(files) == 0 || s.read == nil {
		return nil
	}
	texts, err := readAll(s.read, files)
	if err != nil {
		return err
	}
	s.js.vitestByDir = make(map[string]jsVitestConfig, len(counts))
	for _, file := range files {
		dir := path.Dir(file)
		var config jsVitestConfig
		if counts[dir] == 1 && s.modes[file] == "" {
			config = jsReadVitestConfig(dir, texts[file])
		}
		s.js.vitestByDir[dir] = config
	}
	return nil
}

func (s *Snapshot) jsVitestIncludes(file, dir string) bool {
	if len(s.js.vitestByDir) == 0 {
		return false
	}
	for d := dir; ; d = path.Dir(d) {
		if config, ok := s.js.vitestByDir[d]; ok {
			for _, re := range config.exclude {
				if re.MatchString(file) {
					return false
				}
			}
			for _, re := range config.include {
				if re.MatchString(file) {
					return true
				}
			}
			return false
		}
		if d == "." || d == "/" {
			return false
		}
	}
}

var jsVitestImport = regexp.MustCompile(`\bimport\s*\{\s*defineConfig\s*\}\s*from\s*['"]`)
var jsVitestExport = regexp.MustCompile(`\bexport\s+default\s+defineConfig\s*\(\s*\{`)

// Read literal test membership from defineConfig({ test: { include: [...] } }).
// Computed roots, glob lists and object properties require evaluating the
// config, so they supply no evidence for bundler fallback.
func jsReadVitestConfig(dir, text string) jsVitestConfig {
	masked, ok := maskJS(text)
	if !ok {
		return jsVitestConfig{}
	}
	im, exp := jsVitestImport.FindStringIndex(masked), jsVitestExport.FindStringIndex(masked)
	if im == nil || exp == nil {
		return jsVitestConfig{}
	}
	spec, _, ok := jsReadString(text, im[1]-1)
	if !ok || spec != "vitest/config" {
		return jsVitestConfig{}
	}
	config, end := jsLiteralObject(text, masked, exp[1]-1)
	if next := skipSpace(masked, end); next == len(masked) || masked[next] != ')' {
		return jsVitestConfig{}
	}
	testAt, hasTest := config["test"]
	if !hasTest {
		return jsVitestConfig{}
	}
	testConfig, end := jsLiteralObject(text, masked, testAt[0])
	if testConfig == nil || skipSpace(masked, end) != testAt[1] {
		return jsVitestConfig{}
	}
	if _, projects := testConfig["projects"]; projects {
		return jsVitestConfig{}
	}
	for _, obj := range []map[string][2]int{config, testConfig} {
		if root, exists := obj["root"]; exists {
			at := root[0]
			if !jsQuote(masked[at]) {
				return jsVitestConfig{}
			}
			value, end, literal := jsReadString(text, at)
			if !literal || skipSpace(masked, end) != root[1] || (value != "." && value != "./") {
				return jsVitestConfig{}
			}
		}
	}
	include, ok := jsVitestGlobs(dir, text, masked, testConfig["include"])
	if !ok {
		return jsVitestConfig{}
	}
	var exclude []*regexp.Regexp
	if field, exists := testConfig["exclude"]; exists {
		exclude, ok = jsVitestGlobs(dir, text, masked, field)
		if !ok {
			return jsVitestConfig{}
		}
	}
	return jsVitestConfig{include, exclude}
}

// jsLiteralObject indexes the value spans of statically named properties.
// The mask preserves punctuation and hides delimiters inside literals.
func jsLiteralObject(text, masked string, start int) (map[string][2]int, int) {
	if masked[start] != '{' {
		return nil, start
	}
	properties := map[string][2]int{}
	for i := skipSpace(masked, start+1); i < len(masked); i = skipSpace(masked, i+1) {
		if masked[i] == '}' {
			return properties, i + 1
		}
		var key string
		if jsQuote(masked[i]) {
			value, end, ok := jsReadString(text, i)
			if !ok {
				return nil, i
			}
			key, i = value, end
		} else {
			end := jsWordEnd(masked, i)
			if end == i {
				return nil, i
			}
			key, i = masked[i:end], end
		}
		i = skipSpace(masked, i)
		if i == len(masked) || masked[i] != ':' {
			return nil, i
		}
		value := skipSpace(masked, i+1)
		depth := 0
		for i = value; i < len(masked); i++ {
			c := masked[i]
			if depth == 0 && (c == ',' || c == '}') {
				break
			}
			switch c {
			case '{', '[', '(':
				depth++
			case '}', ']', ')':
				depth--
			}
		}
		if i == len(masked) || i == value {
			return nil, i
		}
		properties[key] = [2]int{value, i}
		if masked[i] == '}' {
			return properties, i + 1
		}
	}
	return nil, len(masked)
}

func jsVitestGlobs(dir, text, masked string, span [2]int) ([]*regexp.Regexp, bool) {
	start, end := span[0], span[1]
	if start >= end || masked[start] != '[' {
		return nil, false
	}
	var globs []string
	for i := skipSpace(masked, start+1); i < end; i = skipSpace(masked, i+1) {
		if masked[i] == ']' {
			return jsConfigGlobs(globs, false), skipSpace(masked, i+1) == end
		}
		if !jsQuote(masked[i]) {
			return nil, false
		}
		value, next, ok := jsReadString(text, i)
		if !ok || value == "" || strings.ContainsAny(value, "!{}[]()\\") {
			return nil, false
		}
		glob := jsConfigPath(dir, value)
		if !jsWithin(dir, glob) {
			return nil, false
		}
		globs = append(globs, glob)
		i = skipSpace(masked, next)
		if i >= end || masked[i] != ',' && masked[i] != ']' {
			return nil, false
		}
		if masked[i] == ']' {
			i--
		}
	}
	return nil, false
}
