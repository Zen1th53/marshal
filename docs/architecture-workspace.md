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
