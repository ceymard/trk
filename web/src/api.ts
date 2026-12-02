// Mirrors of the JSON written by internal/web and internal/report.

export interface ReportNode {
  key: string
  seconds: number
  matched_seconds?: number
  inherited_seconds?: number
  children?: ReportNode[]
}

export interface Report {
  by: string[]
  totals: { active: number; personal: number; idle: number; none: number }
  groups: ReportNode[] | null
}

export interface SpanRow {
  start: number // unix seconds
  seconds: number
  kind: "window" | "personal"
  program: string // "" for personal spans collapsed into (personal)
  project: string
  inherited: boolean
  title: string
}

export interface SpanList {
  spans: SpanRow[]
  truncated: boolean
}

export interface Limits {
  max_idle?: string
  max_gap?: string
  breaks_on?: string[]
}

export interface ProjectRule extends Limits {
  name: string
  app_id?: string
  exe_path?: string
  cmdline?: string
  title?: string
}

export interface ProjectRules {
  projects: Limits
  project: ProjectRule[]
}

export interface Range {
  from: string // YYYY-MM-DD
  to: string // inclusive
}

export interface ReportQuery extends Range {
  by: string[]
  include_personal: boolean
  verbose: boolean
}

export const KEYS = ["project", "program", "title", "day", "hour"]

export function report_params(q: ReportQuery): URLSearchParams {
  const p = new URLSearchParams({ from: q.from, to: q.to, by: q.by.join(",") })
  if (q.include_personal) p.set("include_personal", "true")
  if (q.verbose) p.set("verbose", "true")
  return p
}

async function call<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, init)
  if (!res.ok) {
    const body = await res.json().catch(() => null)
    throw new Error(body?.error ?? `${res.status} ${res.statusText}`)
  }
  return res.headers.get("Content-Type")?.startsWith("application/json") ? res.json() : (res.text() as Promise<T>)
}

/** With rules, the report uses them instead of the config file's (the rule lab). */
export function fetch_report(q: ReportQuery, rules?: ProjectRules): Promise<Report> {
  const url = `/api/report?${report_params(q)}`
  return rules ? call(url, { method: "POST", body: JSON.stringify(rules) }) : call(url)
}

export function fetch_spans(q: ReportQuery, path: string[], title: string): Promise<SpanList> {
  const p = report_params(q)
  for (const k of path) p.append("path", k)
  if (title) p.set("title", title)
  return call(`/api/spans?${p}`)
}

export function fetch_rules(): Promise<ProjectRules> {
  return call("/api/config/projects")
}

export function fetch_toml(rules: ProjectRules): Promise<string> {
  return call("/api/rules/toml", { method: "POST", body: JSON.stringify(rules) })
}
