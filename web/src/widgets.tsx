import { $click, css, o } from "elt"
import { Factory, type NoOptions, type RenderableWidget } from "elt/editor"
import { theme } from "elt/ui"
import { fmt, o_state, parse } from "./state"

const oo_no_error: o.ReadonlyObservable<string | null> = o(null)

/** Seconds, shown as 1h05m; the value stays a number. */
class DurationFactory extends Factory<NoOptions> {
  readonly kind = "duration"
  override canHandle(v: unknown) {
    return typeof v === "number"
  }
  render(o_value: o.Observable<unknown>): RenderableWidget {
    return {
      render: () => (
        <e-row pad="widget" justify="end" class={cls_num}>
          {(o_value as o.Observable<number>).tf(fmt)}
        </e-row>
      ),
      o_error: oo_no_error,
    }
  }
}

/** A fraction of the total, as a bar. */
class ShareFactory extends Factory<NoOptions> {
  readonly kind = "share"
  override canHandle(v: unknown) {
    return typeof v === "number"
  }
  render(o_value: o.Observable<unknown>): RenderableWidget {
    const oo_width = (o_value as o.Observable<number>).tf((v) => `${Math.round(v * 100)}%`)
    return {
      render: () => (
        <e-row pad="widget" align="center" title={oo_width}>
          <div class={cls_track}>
            <div class={cls_bar} style={{ width: oo_width }} />
          </div>
        </e-row>
      ),
      o_error: oo_no_error,
    }
  }
}

/** An in-app link (a URL query); followed without reloading the page. */
class LinkFactory extends Factory<{ label: string }> {
  readonly kind = "link"
  override canHandle(v: unknown) {
    return typeof v === "string"
  }
  render(o_value: o.Observable<unknown>): RenderableWidget {
    const oo_href = o_value as o.ReadonlyObservable<string>
    return {
      render: () => (
        <e-row pad="widget">
          <a href={oo_href}>
            {$click((ev) => {
              ev.preventDefault()
              o_state.set(parse(oo_href.get()))
            })}
            {this.options.label}
          </a>
        </e-row>
      ),
      o_error: oo_no_error,
    }
  }
}

export const duration = new DurationFactory({})
export const share = new ShareFactory({})
export const link = (label: string) => new LinkFactory({ label })

const cls_num = css`.num { font-variant-numeric: tabular-nums }`

// biome-ignore lint/plugin: a bar's length is data, which no layout attribute expresses.
const cls_track = css`.track {
  flex: 1;
  min-width: 6em;
  height: 0.5em;
  ${theme.css_radius("widget")}
  background: ${theme.colors.neutral.separator};
  overflow: hidden;
}`

const cls_bar = css`.bar {
  height: 100%;
  background: ${theme.colors.tint};
}`
