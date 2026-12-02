import { $connected, $disconnected, $observe, css, o } from "elt"
import { theme } from "elt/ui"
import uPlot from "uplot"
import type { Report } from "./api"
import { fmt, iso_day } from "./state"

/** Time per bucket (day or hour), stacked by series. */
export interface Stack {
  buckets: string[]
  series: { name: string; values: number[] }[]
}

const MAX_SERIES = 8
const OTHER = "other"

// Categorical slots in fixed order: the dataviz reference palette, whose light and dark steps were validated
// for color vision deficiencies against near-white and near-black surfaces. Canvas drawing can't read theme
// variables, hence literals.
const SLOTS_LIGHT = ["#257de0", "#f47230", "#00b894", "#f2a600", "#ee7fac", "#008a17", "#6a4ce2", "#ec4647"]
const SLOTS_DARK = ["#338ced", "#e76624", "#00a888", "#d28e05", "#e24d8b", "#0aac23", "#9887ef", "#eb6263"]

/** Hourly buckets for a single day, daily otherwise. */
export function bucket_key(from: string, to: string): "hour" | "day" {
  return from === to ? "hour" : "day"
}

function buckets(key: "hour" | "day", from: string, to: string): string[] {
  if (key === "hour") return Array.from({ length: 24 }, (_, h) => `${String(h).padStart(2, "0")}:00`)
  const out: string[] = []
  const d = new Date(`${from}T00:00`)
  for (let day = iso_day(d); day <= to; d.setDate(d.getDate() + 1), day = iso_day(d)) out.push(day)
  return out
}

/**
 * Turns a report grouped by [bucket, key] into a stack: the 8 largest keys and the rest as "other". The
 * collapsed (personal) row has no bucket and is left out.
 */
export function to_stack(r: Report, key: "hour" | "day", from: string, to: string, split: boolean): Stack {
  const names = buckets(key, from, to)
  const index = new Map(names.map((n, i) => [n, i]))
  const per_key = new Map<string, number[]>()
  let totals = new Map<string, number>()
  for (const g of r.groups ?? []) {
    const i = index.get(g.key)
    if (i === undefined) continue
    for (const c of split ? (g.children ?? []) : [{ key: "time", seconds: g.seconds }]) {
      const vals = per_key.get(c.key) ?? new Array(names.length).fill(0)
      per_key.set(c.key, vals)
      vals[i] += c.seconds
      totals.set(c.key, (totals.get(c.key) ?? 0) + c.seconds)
    }
  }
  totals = new Map([...totals].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1)))
  const keys = [...totals.keys()]
  const series = keys.slice(0, MAX_SERIES).map((k) => ({ name: k, values: per_key.get(k) ?? [] }))
  if (keys.length > MAX_SERIES) {
    const other = new Array(names.length).fill(0)
    for (const k of keys.slice(MAX_SERIES)) {
      for (const [i, v] of (per_key.get(k) ?? []).entries()) other[i] += v
    }
    series.push({ name: OTHER, values: other })
  }
  return { buckets: names, series }
}

const Y_STEPS = [60, 300, 600, 900, 1800, 3600, 7200, 3 * 3600, 6 * 3600, 12 * 3600, 24 * 3600, 48 * 3600]

function slot_color(s: Stack, i: number, grid: string): string {
  if (s.series[i].name === OTHER) return grid
  return (matchMedia("(prefers-color-scheme: dark)").matches ? SLOTS_DARK : SLOTS_LIGHT)[i]
}

/**
 * Builds a uPlot chart into its element, rebuilt when the stack changes. The legend is ours: it names
 * every series and shows its value for the bucket under the pointer.
 */
export function StackChart(attrs: { stack: o.RO<Stack | null> }) {
  let plot: uPlot | null = null
  let resize: ResizeObserver | null = null
  let node: HTMLDivElement | null = null
  const probe = (<span class={cls_probe} />) as HTMLElement
  const o_idx = o<number | null>(null)

  const draw = (s: Stack | null) => {
    plot?.destroy()
    plot = null
    o_idx.set(null)
    if (!node || !s?.series.length) return
    const ink = getComputedStyle(node).color
    const grid = getComputedStyle(probe).color
    const surface = getComputedStyle(probe).backgroundColor

    // Drawn back to front: each series is the running sum, so the shorter ones sit on top.
    const sums: number[][] = []
    for (const [i, ser] of s.series.entries()) sums.push(ser.values.map((v, j) => v + (i ? sums[i - 1][j] : 0)))
    const order = s.series.map((_, i) => s.series.length - 1 - i)

    plot = new uPlot(
      {
        width: node.clientWidth,
        height: HEIGHT,
        scales: {
          x: { time: false, range: [-0.5, s.buckets.length - 0.5] },
          y: { range: (_, __, max) => [0, Math.max(max, 3600)] },
        },
        legend: { show: false },
        cursor: { points: { show: false }, drag: { x: false, y: false } },
        hooks: { setCursor: [(u) => o_idx.set(u.cursor.idx ?? null)] },
        axes: [
          {
            stroke: ink,
            grid: { show: false },
            ticks: { show: false },
            values: (_, splits) => splits.map((v) => s.buckets[v] ?? ""),
            space: 40,
          },
          {
            stroke: ink,
            grid: { stroke: grid, width: 1 },
            ticks: { show: false },
            incrs: Y_STEPS,
            values: (_, splits) => splits.map(fmt),
            size: 60,
          },
        ],
        series: [
          {},
          ...order.map((i) => ({
            fill: slot_color(s, i, grid),
            stroke: surface,
            width: 2,
            points: { show: false },
            paths: uPlot.paths.bars?.({ size: [0.7, 64], radius: 0.15 }),
          })),
        ],
      },
      [s.buckets.map((_, i) => i), ...order.map((i) => sums[i])],
      node,
    )
  }

  const legend = (s: Stack | null) => {
    if (!s?.series.length) return null
    const grid = String(theme.colors.neutral.separator)
    return (
      <e-row wrap>
        <strong>{o_idx.tf((i) => (i == null ? "" : s.buckets[i]))}</strong>
        {s.series.map((ser, i) => (
          <e-row spacing="widget" align="center">
            <span class={cls_swatch} style={{ background: slot_color(s, i, grid) }} />
            {ser.name}
            <span class={cls_value}>{o_idx.tf((idx) => (idx == null ? "" : fmt(ser.values[idx])))}</span>
          </e-row>
        ))}
      </e-row>
    )
  }

  return (
    <e-column align="stretch">
      <div class={cls_chart}>
        {probe}
        {$connected((n: HTMLDivElement) => {
          node = n
          resize = new ResizeObserver(() => plot?.setSize({ width: n.clientWidth, height: HEIGHT }))
          resize.observe(n)
        })}
        {$observe(attrs.stack, (s, _, n: HTMLDivElement) => {
          node = n
          draw(s)
        })}
        {$disconnected(() => {
          resize?.disconnect()
          plot?.destroy()
          plot = null
          node = null
        })}
      </div>
      {o.tf(attrs.stack, legend)}
    </e-column>
  )
}

const HEIGHT = 260

// biome-ignore lint/plugin/layout-css: reserves the canvas height before uPlot draws, so the table below doesn't jump; no layout attribute sets a height.
const cls_chart = css`.chart { min-height: 260px }`

// Reads theme colors as concrete values for the canvas.
const cls_probe = css`.probe {
  display: none;
  color: ${theme.colors.neutral.separator};
  background: ${theme.colors.bg};
}`

const cls_swatch = css`.swatch {
  display: inline-block;
  width: 0.8em;
  height: 0.8em;
  ${theme.css_radius("nudge-2")}
}`

const cls_value = css`.value { font-variant-numeric: tabular-nums; color: ${theme.colors.text.faded} }`
