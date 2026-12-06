# Architecture workspace

The Board Architecture page displays the accepted map, durable findings, areas,
and owner notes. `/marshal architecture list` prints a read-only findings list
grouped by area in the terminal.

In the default edition, the first project contract covers tracked and untracked
source outside Git-ignored folders and the usual dependency, build and fixture
folders. If Git cannot read a folder it needs to scan, Marshal reports the
folder and the error. A live structured Marshal chat can open the review in
your browser and receive the instruction recorded when you select **Accept**.

The project contract models top-level areas or planes as components with no
`parent`. A child sets `components[].parent` to another component's ID, and
each of its paths must be covered by one of its parent's paths. Nesting can
span multiple levels. A component with children has its own sub-architecture
view. The Board's Roomy browser view draws three levels. Its deepest drawn
blocks show a count of any hidden descendants, and their connections end at
the closest drawn ancestor. Select a block and open its sub-architecture to
see its children, or search for any part to jump directly to its level. The
review keeps translated labels, revision styling, and **Only this goal’s
changes** available in the overview. Existing links with `layout=classic`
open the classic drawing. Custom workspace areas use durable member records.

Each active dependency uses `components[].dependencies` and a
`connections[]` entry with `from`, `to`, and `carries`. The arrow points
from the dependent component to its dependency. New drafts also give each
connection a `protocol` (transport or call mechanism) and `access` (the
source's operations on the target). Access values are `R` (read), `W`
(write), `X` (execute or call), `RW`, `RX`, `WX`, and `RWX`. Connection
labels display these details when present. Both fields are optional in stored
contracts. The contract MCP accepts an empty access string as omitted.

Optional `logic[]` entries describe known lifecycles. Each entry has an
`id`, an owning `component` ID, a `source` from code or confirmed design,
and `steps`. A step has an `id`, `label`, `kind` (`step` or `state`),
`lane`, and non-negative `order` within that lane. Optional `transitions`
have an `id`, `from` and `to` step IDs within the same lifecycle, and an
optional `guard`. The browser comparison identifies transition endpoints by
lane, label and step ID. Editing a lifecycle, including a transition guard,
marks its owning component as changed in the terminal Accept architecture card,
browser review, and component-filtered `marshal_architecture_history`.
`marshal_architecture_at` with a component filter includes lifecycles owned by
that component and its descendants. Standalone drafts place the same sourced lifecycle
declarations under the owning component's `logic` field.
Logic displays the selected lifecycle and its source in the Board and the
browser review. On the Board, select a declared transition or its caption to
read the full condition in the findings popover.
Hybrid opens a declared lifecycle from its owning component. With no
declarations, the existing task lifecycle still appears for contracts that
identify its source. Other behavior remains unknown.

In both editions, run `marshal architecture serve --proposal proposal.json` to
open a supplied architecture for review in a newly initialized project. The
English review opens without a model provider. If Marshal cannot translate the
review into your approved language, the page explains that it is showing
English controls and the proposal's original text.

Function capabilities come from `docs/features.yaml`. A feature can declare
`component: <contract-component-id>` and `status: works|partial|stub|dead|unknown`.
Missing status means unknown. Missing or absent component ownership attaches the
capability to the whole contract. Source paths do not imply component ownership.
The initial inventory explicitly records unknown until status evidence is reviewed.
A block's dot reports the worst status (dead, stub, partial, unknown, works), and
its tooltip includes the capability count. Function status is separate from the
finding lifecycle.

Kind, severity, and status filters combine with search over findings, functions,
and member labels. Severity and “Only problem places” select problems. Popovers
include individual function statuses and the available finding status actions.
Finding lifecycle is open, planned, fixing, fixed, verified. Planned remains
planned; fixed and verified updates require explicit closure evidence. Repeated
producer deliveries preserve lifecycle disposition and closure evidence. A new
failing delivery reopens a fixed or verified finding. Partial reruns never close
findings merely because they were absent from the results.
Updates use the Board's authenticated preview/apply flow and workspace revision.

`#arch-<elementId>` opens an element's popover; the link in its popover uses the
durable ID, so it survives element renames. Natural-size maps scroll horizontally
on phones; popovers fit the visible map width. Accepted-contract availability
continues to follow the edition's existing support and is labelled when unavailable.

Architecture revisions are stored locally as immutable NOW or THEN sets, separate
from accepted contract authority. The initial accepted contract is projected as
NOW revision 1 without changing its canonical bytes or digest; coverage starts
unknown. Each set freezes its source commit, dirty-content digest, build tags,
explicit connection IDs, element aliases/tombstones, area membership, evidence
references and view. THEN revisions name their exact NOW baseline and describe
intent, not verified implementation.

The Board revision selector browses saved revisions read-only. The authenticated
`GET /api/architecture?kind=NOW&revision=1` endpoint returns the frozen view and
history; omitted parameters return the current workspace. Historical reads do not
run observation producers. A warning discloses when HEAD moved. Evidence remains
private/local unless explicitly exported. Append operations compare the exact
parent digest and revision transactionally; this does not add acceptance commands.

The current workspace carries a live drift badge. **DRIFTED** means the checked
commit uses a part without a declared dependency, or a Manual run recorded drift
that is not closed yet. **PENDING** means the code could not be checked.
**PARTIAL** means no drift was found; it is not a full verification, because
imports are read from source text and not every rule is checked yet. No badge
claims more than that, and saved revisions carry none. Manual drift clears when
you close its findings with evidence.

Hand-in, merge and delivery conformance, architecture reviewer mismatches, and design critiques are
stored as local findings when produced. Stable delivery identities deduplicate
retries and retain provenance, including candidate commits and review delivery
identities. Free-form design critique remains advisory on the whole-map scope;
it is never interpreted as a passing verdict.

Element aliases preserve anchors across renames. Changes to element declarations,
paths, or area membership invalidate older evidence. Removed or unresolved anchors
remain visible in the whole-map findings, marked stale. Evidence with unknown
freshness is also marked stale. The Board displays stale status alongside the
retained lifecycle disposition without verified styling; stale evidence does not
become current merely because a producer was rerun or a result was omitted.
