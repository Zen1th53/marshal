package architecture

import "fmt"

func treeRules(folder string) string {
	root := "the folder " + folder
	if folder == "." {
		root = "the project's folder"
	}
	return "This tree begins in " + root + `.
- Follow one path from the root so a change has one home. Use only direct children, never reach sideways, up or past a child. For example, the root calls orders and orders calls orders/tax.
- Keep branches independent so one can change safely. Make your own copy of what both need. For example, give orders its own date parser. For live data, ask for a connection through the common parent, such as passing a price from catalog to orders through the root.
- Find a fix by its address so unrelated code stays intact. Fix tax rounding in orders/tax. Grow a feature under the closest parent, for example orders/refunds. Leave unrelated old code alone.
- Keep a node.json card so others can find each folder. Give its address from the tree root (empty at the root), one line in does and all direct children with cards in children. For example, orders lists tax and refunds. Leave older folders without cards out of the list. List external packages in imports only on the root or branch head that needs them so dependencies are visible, for example a currency package on orders.
- If a new branch needs a parent change outside your scope to run, request a connection in your hand-in. The person connecting the branch updates the parent's card (creates it if missing) and adds the smallest call or registration. For example, list refunds and register its handler in orders. "none needed" requests no connection.
- When you hand in, report changed files, checks and any missing connection so the next person can verify the work. Example: orders/tax changed, rounding tests passed, connection needed in orders.
- Preserve local edits and wait for the user's approval of the exact result before merging so no work is lost. For example, show a revised result again.`
}

// LeadProtocol gives the lead its instructions in a project held to a tree.
func (s TreeState) LeadProtocol() string {
	if !s.Held {
		return ""
	}
	return `Take every order. You may edit files and run commands yourself under your permission mode. Hire agents for large or parallel tasks or when asked. For example, split independent features between workers.
` + s.Rule
}

// BranchProtocol scopes an order to a project-relative folder and any extra files
// named by the user. The task determines whether the agent should make edits.
func (s TreeState) BranchProtocol(folder, card string, named []string) string {
	if !s.Held {
		return ""
	}
	return fmt.Sprintf(`Your folder is %q. Your card is %q. Extra files named in the order are %q.
Follow your role. If asked to edit, change only this folder and its contents and those exact extra files so parallel work stays separate. For example, request any parent edits outside that scope in your hand-in.
%s`, folder, card, named, s.Rule)
}
