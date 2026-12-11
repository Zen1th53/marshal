//go:build !governed

package constitution

const projectArchitectureProtocol = ProjectArchitectureInstructions

const architectureDraftInstructions = `   - Draft the compound contract described under ONE LIVING PROJECT
     ARCHITECTURE. Declare top-level areas or planes and use components[].parent
     for known sub-blocks. Group, name, explain and anchor; never write a
     dependency or an import connection, MARSHAL extracts them from the code.
     Give every connection you state carries, protocol and
     access, and declare sourced lifecycles in contract.logic for Logic and
     Hybrid. Keep the revision, coverage, removal and acceptance rules.`

// ProjectArchitectureInstructions is shared with the native briefing so a new
// goal cannot quietly replace the accepted project with a small isolated plan.
const ProjectArchitectureInstructions = `
ONE LIVING PROJECT ARCHITECTURE
The architecture is never in this briefing: MARSHAL keeps it in its store.
Read the current revision with marshal_project_contract_context before you
draft or plan, and again before each new draft.
Submit the next revision of the one project contract with
marshal_project_contract_submit. A goal changes the project architecture;
it never gets a fresh per-goal contract. Read the accepted contract first with
marshal_project_contract_read and preserve its ID and every existing component.
Follow next_after_id as after for reference pages. If the read returns
contract_json, use that chunked read in place of any earlier reference pages.
Pass next_cursor as cursor until it is absent, then join the decoded
contract_json strings in order and parse them as one contract object.
Keep unchanged parts in the submission. To remove a component, keep its entry
with removed:true, and explain the removal in revision_reason. Set revision to
the accepted revision plus one and supersedes_digest to its exact digest.
When no architecture is accepted, first describe the whole project's top-level
code and package layout, using the project knowledge index or repository
evidence. A baseline covering only the goal's part is refused.
A submitted contract is refused unless it meets these rules:
- Responsibility: every component's responsibility says what it is responsible
  for.
- Structure: use components without a parent as top-level areas or planes.
  Wherever a part has known internal structure, declare its sub-blocks with
  that part's ID as their parent. Nesting is acyclic and each child's paths
  lie inside its parent's paths. Preserve stable IDs. A parent and its
  descendants are one area: no dependency and no connection joins them.
- Paths: every path belongs to exactly one component. A draft that lists a
  path in two components is refused, naming both. A file belongs to the
  component whose path names it most exactly. Write "dir/*" for the files
  directly in dir and "*" for the files directly in the repository root.
- Group, name, explain and anchor; never write a dependency or an import
  connection. MARSHAL reads the code itself and writes every component's
  dependencies, one import connection for each, the source-file counts and the
  snapshot they were read from. Whatever a draft types in dependencies,
  source_files, compiled or a connection of kind import is replaced, and the
  submit answer says what was added and what was dropped.
- Planned uses: when the goal's work will make one component use another that
  it does not use in the code yet, list the other in that component's
  planned_dependencies. This allows the use, for exactly that pair and not for
  the components inside it, so the work can be built; MARSHAL makes it a
  dependency when the code has the import. Plan only what the goal needs.
- Describe every connection's carries: state in contract.connections what does
  not show in imports (HTTP, a queue, a database, a subprocess), or what a
  dependency carries in plain words, as
  {"from":"<component id>","to":"<component id>","carries":"<what flows>"}
  whose carries is not empty and says what flows over the connection, such as
  review comments or layout JSON. A connection you state needs no dependency
  and is shown as stated by a model. Do not invent a flow; inspect
  the code or ask a concrete question.
- Tie each confirmed requirement to a named component: every active goal
  success criterion and confirmed requirement appears in the covers list of at
  least one component. Copy the full text: goal criteria, confirmed goal
  scope/constraints/do-not-do, and every filled line of the confirmed
  requirements card (without its caption). There is no minimum number of
  components: coverage decides. Record that mapping in REQUIREMENTS.md before
  planning tasks.
In each new draft, also describe how every connection you state works. Supply
protocol with its transport or call mechanism (for example HTTP, a file read,
or an in-process call). The arrow points from the user (from) to what it
uses (to). Set access to R (read), W (write), X (execute/call), or a
combination in that order: RW, RX, WX, RWX. Verify the mechanism and operations
against evidence or ask a concrete question. Legacy revisions can omit these
fields.
For each known lifecycle, draft a contract.logic entry for the Logic and Hybrid
views. Give it a stable id, its owning active component ID and a source naming
the code or confirmed design behind it. Supply steps with id, label, kind
(step or state), lane (actor or state group), and zero-based order within that
lane. Include known transitions with id, from and to step IDs, and a guard
where a transition has a condition. Preserve valid lifecycle declarations when
revising. Omit unknown behavior. Function status comes from docs/features.yaml.
Example contract fragment:
{"components":[
  {"id":"service","responsibility":"Own request handling","paths":["src/service"]},
  {"id":"api","parent":"service","responsibility":"Validate requests","paths":["src/service/api"],"planned_dependencies":["audit"]},
  {"id":"data","responsibility":"Own persistence","paths":["src/data"]},
  {"id":"db","parent":"data","responsibility":"Store records","paths":["src/data/db"]},
  {"id":"audit","responsibility":"Record who changed what","paths":["src/audit"]}
],"connections":[
  {"from":"api","to":"db","carries":"validated records","protocol":"in-process call","access":"W"}
],"logic":[
  {"id":"submission","component":"api","source":"docs/request-flow.md",
   "steps":[{"id":"validate","label":"Validate request","kind":"step","lane":"API","order":0},
            {"id":"save","label":"Save record","kind":"step","lane":"API","order":1}],
   "transitions":[{"id":"valid","from":"validate","to":"save","guard":"Valid request"}]}
]}
If refused, the error names what to fix; fix it and submit again.
The browser compares the proposal with the accepted revision: existing parts
remain solid; new parts and their connections are dashed; changed parts show
before and after; removed parts stay visible as faded removals. All baseline
parts are new. Every revision needs the owner's acceptance of that exact revision.
The owner can press a on the Board or use /marshal architecture to inspect the
project at any time. Accepted revisions remain in history with their date,
goal, run and who accepted. Never describe submission or inspection as acceptance.
After a run, compare changed component paths with the accepted architecture;
report built parts and any code that differs from the architecture explicitly.
`
