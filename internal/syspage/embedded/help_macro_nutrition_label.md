+++
identifier = "help_macro_nutrition_label"

[wiki]
system = true
+++

#help #macros

# {{.Title}}

A nutrition fence renders a plain markdown table as a USDA-style **Nutrition Facts** panel — thick rules, indented sub-rows, and a `% Daily Value` column — while the page source stays an ordinary table you can read in an editor or a diff.

## Syntax

Write a fenced code block whose info string is one of the three provenance variants, containing an optional **bold title line**, **one markdown table**, and an optional **one italic citation line**:

````
```nutrition-verified
**Lightlife Original Tempeh**
| Nutrient | Amount |
| --- | --- |
| Serving size | 3 oz (84 g) |
| Servings per container | 2.7 |
| Calories | 150 |
| Total Fat | 6 g |
| Sodium | 15 mg |
| Protein | 18 g |

*Panel read 2026-11-29*
```
````

### The three variants

The variants differ *only* in the badge rendered under the panel. The badge comes from the fence name alone — never from the citation line or any other text.

| Info string | Badge | Meaning |
| --- | --- | --- |
| `nutrition-verified` | `VERIFIED — READ FROM PANEL` | A human read these values off the package. |
| `nutrition-estimated` | `ESTIMATED — NOT A READ PANEL` | USDA averages, calculations, or guesses. Nobody has read a panel. |
| `nutrition-packaged` | `VERIFIED — PER-CONTAINER VALUES` | Read off a panel, but the values are per container, not per serving. |

A bare `nutrition` fence (or any other unrecognized `nutrition-*` string) renders a visible diagnostic naming the three valid forms — not a panel and not a code block.

## Rows

The first column is matched case-insensitively against this vocabulary:

`Serving size` (required, free text), `Servings per container`, `Calories` (required), `Calories from Fat`, `Total Fat`, `Saturated Fat`, `Trans Fat`, `Cholesterol`, `Sodium`, `Total Carbohydrate`, `Dietary Fiber`, `Total Sugars`, `Includes N g Added Sugars` (or `Added Sugars`), `Protein`, `Vitamin D`, `Calcium`, `Iron`, `Potassium`.

- The second column is a number with an optional unit (`6`, `6 g`, `1,020 mg`). A missing unit means the row's canonical unit. A mismatched unit is converted when that is lossless (grams ↔ milligrams ↔ micrograms), and diagnosed otherwise.
- An unknown or misspelled row, or a non-numeric amount, renders a visible `NutritionLabel:` diagnostic in the panel area. Nothing is silently dropped.
- A fence without `Serving size` or `Calories` renders a diagnostic instead of a half-panel.
- A missing value renders a blank cell; an authored `0` renders `0` / `0%`. They are different facts.
- `% Daily Value` is computed from FDA 2020 reference values. To use a panel's printed percentages instead, add a third column headed `% DV` — authored values are used verbatim.
- With no vitamin/mineral rows, the panel prints `Not a significant source of vitamin D, calcium, iron, and potassium.`

### `nutrition-packaged` rules

The packaged variant is labelled per-container throughout, **requires** a `Servings per container` row, and never divides or otherwise recomputes a per-serving figure. If both `Serving size` and `Servings per container` are authored, the renderer states them and leaves the numbers alone.

## The title line

One optional bold line before the table — `**Lightlife Original Tempeh**` — renders as the product name above the panel. Like the citation it is decorative: rendered verbatim, never interpreted. A bold line anywhere else in the fence is an error and renders a diagnostic.

## Layout

Each panel renders as a unit (title, panel, badge, citation) that flows inline: place fences one after another and the units sit **side by side**, wrapping at the page width, instead of stacking in one tall column. A fence cannot live inside a markdown table cell — fences are block-level, so a table will swallow the lines as rows and show the raw fence text.

## The citation line

One optional italic line after the table renders verbatim below the badge. It is decorative — `*Panel read 2026-11-29*` or `*USDA FoodData Central*` — and never changes the badge or any value.

## Auditing provenance

Because provenance lives in the fence name, it is grep-able: searching the page sources for `nutrition-estimated` lists every panel nobody has read off a package yet.

## See Also

- [[help-templating]] — full list of available macros
