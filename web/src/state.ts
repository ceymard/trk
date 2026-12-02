import { o } from "elt"
import type { ReportQuery } from "./api"

export type Tab = "report" | "spans" | "lab"

/** Everything shown is a function of this, kept in the URL so a view can be bookmarked or linked to. */
export interface State extends ReportQuery {
  tab: Tab
  path: string[] // report row drilled into, for the span list
  title: string // title regex of the span list
}

const pad = (n: number) => String(n).padStart(2, "0")

export function iso_day(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

export function parse(search: string): State {
  const p = new URLSearchParams(search)
  const today = iso_day(new Date())
  const tab = p.get("tab")
  const from = p.get("from") || today
  return {
    tab: tab === "spans" || tab === "lab" ? tab : "report",
    from,
    to: p.get("to") || from,
    by: (p.get("by") || "program").split(",").filter(Boolean),
    include_personal: p.get("include_personal") === "true",
    verbose: p.get("verbose") === "true",
    path: p.getAll("path"),
    title: p.get("title") || "",
  }
}

export function serialize(s: State): string {
  const p = new URLSearchParams({ tab: s.tab, from: s.from, to: s.to, by: s.by.join(",") })
  if (s.include_personal) p.set("include_personal", "true")
  if (s.verbose) p.set("verbose", "true")
  for (const k of s.path) p.append("path", k)
  if (s.title) p.set("title", s.title)
  return `?${p}`
}

export const o_state = o(parse(location.search))

/** Field edits replace the history entry; changing tab or drilling in adds one, so Back returns. */
export function write_url(s: State, prev: State | undefined) {
  const url = serialize(s)
  if (url === location.search) return
  if (prev && (prev.tab !== s.tab || prev.path.join("\0") !== s.path.join("\0"))) history.pushState(null, "", url)
  else history.replaceState(null, "", url)
}

/** Same rendering as trk's text report: 45s, 6m, 1h05m. */
export function fmt(s: number): string {
  if (s < 60) return `${s}s`
  const m = Math.round(s / 60)
  if (m < 60) return `${m}m`
  return `${Math.floor(m / 60)}h${pad(m % 60)}m`
}
