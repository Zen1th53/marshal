# Architecture workspace

The Board Architecture page displays the accepted map, durable findings, areas,
and owner notes. `/marshal architecture list` prints a read-only findings list
grouped by area in the terminal.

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
producer observations preserve lifecycle disposition and closure evidence.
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
