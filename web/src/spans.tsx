import { $bind, $click, DisplayPromise, If } from "elt"
import { ObjectEditor, array, object, string } from "elt/editor"
import { type SpanRow, fetch_spans } from "./api"
import { Failure, query_of } from "./report"
import { o_state } from "./state"
import { duration } from "./widgets"

const pad = (n: number) => String(n).padStart(2, "0")

function local_time(unix: number): string {
  const d = new Date(unix * 1000)
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

// Collapsed personal spans come without program or title.
function row(s: SpanRow) {
  const personal = s.kind === "personal"
  return {
    start: local_time(s.start),
    time: s.seconds,
    program: personal && !s.program ? "(personal)" : s.program,
    project: s.project || (personal ? "" : "(no project)"),
    how: s.project ? (s.inherited ? "inherited" : "matched") : "",
    title: s.title,
  }
}

const COLUMNS = ["start", "time", "program", "project", "how", "title"]

const schema = array({
  mode: "table",
  chrome_label: "spans",
  columns: COLUMNS,
  values: object({
    properties: COLUMNS.map((name) => ({ name, type: name === "time" ? duration : string() })),
    free_keys: false,
  }),
})

// Same reasoning as the report's key: only what the list depends on triggers a fetch.
const oo_key = o_state.tf((s) => JSON.stringify([query_of(s), s.path, s.title]))

export function SpansView() {
  const oo_list = oo_key.tf((key) => {
    const [q, path, title] = JSON.parse(key)
    return fetch_spans(q, path, title)
  })
  const oo_path = o_state.tf((s) => s.path)

  return (
    <e-column spacing="section" align="stretch">
      <e-row wrap>
        {If(
          oo_path.tf((p) => p.length > 0),
          () => (
            <e-row packed>
              <span>{oo_path.tf((p) => p.join(" › "))}</span>
              <button aria-label="Show all spans">
                {$click(() => o_state.assign({ path: [] }))}×
              </button>
            </e-row>
          ),
        )}
        <label>
          Title (regular expression){" "}
          <input type="search">{$bind.string(o_state.p("title"), { debounce_event: 300 })}</input>
        </label>
      </e-row>
      {DisplayPromise(oo_list)
        .WhenResolved((oo_l) =>
          oo_l.tf((l) => (
            <e-column align="stretch">
              {l.truncated ? <p role="status">Only the first {l.spans.length} spans are shown.</p> : null}
              <ObjectEditor readonly packed model={l.spans.map(row)} schema={schema} />
            </e-column>
          )),
        )
        .UponRejection((oo_e) => <Failure error={oo_e} />)}
    </e-column>
  )
}

