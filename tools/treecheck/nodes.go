package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
)

// nodeFile is what a node.json may hold.
type nodeFile struct {
	Address  *string  `json:"address"`
	Does     string   `json:"does"`
	Children []string `json:"children"`
	Imports  []string `json:"imports"` // third-party modules; branch heads only
}

// checkNodes compares every folder below internal/ with its node.json.
func (c *checker) checkNodes(folders []string) error {
	below := map[string][]string{} // sub-folders by father folder
	hasRoot := false
	for _, dir := range folders {
		if dir == rootDir {
			hasRoot = true
			continue
		}
		father := path.Dir(dir)
		if father == treeDir {
			father = rootDir
		}
		below[father] = append(below[father], path.Base(dir))
	}
	if !hasRoot {
		c.report(rootDir+"/node.json", 1, "the root node is missing")
	}
	for _, dir := range folders {
		if helperNames[strings.ToLower(path.Base(dir))] {
			c.report(dir+"/node.json", 1, "folder %s is named as a shared helper", dir)
		}
		if strings.HasPrefix(dir, rootDir+"/") {
			c.report(dir+"/node.json", 1, "the root's own folder has no nodes; a branch lives in %s/<branch>", treeDir)
			continue
		}
		if err := c.checkNode(dir, below[dir]); err != nil {
			return err
		}
	}
	return nil
}

func (c *checker) checkNode(dir string, subFolders []string) error {
	file := dir + "/node.json"
	data, err := fs.ReadFile(c.files, file)
	if errors.Is(err, fs.ErrNotExist) {
		c.report(file, 1, "folder %s has no node.json", dir)
		return nil
	}
	if err != nil {
		return err
	}
	var n nodeFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	err = dec.Decode(&n)
	if err == nil {
		if _, more := dec.Token(); more != io.EOF {
			err = errors.New("text after the closing brace")
		}
	}
	if err != nil {
		line := 1 + bytes.Count(data[:dec.InputOffset()], []byte("\n"))
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			line = 1 + bytes.Count(data[:min(int(syntax.Offset), len(data))], []byte("\n"))
		}
		c.report(file, line, "not a correct node.json: %v", err)
		return nil
	}
	c.nodes[dir] = n

	want := address(dir)
	if n.Address == nil {
		c.report(file, 1, "\"address\" is missing; this folder is %q", want)
	} else if *n.Address != want {
		c.report(file, lineOf(data, "address"), "address %q differs from its folder, which is %q", *n.Address, want)
	}
	if strings.TrimSpace(n.Does) == "" || strings.Contains(n.Does, "\n") {
		c.report(file, lineOf(data, "does"), "\"does\" must be one line that says what this node does")
	}
	if n.Imports != nil && (want == "" || strings.Contains(want, "/")) {
		c.report(file, lineOf(data, "imports"), "only the head of a branch lists \"imports\"")
	}

	line := lineOf(data, "children")
	exists, listed := map[string]bool{}, map[string]bool{}
	for _, name := range subFolders {
		exists[name] = true
	}
	for _, name := range n.Children {
		if listed[name] {
			c.report(file, line, "child %q is listed twice", name)
		} else if !exists[name] {
			c.report(file, line, "child %q is listed but has no folder", name)
		}
		listed[name] = true
	}
	for _, name := range subFolders {
		if !listed[name] {
			c.report(file, line, "folder %q exists but is not listed in \"children\"", name)
		}
	}
	return nil
}

// lineOf returns the line of a key in a node.json, or 1.
func lineOf(data []byte, key string) int {
	i := bytes.Index(data, []byte(`"`+key+`"`))
	if i < 0 {
		return 1
	}
	return 1 + bytes.Count(data[:i], []byte("\n"))
}
