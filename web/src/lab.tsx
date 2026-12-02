import { $click, DisplayPromise, o } from "elt"
import { ObjectEditor, array, either, null_factory, object, string } from "elt/editor"
import { type Limits, type ProjectRule, type ProjectRules, fetch_rules, fetch_toml } from "./api"
import { Failure, ReportView } from "./report"

const MATCHERS = ["app_id", "exe_path", "cmdline", "title"] as const
const LIMITS = ["max_idle", "max_gap"] as const

const breaks_on = either(array({ mode: "list", values: string(), item_default: "" }), null_factory)
const limit_props = [...LIMITS.map((name) => ({ name, type: string() })), { name: "breaks_on", type: breaks_on }]

const defaults_schema = object({ chrome_label: "defaults", free_keys: false, show_add: false, properties: limit_props })

const rules_schema = array({
  mode: "table",
  chrome_label: "rules",
  columns: ["name", ...MATCHERS, ...LIMITS, "breaks_on"],
  values: object({
    free_keys: false,
    properties: [{ name: "name", type: string() }, ...MATCHERS.map((name) => ({ name, type: string() })), ...limit_props],
  }),
  item_default: () => fill({ name: "" }),
})

// Every field is present while editing ("" or null when unset) so that each cell has a widget.
function fill_limits(l: Limits): Limits {
  return { max_idle: l.max_idle ?? "", max_gap: l.max_gap ?? "", breaks_on: l.breaks_on ?? (null as never) }
}

function fill(r: ProjectRule): ProjectRule {
  return { name: r.name, ...Object.fromEntries(MATCHERS.map((k) => [k, r[k] ?? ""])), ...fill_limits(r) }
}

// Unset fields are left out, as in the config file: an empty max_idle inherits instead of failing to parse.
function strip<T extends object>(v: T): T {
  return Object.fromEntries(Object.entries(v).filter(([, x]) => x !== "" && x !== null)) as T
}

function to_send(r: ProjectRules): ProjectRules {
  return { projects: strip(r.projects), project: r.project.map((p) => strip(p)) }
}

export function LabView() {
  const o_rules = o<ProjectRules>({ projects: {}, project: [] })
  const o_run = o<ProjectRules | null>(null)
  const o_copied = o("")
  const loading = fetch_rules().then((r) => {
    o_rules.set({ projects: fill_limits(r.projects), project: r.project.map(fill) })
    return r
  })

  const run = () => o_run.set(to_send(o_rules.get()))
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(await fetch_toml(to_send(o_rules.get())))
      o_copied.set("Copied.")
    } catch (e) {
      o_copied.set(e instanceof Error ? e.message : String(e))
    }
  }

  return (
    <e-column spacing="section" align="stretch">
      <e-prose>
        <p>
          Edit project rules and run them over the selected period. Nothing is saved: copy the rules as TOML into the
          config file to keep them. Personal rules aren't here: they apply when time is recorded.
        </p>
      </e-prose>
      {DisplayPromise(o(loading))
        .WhenResolved(() => (
          <e-column align="stretch">
            <ObjectEditor model={o_rules.p("projects")} schema={defaults_schema} />
            <ObjectEditor packed model={o_rules.p("project")} schema={rules_schema} />
            <e-row>
              <button e-emphasis="inverted">{$click(run)}Run</button>
              <button>{$click(copy)}Copy as TOML</button>
              <span role="status">{o_copied}</span>
            </e-row>
          </e-column>
        ))
        .UponRejection((oo_e) => <Failure error={oo_e} />)}
      <ReportView rules={o_run} />
    </e-column>
  )
}
