import { DisplayPromise, o } from "elt"
import { type Factory, ObjectEditor, array, object, string } from "elt/editor"
import { type ProjectRules, type Report, type ReportNode, type ReportQuery, fetch_report } from "./api"
import { StackChart, bucket_key, to_stack } from "./chart"
import { type State, fmt, o_state, serialize } from "./state"
import { duration, link, share } from "./widgets"

export function query_of(s: State): ReportQuery {
  return { from: s.from, to: s.to, by: s.by, include_personal: s.include_personal, verbose: s.verbose }
}

// A string, so that state changes the report doesn't depend on (the tab, the span filter) fetch nothing.
const oo_query_key = o_state.tf((s) => JSON.stringify(query_of(s)))

/** Report rows as the table shows them: one column per grouping key, the next level in the last one. */
type Row = Record<string, unknown>

interface Result {
  q: ReportQuery
  r: Report
}

function rows(nodes: ReportNode[], q: ReportQuery, path: string[], parent: number): Row[] {
  const s = o_state.get()
  return nodes.map((n) => {
    const p = [...path, n.key]
    const row: Row = { [q.by[path.length]]: n.key, time: n.seconds, share: parent ? n.seconds / parent : 0 }
    if (q.verbose) Object.assign(row, { matched: n.matched_seconds ?? 0, inherited: n.inherited_seconds ?? 0 })
    row.spans = serialize({ ...s, tab: "spans", path: p, title: "" })
    // The collapsed (personal) row has no children; an empty list keeps the column's widget.
    if (path.length + 1 < q.by.length) row[q.by[path.length + 1]] = rows(n.children ?? [], q, p, n.seconds)
    return row
  })
}

function schema(by: string[], verbose: boolean, depth = 0): Factory<unknown> {
  const props: { name: string; type: Factory<unknown> }[] = [
    { name: by[depth], type: string() },
    { name: "time", type: duration },
    { name: "share", type: share },
    ...(verbose ? [{ name: "matched", type: duration }, { name: "inherited", type: duration }] : []),
    { name: "spans", type: link("spans") },
  ]
  if (depth + 1 < by.length) props.push({ name: by[depth + 1], type: schema(by, verbose, depth + 1) })
  return array({
    mode: "table",
    chrome_label: by[depth],
    columns: props.map((p) => p.name),
    values: object({ properties: props.map((p) => ({ ...p, required: false })), free_keys: false }),
  }) as Factory<unknown>
}

function Totals(attrs: { report: Report }) {
  const t = attrs.report.totals
  return (
    <e-row wrap>
      <span>active {fmt(t.active)}</span>
      <span>personal {fmt(t.personal)}</span>
      <span>idle {fmt(t.idle)}</span>
      <span>none {fmt(t.none)}</span>
    </e-row>
  )
}

export function Failure(attrs: { error: o.RO<unknown> }) {
  return <p role="alert">{o.tf(attrs.error, (e) => (e instanceof Error ? e.message : String(e)))}</p>
}

/**
 * The graph and table of the current query. With rules, both use them instead of the config file's
 * (the rule lab), and nothing is fetched while they are null.
 */
export function ReportView(attrs: { rules?: o.RO<ProjectRules | null> }) {
  const oo_rules = o.tf(attrs.rules ?? null, (r) => r)
  // The query travels with its result: the table's columns and the graph's buckets come from it.
  const run = async (key: string, rules: ProjectRules | null, graph: boolean): Promise<Result | null> => {
    if (attrs.rules && !rules) return null
    const q: ReportQuery = JSON.parse(key)
    const sent = { ...q }
    if (graph) {
      const first = q.by[0]
      const split = first !== undefined && first !== "day" && first !== "hour"
      sent.by = split ? [bucket_key(q.from, q.to), first] : [bucket_key(q.from, q.to)]
    }
    return { q, r: await fetch_report(sent, rules ?? undefined) }
  }
  const oo_table = o.expression((get) => run(get(oo_query_key), get(oo_rules), false))
  const oo_graph = o.expression((get) => run(get(oo_query_key), get(oo_rules), true))

  return (
    <e-column spacing="section" align="stretch">
      {DisplayPromise(oo_graph)
        .WhenResolved((oo_r) =>
          StackChart({
            stack: oo_r.tf((res) =>
              res ? to_stack(res.r, bucket_key(res.q.from, res.q.to), res.q.from, res.q.to, res.r.by.length > 1) : null,
            ),
          }),
        )
        .UponRejection((oo_e) => <Failure error={oo_e} />)}
      {DisplayPromise(oo_table)
        .WhenResolved((oo_r) =>
          oo_r.tf((res) => {
            if (!res) return null
            const { q, r } = res
            return (
              <e-column align="stretch">
                <Totals report={r} />
                <ObjectEditor
                  readonly
                  packed
                  model={rows(r.groups ?? [], q, [], r.totals.active + r.totals.personal)}
                  schema={schema(q.by, q.verbose)}
                />
              </e-column>
            )
          }),
        )
        .UponRejection((oo_e) => <Failure error={oo_e} />)}
    </e-column>
  )
}
