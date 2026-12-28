# htmltopptx

Convert HTML slides into **editable** PowerPoint files. Text stays as text boxes, boxes stay as shapes, images stay as pictures, and tables stay as tables. A slide is never turned into one big screenshot.

Headless Chrome does the layout. `htmltopptx` reads the geometry and computed style of every element and rebuilds it as a native PowerPoint object. Elements PowerPoint cannot express (CSS filters, radial gradients, `<canvas>`) are rasterized one at a time, and each one is reported as a warning.

- Go standard library only, no third-party modules
- Needs a local Chrome, Chromium or Edge (version 120 or newer)
- Same input, options and Chrome version give byte-identical output

## Install

```bash
go install github.com/gomcpgo/htmltopptx/cmd/htmltopptx@latest
```

## Command line

```bash
htmltopptx -o deck.pptx slides.html
htmltopptx -o deck.pptx --size 4:3 intro.html https://example.com/slides
htmltopptx -o deck.pptx --offline --no-js untrusted.html
htmltopptx -o deck.pptx --template corporate.potx --embed-fonts --font-file Inter.ttf slides.html
```

Run `htmltopptx --help` for all flags. Exit codes: `0` success, `1` conversion error, `2` usage error, `3` Chrome not found or failed to start, `4` strict-mode violation (`--strict`).

## Writing slides

Give each slide the class `slide` and the slide size (1280×720 CSS px by default):

```html
<section class="slide" style="width:1280px;height:720px">
  <h1>Title</h1>
  <p>Body text with <b>formatting</b>.</p>
  <aside class="notes">Speaker notes go here.</aside>
</section>
```

If nothing matches the slide selector, the whole page becomes one slide. Slides the page hides (`display: none`, `visibility: hidden` or `opacity: 0`, the way one-page slide apps show one slide at a time) are shown and converted, laid out like a visible slide; `--skip-hidden-slides` (`Options.SkipHiddenSlides`) leaves them out.

reveal.js decks need no options. When the slide selector finds no slides and the page is a reveal.js deck, the converter reloads it in reveal's print layout (`?print-pdf`), the one reveal uses for PDF export, and converts each print page as a slide. Each fragment step is a page of its own unless the deck sets `pdfSeparateFragments: false`. You get a `W_REVEAL_PRINT` warning. reveal's pages (998x727 px by default) are scaled to fit the slide size, with `W_SLIDE_SIZE_MISMATCH`; pass `--size 998x727` to keep reveal's proportions.

Each slide's first visible `<h1>` (or, with none, its first `<h2>`) becomes the slide's title placeholder, so PowerPoint's outline, slide list and accessibility checker see a title. It keeps the look and position it has in the page; a template's title style is not applied. To choose the title yourself, add `data-pptx-title` to the element. `data-pptx-title="none"` on a heading leaves that heading out, and on the slide element gives the slide no title. The title must be one text block that is not rasterized; if a marked element isn't, you get a `W_TITLE` warning.

To let PowerPoint update the slide number when slides move, mark just the number with `data-pptx-field="slidenum"`.

```html
<p class="footer">Slide <span data-pptx-field="slidenum">3</span></p>
```

The field keeps its position and formatting. Viewers can display the original text until they recalculate the field. The marked element must have no child elements and produce one native text run. Otherwise, the converter ignores the attribute and reports `W_FIELD`. Unmarked numbers stay as text.

## Library

```go
conv, err := htmltopptx.New(ctx, htmltopptx.Options{})
if err != nil {
    return err
}
defer conv.Close()

res, err := conv.ConvertToFile(ctx, []htmltopptx.Source{htmltopptx.File("slides.html")}, "deck.pptx")
if err != nil {
    return err
}
for _, w := range res.Warnings {
    log.Println(w)
}
```

A `Converter` owns one Chrome process and is safe for concurrent use, so keep it around between conversions. `Extract` runs only the browser half and returns the scene (`scene.Deck`); `Write` turns a scene into a `.pptx` without Chrome.

## What converts natively

| HTML / CSS | PowerPoint |
|---|---|
| Text, fonts, sizes, colors, bold, italic, underline, links, letter spacing | Text runs |
| `<ul>`, `<ol>` | Native bullets and numbering |
| Background colors, linear gradients, borders, rounded corners, shadows | Shapes |
| `<img>` with `object-fit`, rounded and circular images | Pictures with crop and geometry |
| Inline `<svg>` and `.svg` images | SVG pictures with a PNG fallback |
| `<table>` with `colspan` / `rowspan` | Native tables |
| `transform: rotate()` and uniform `scale()` | Rotation and size |
| `::before` / `::after` | Shapes or text |
| Containers | Groups (except around the slide title, which PowerPoint only recognizes outside a group) |
| The first `<h1>` or `<h2>`, or `data-pptx-title` | The slide's title placeholder |

Rasterized per element, with a warning: `filter`, `backdrop-filter`, `mask`, `clip-path`, blend modes, skew and 3D transforms, radial and conic gradients, multiple backgrounds, inset shadows, `<canvas>`, `<video>`, `<iframe>`, form controls, equations (MathJax, KaTeX, MathML: one picture each), and content cut by `overflow: hidden`.

## Untrusted HTML

Chrome keeps its sandbox and runs with a fresh temporary profile. For HTML you did not write, use `--offline` (`BlockNetwork`) so the page cannot reach the network, set a timeout, and run the converter as a separate OS user or in a container.

## Status

v0.1.0 is the first release. The API may still change before v1.

The output has been checked in PowerPoint 365 for Windows, where text placement was also calibrated. Every test fixture opens without repair. Text, bullets, tables, shapes, rasterized elements and embedded fonts (WOFF2 web fonts included) were compared with Chrome, on the fixtures and on a set of real decks: generated HTML slides and reveal.js presentations. The tests pass on Windows and macOS, and the module builds on Linux.

Not checked yet: PowerPoint for Mac, Keynote and Google Slides ([#21](https://github.com/gomcpgo/htmltopptx/issues/21)).

Known limits:

- PowerPoint for Windows draws emoji in black and white (`W_EMOJI`).
- Variable web fonts, and web fonts split into `unicode-range` subsets, are not always embedded ([#62](https://github.com/gomcpgo/htmltopptx/issues/62), [#63](https://github.com/gomcpgo/htmltopptx/issues/63)).
- Small caps are slightly narrower in PowerPoint ([#42](https://github.com/gomcpgo/htmltopptx/issues/42)).
- `inset`, `outset`, `groove` and `ridge` borders are drawn as one solid line ([#40](https://github.com/gomcpgo/htmltopptx/issues/40)).
- Some gradient text falls back to one color ([#38](https://github.com/gomcpgo/htmltopptx/issues/38)).
- Faded text over a faded gradient or image is faded separately from it, so the background shows through the text (`W_GROUP_OPACITY`).

## Development

```sh
go test ./...                    # integration tests need Chrome; -short skips them
go test -run Golden -update      # after an intended change: rewrite testdata/golden, then review the diff
```

`testdata/golden` holds the scene extracted from each fixture and the XML written from it. Layout depends on the installed fonts, so the scenes are compared only on the OS that recorded them; the XML is checked everywhere, without Chrome.

## License

Apache-2.0. See `LICENSE` and `NOTICE`.
