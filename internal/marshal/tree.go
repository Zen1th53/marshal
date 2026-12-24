package marshal

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
)

//go:embed node.json
var rootFile []byte

// node is one node.json file.
type node struct {
	Address  string   `json:"address"`
	Does     string   `json:"does"`
	Children []string `json:"children"`
}

// loadTree returns every node, each father directly before its children.
func loadTree(joined []head) ([]node, error) {
	var root node
	if err := json.Unmarshal(rootFile, &root); err != nil {
		return nil, fmt.Errorf("the root's node.json: %w", err)
	}
	branches := map[string]fs.FS{}
	for _, h := range joined {
		branches[h.address] = h.nodes
	}
	if len(branches) != len(root.Children) {
		return nil, fmt.Errorf("the root lists %d branches and joins %d", len(root.Children), len(branches))
	}
	nodes := []node{root}
	for _, id := range root.Children {
		files, ok := branches[id]
		if !ok {
			return nil, fmt.Errorf("the root lists the branch %q but does not join it", id)
		}
		below, err := loadBelow(files, id, ".")
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, below...)
	}
	return nodes, nil
}

// loadBelow reads the node in dir of one branch's files, and all nodes under it.
func loadBelow(files fs.FS, address, dir string) ([]node, error) {
	data, err := fs.ReadFile(files, path.Join(dir, "node.json"))
	if err != nil {
		return nil, fmt.Errorf("node %s: %w", address, err)
	}
	var n node
	if err := json.Unmarshal(data, &n); err != nil {
		return nil, fmt.Errorf("node %s: %w", address, err)
	}
	if n.Address != address {
		return nil, fmt.Errorf("node %s: its node.json has the address %q", address, n.Address)
	}
	nodes := []node{n}
	for _, id := range n.Children {
		below, err := loadBelow(files, address+"/"+id, path.Join(dir, id))
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, below...)
	}
	return nodes, nil
}

func printTree(w io.Writer, nodes []node) {
	for _, n := range nodes {
		depth := 0
		if n.Address != "" {
			depth = 1 + strings.Count(n.Address, "/")
		}
		fmt.Fprintf(w, "%s%s: %s\n", strings.Repeat("  ", depth), shown(n.Address), n.Does)
	}
}

// printNode reports whether a node with this address exists.
func printNode(w io.Writer, nodes []node, address string) bool {
	for _, n := range nodes {
		if n.Address != address {
			continue
		}
		father, folder := "(none)", "internal/marshal"
		if address != "" {
			father = "(root)"
			if i := strings.LastIndex(address, "/"); i >= 0 {
				father = address[:i]
			}
			folder = "internal/" + address
		}
		children := strings.Join(n.Children, ", ")
		if children == "" {
			children = "(none)"
		}
		fmt.Fprintf(w, "address:  %s\ndoes:     %s\nfather:   %s\nchildren: %s\nfolder:   %s\n",
			shown(address), n.Does, father, children, folder)
		return true
	}
	return false
}

func shown(address string) string {
	if address == "" {
		return "(root)"
	}
	return address
}
