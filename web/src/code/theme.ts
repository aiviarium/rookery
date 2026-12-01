// Monaco's look from Sparrow's tokens. The colours are read from the page (the --sp-* tokens as they compute
// where the editor sits), so the theme follows light and dark, the accent and anything a hub restyles. Nothing
// here imports Monaco: it makes the values for VS Code's `workbench.colorCustomizations` and
// `editor.tokenColorCustomizations`, which the code module hands to its configuration.

/** A CSS colour as #rrggbb, or #rrggbbaa when it is not opaque. */
export function hex(css: string): string | undefined {
  const m = /^(?:rgba?\(|color\(srgb\s+)([^)]*)\)$/.exec(css.trim())
  if (!m?.[1]) return undefined
  const [parts, alpha] = m[1].split("/")
  const nums = (parts ?? "").split(/[\s,]+/).filter(Boolean)
  if (nums.length < 3) return undefined
  const unit = !/^rgb/i.test(css.trim())
  const ch = nums.slice(0, 3).map((n) => {
    const v = Number.parseFloat(n)
    return Math.max(0, Math.min(255, Math.round(unit ? v * 255 : v)))
  })
  let a = 1
  const aText = alpha?.trim() ?? nums[3]
  if (aText !== undefined) a = aText.endsWith("%") ? Number.parseFloat(aText) / 100 : Number.parseFloat(aText)
  if (Number.isNaN(a) || ch.some(Number.isNaN)) return undefined
  const h = (n: number) => n.toString(16).padStart(2, "0")
  const out = `#${ch.map(h).join("")}`
  return a >= 1 ? out : `${out}${h(Math.round(Math.max(0, a) * 255))}`
}

/** Resolves a CSS expression (var(--sp-text), color-mix(...)) to the colour it computes to where the editor is. */
export type Read = (expr: string) => string

const t = (name: string) => `var(--sp-${name})`
const mix = (name: string, pct: number) => `color-mix(in srgb, var(--sp-${name}) ${pct}%, transparent)`

/** The workbench colours, as VS Code names them, from Sparrow's tokens. */
export function workbenchColors(read: Read): Record<string, string> {
  // No colour is what a browser computes "transparent" to: VS Code takes only hex.
  const none = hex(read("transparent")) ?? ""
  const c = (expr: string) => hex(read(expr)) ?? none
  const bg = c(t("surface"))
  const widget = c(t("raised"))
  const line = c(t("line"))
  return {
    focusBorder: c(t("accent-text")),
    foreground: c(t("text")),
    descriptionForeground: c(t("text-3")),
    errorForeground: c(t("danger")),
    "editor.background": bg,
    "editor.foreground": c(t("text")),
    "editorLineNumber.foreground": c(t("text-4")),
    "editorLineNumber.activeForeground": c(t("text-2")),
    "editor.lineHighlightBackground": c(t("hover")),
    "editor.lineHighlightBorder": none,
    "editor.selectionBackground": c(t("selection")),
    "editor.inactiveSelectionBackground": c(t("active")),
    "editor.selectionHighlightBackground": c(t("active")),
    "editor.wordHighlightBackground": c(t("active")),
    "editor.wordHighlightStrongBackground": c(t("active")),
    "editor.findMatchBackground": c(mix("accent", 35)),
    "editor.findMatchHighlightBackground": c(mix("accent", 18)),
    "editor.findRangeHighlightBackground": c(t("hover")),
    "editor.hoverHighlightBackground": c(t("hover")),
    "editor.rangeHighlightBackground": c(t("hover")),
    "editorCursor.foreground": c(t("accent-text")),
    "editorWhitespace.foreground": c(t("line")),
    "editorIndentGuide.background1": c(t("line-faint")),
    "editorIndentGuide.activeBackground1": c(t("line-strong")),
    "editorRuler.foreground": c(t("line")),
    "editorBracketMatch.background": c(t("active")),
    "editorBracketMatch.border": c(t("line-strong")),
    "editorBracketHighlight.foreground1": c(t("hue-amber")),
    "editorBracketHighlight.foreground2": c(t("hue-orchid")),
    "editorBracketHighlight.foreground3": c(t("hue-sky")),
    "editorBracketHighlight.foreground4": c(t("hue-amber")),
    "editorBracketHighlight.foreground5": c(t("hue-orchid")),
    "editorBracketHighlight.foreground6": c(t("hue-sky")),
    "editorBracketHighlight.unexpectedBracket.foreground": c(t("danger")),
    "editorLink.activeForeground": c(t("accent-text")),
    "editorGutter.background": bg,
    "editorOverviewRuler.border": none,
    "editorError.foreground": c(t("danger")),
    "editorWarning.foreground": c(t("warn")),
    "editorInfo.foreground": c(t("info")),
    "editorHint.foreground": c(t("text-3")),
    "editorWidget.background": widget,
    "editorWidget.foreground": c(t("text")),
    "editorWidget.border": line,
    "editorSuggestWidget.background": widget,
    "editorSuggestWidget.border": line,
    "editorSuggestWidget.foreground": c(t("text")),
    "editorSuggestWidget.selectedBackground": c(t("active")),
    "editorSuggestWidget.highlightForeground": c(t("accent-text")),
    "editorHoverWidget.background": widget,
    "editorHoverWidget.border": line,
    "editorHoverWidget.foreground": c(t("text")),
    "editorHoverWidget.statusBarBackground": c(t("hover")),
    "list.hoverBackground": c(t("hover")),
    "list.activeSelectionBackground": c(t("active")),
    "list.activeSelectionForeground": c(t("text")),
    "list.inactiveSelectionBackground": c(t("active")),
    "list.focusBackground": c(t("active")),
    "list.highlightForeground": c(t("accent-text")),
    "input.background": c(t("field")),
    "input.foreground": c(t("text")),
    "input.border": c(t("line-strong")),
    "input.placeholderForeground": c(t("text-3")),
    "inputOption.activeBorder": c(t("accent")),
    "inputOption.activeBackground": c(mix("accent", 18)),
    "button.background": c(t("accent")),
    "button.foreground": c(t("on-accent")),
    "scrollbar.shadow": none,
    "scrollbarSlider.background": c(t("line")),
    "scrollbarSlider.hoverBackground": c(t("line-strong")),
    "scrollbarSlider.activeBackground": c(t("line-strong")),
    "minimap.background": bg,
    "minimap.selectionHighlight": c(t("selection")),
    "diffEditor.insertedTextBackground": c(mix("ok", 18)),
    "diffEditor.insertedLineBackground": c(mix("ok", 10)),
    "diffEditor.removedTextBackground": c(mix("danger", 18)),
    "diffEditor.removedLineBackground": c(mix("danger", 10)),
    "diffEditor.border": line,
    "diffEditor.diagonalFill": c(t("line-faint")),
    "peekView.border": c(t("line-strong")),
    "peekViewEditor.background": bg,
    "peekViewResult.background": widget,
    "peekViewTitle.background": widget,
    "menu.background": widget,
    "menu.foreground": c(t("text")),
    "menu.selectionBackground": c(t("active")),
    "menu.border": line,
    "widget.shadow": none,
    "badge.background": c(t("accent")),
    "badge.foreground": c(t("on-accent")),
  }
}

export interface TokenRule {
  scope: string[]
  settings: { foreground: string; fontStyle?: string }
}

/** TextMate scope rules for the syntax tokens: keywords, strings, functions, types, numbers, comments, punctuation. */
export function tokenRules(read: Read): TokenRule[] {
  const c = (name: string) => hex(read(t(name))) ?? hex(read("canvastext")) ?? ""
  const rule = (name: string, scope: string[], fontStyle?: string): TokenRule => ({
    scope,
    settings: { foreground: c(name), ...(fontStyle ? { fontStyle } : {}) },
  })
  return [
    rule("syn-k", [
      "keyword",
      "keyword.control",
      "keyword.operator.new",
      "keyword.operator.expression",
      "storage",
      "storage.modifier",
      "storage.type.function",
      "variable.language",
      "constant.language",
    ]),
    rule("syn-s", [
      "string",
      "string.quoted",
      "string.template",
      "string.regexp",
      "constant.character.escape",
      "markup.inline.raw",
      "punctuation.definition.string",
    ]),
    rule("syn-f", [
      "entity.name.function",
      "support.function",
      "meta.function-call",
      "entity.name.tag",
      "markup.heading",
      "entity.name.section",
    ]),
    rule("syn-t", [
      "entity.name.type",
      "entity.name.class",
      "entity.other.inherited-class",
      "support.type",
      "support.class",
      "storage.type",
      "meta.type",
    ]),
    rule("syn-n", ["constant.numeric", "constant", "constant.other", "support.constant", "variable.other.constant"]),
    rule("syn-c", ["comment", "punctuation.definition.comment"], "italic"),
    rule("syn-p", ["punctuation", "meta.brace", "keyword.operator", "meta.delimiter"]),
    rule("text", ["variable", "meta.definition.variable", "meta.var.expr", "source"]),
    rule("text-2", [
      "variable.other.property",
      "support.type.property-name",
      "entity.other.attribute-name",
      "meta.object-literal.key",
    ]),
  ]
}

/** The configuration for the theme: the base theme picks the light or dark defaults, the tokens go on top. */
export function themeConfiguration(read: Read, dark: boolean): Record<string, unknown> {
  return {
    "workbench.colorTheme": dark ? "Dark Modern" : "Light Modern",
    "workbench.colorCustomizations": workbenchColors(read),
    "editor.tokenColorCustomizations": { textMateRules: tokenRules(read) },
    "editor.semanticHighlighting.enabled": false,
  }
}
