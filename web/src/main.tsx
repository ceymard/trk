import "elt/ui"
import "uplot/dist/uPlot.min.css"
import { $bind, $click, $observe, Switch, node_add_event_listener, node_append, o } from "elt"
import { DateTimePicker } from "elt/ui/date"
import { Select } from "elt/ui/select"
import { tab_strip } from "elt/ui/tabs"
import { KEYS } from "./api"
import { LabView } from "./lab"
import { ReportView } from "./report"
import { SpansView } from "./spans"
import { type State, type Tab, iso_day, o_state, parse, write_url } from "./state"

const as_date: o.Converter<string, Date> = {
  transform: (s) => new Date(`${s}T00:00`),
  revert: (d) => iso_day(d),
}

// A drilled row is named by its keys under the grouping it came from: changing the grouping drops it.
// An empty grouping falls back to program, as the server does.
const o_by = o_state.tf<string[]>({
  transform: (s) => s.by,
  revert: (by, _, s) => ({ ...s, by: by.length ? by : ["program"], path: [] }),
})
const o_include_personal = o_state.tf<boolean>({
  transform: (s) => s.include_personal,
  revert: (include_personal, _, s) => ({ ...s, include_personal, path: [] }),
})

// Weeks start on Monday, as in the bar widget.
function preset(p: "today" | "week" | "month"): Partial<State> {
  const now = new Date()
  const d = new Date(now.getFullYear(), now.getMonth(), now.getDate())
  if (p === "week") d.setDate(d.getDate() - ((d.getDay() + 6) % 7))
  if (p === "month") d.setDate(1)
  return { from: iso_day(d), to: iso_day(now) }
}

function QueryBar() {
  return (
    <e-row wrap align="center">
      <e-row packed="widget">
        <button>{$click(() => o_state.assign(preset("today")))}Today</button>
        <button>{$click(() => o_state.assign(preset("week")))}Week</button>
        <button>{$click(() => o_state.assign(preset("month")))}Month</button>
      </e-row>
      <label>
        From <DateTimePicker model={o_state.p("from").tf(as_date)} week_starts_on="monday" />
      </label>
      <label>
        To <DateTimePicker model={o_state.p("to").tf(as_date)} week_starts_on="monday" />
      </label>
      <label>
        Group by <Select multiple model={o_by} options={KEYS} placeholder="program" />
      </label>
      <label e-widget="toggle">
        <input type="checkbox">{$bind.boolean(o_include_personal)}</input>
        Personal detail
      </label>
      <label e-widget="toggle">
        <input type="checkbox">{$bind.boolean(o_state.p("verbose"))}</input>
        Matched / inherited
      </label>
    </e-row>
  )
}

function Main() {
  const tabs = tab_strip(o_state.p("tab") as o.Observable<Tab>)
  return (
    <e-column full-screen align="stretch">
      {$observe(o_state, (s, prev) => write_url(s, prev === o.NoValue ? undefined : (prev as State)))}
      {/* elt types events of elements only; popstate is the window's. */}
      {(node: HTMLElement) =>
        node_add_event_listener(node, window, "popstate" as keyof GlobalEventHandlersEventMap, () =>
          o_state.set(parse(location.search)),
        )}
      <header>
        <strong>trk</strong>
        <e-row packed>
          {tabs.strip}
          <button e-emphasis="bare">{tabs.tab("report")}Report</button>
          <button e-emphasis="bare">{tabs.tab("spans")}Spans</button>
          <button e-emphasis="bare">{tabs.tab("lab")}Rule lab</button>
        </e-row>
      </header>
      <e-column pad="section" spacing="section" align="stretch" grow scroll="y">
        <QueryBar />
        <e-column align="stretch">
          {tabs.panel}
          {Switch(o_state.p("tab"))
            .Case("spans", () => <SpansView />)
            .Case("lab", () => <LabView />)
            .Else(() => <ReportView />)}
        </e-column>
      </e-column>
    </e-column>
  )
}

// biome-ignore lint/plugin: no App (one page, state in the URL query), so the root is mounted directly.
node_append(document.body, <Main />)
