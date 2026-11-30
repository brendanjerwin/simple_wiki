package goldmarkrenderer

import (
	"fmt"
	stdhtml "html"
	"math/big"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

// percentFactor converts a fraction to a percentage.
const percentFactor = 100

// ratDecimalPlaces is the precision used when rendering exact amounts;
// trailing zeros are trimmed afterwards.
const ratDecimalPlaces = 10

// thousandsGroupSize is the digit group size for thousands separators.
const thousandsGroupSize = 3

// nutritionFootnote is the standard FDA % Daily Value footnote.
const nutritionFootnote = "* The % Daily Value tells you how much a nutrient in a serving of food contributes to a daily diet. 2,000 calories a day is used for general nutrition advice."

// nutritionNotSignificant is rendered when no vitamin/mineral rows exist.
const nutritionNotSignificant = "Not a significant source of vitamin D, calcium, iron, and potassium."

// nutritionBadges maps each variant to its badge text and CSS modifier. The
// badge is derived solely from the fence info string.
var nutritionBadges = map[NutritionVariant]struct {
	text     string
	modifier string
}{
	NutritionVerified:  {text: "VERIFIED — READ FROM PANEL", modifier: "verified"},
	NutritionEstimated: {text: "ESTIMATED — NOT A READ PANEL", modifier: "estimated"},
	NutritionPackaged:  {text: "VERIFIED — PER-CONTAINER VALUES", modifier: "verified"},
}

// nutritionDVReference holds one FDA 2020 daily reference value in the
// row's canonical unit. Rows absent from this map (Trans Fat, Total Sugars,
// Calories) have no % DV and render a blank DV cell.
var nutritionDVReference = map[string]*big.Rat{
	"total_fat":          big.NewRat(78, 1),
	"saturated_fat":      big.NewRat(20, 1),
	"cholesterol":        big.NewRat(300, 1),
	"sodium":             big.NewRat(2300, 1),
	"total_carbohydrate": big.NewRat(275, 1),
	"dietary_fiber":      big.NewRat(28, 1),
	"added_sugars":       big.NewRat(50, 1),
	"protein":            big.NewRat(50, 1),
	"vitamin_d":          big.NewRat(20, 1),
	"calcium":            big.NewRat(1300, 1),
	"iron":               big.NewRat(18, 1),
	"potassium":          big.NewRat(4700, 1),
}

// computeDVPercent returns the % Daily Value for a row amount, rounded to
// the nearest whole percent (halves round up), or nil when the row has no
// FDA reference value or no amount.
func computeDVPercent(row *NutritionRowData) *big.Int {
	if row == nil || row.Amount == nil {
		return nil
	}
	reference, ok := nutritionDVReference[row.Key]
	if !ok {
		return nil
	}
	percent := new(big.Rat).Quo(row.Amount, reference)
	percent.Mul(percent, big.NewRat(percentFactor, 1))
	// Round half up: add 1/2 and floor (amounts are never negative).
	percent.Add(percent, big.NewRat(1, 2))
	return new(big.Int).Quo(percent.Num(), percent.Denom())
}

// formatAmount renders a parsed amount for display: thousands separators on
// the integer part, no trailing zeros, an authored "<" prefix preserved.
func formatAmount(row *NutritionRowData) string {
	if row.Amount == nil {
		return ""
	}
	text := formatRat(row.Amount)
	if row.LessThan {
		text = "<" + text
	}
	if row.Unit != "" {
		text += " " + row.Unit
	}
	return text
}

// formatRat renders an exact Rat as a plain decimal string with thousands
// separators, trimming trailing zeros.
func formatRat(value *big.Rat) string {
	text := value.FloatString(ratDecimalPlaces)
	text = strings.TrimRight(text, "0")
	text = strings.TrimRight(text, ".")
	intPart, fracPart := text, ""
	if idx := strings.Index(text, "."); idx >= 0 {
		intPart, fracPart = text[:idx], text[idx:]
	}
	return groupThousands(intPart) + fracPart
}

// groupThousands inserts comma separators into a digit string.
func groupThousands(digits string) string {
	sign := ""
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}
	var groups []string
	for len(digits) > thousandsGroupSize {
		groups = append([]string{digits[len(digits)-thousandsGroupSize:]}, groups...)
		digits = digits[:len(digits)-thousandsGroupSize]
	}
	groups = append([]string{digits}, groups...)
	return sign + strings.Join(groups, ",")
}

// nutritionNodeRenderer renders NutritionNode elements as USDA-style
// Nutrition Facts panels.
type nutritionNodeRenderer struct {
	html.Config
}

// NewNutritionRenderer creates a renderer for NutritionNode elements.
func NewNutritionRenderer(opts ...html.Option) renderer.NodeRenderer {
	r := &nutritionNodeRenderer{Config: html.NewConfig()}
	for _, opt := range opts {
		opt.SetHTMLOption(&r.Config)
	}
	return r
}

// RegisterFuncs registers the rendering function for NutritionNode.
func (*nutritionNodeRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) { //nolint:revive // receiver unused by design
	reg.Register(KindNutritionLabel, renderNutritionNode)
}

// renderNutritionNode renders the whole panel on entry; the node has no
// children to walk.
func renderNutritionNode(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n, ok := node.(*NutritionNode)
	if !ok || n.Label == nil {
		return ast.WalkSkipChildren, nil
	}
	_, err := w.WriteString(renderNutritionLabel(n.Label))
	return ast.WalkSkipChildren, err
}

// renderNutritionLabel renders parsed label data to the panel HTML. Split
// from the node renderer so rendering can be unit-tested on parsed data
// alone.
func renderNutritionLabel(label *NutritionLabelData) string {
	var out strings.Builder
	for _, diag := range label.Diagnostics {
		_, _ = fmt.Fprintf(&out, "<div class=\"nutrition-label-diagnostic\">%s</div>\n", stdhtml.EscapeString(diag))
	}
	if label.Fatal {
		return out.String()
	}

	badge := nutritionBadges[label.Variant]
	renderNutritionHeader(&out, label)
	renderNutritionRows(&out, label)
	_, _ = fmt.Fprintf(&out, "<div class=\"nutrition-label-footnote\">%s</div>\n", nutritionFootnote)
	out.WriteString("</div>\n")

	_, _ = fmt.Fprintf(&out, "<div class=\"nutrition-label-badge nutrition-label-badge-%s\">%s</div>\n", badge.modifier, badge.text)
	if label.Citation != "" {
		_, _ = fmt.Fprintf(&out, "<p class=\"nutrition-label-citation\"><em>%s</em></p>\n", stdhtml.EscapeString(label.Citation))
	}
	out.WriteString("</div>\n")
	return out.String()
}

// renderNutritionHeader writes the opening wrapper div, optional product
// title, panel header, servings, and serving-size lines into out.
func renderNutritionHeader(out *strings.Builder, label *NutritionLabelData) {
	badge := nutritionBadges[label.Variant]
	out.WriteString("<div class=\"nutrition-label-unit\">\n")
	if label.Title != "" {
		_, _ = fmt.Fprintf(out, "<div class=\"nutrition-label-product\">%s</div>\n", stdhtml.EscapeString(label.Title))
	}
	_, _ = fmt.Fprintf(out, "<div class=\"nutrition-label nutrition-label-%s\">\n", badge.modifier)
	out.WriteString("<div class=\"nutrition-label-title\">Nutrition Facts</div>\n")
	if label.Variant == NutritionPackaged {
		out.WriteString("<div class=\"nutrition-label-per-container\">Per-container values</div>\n")
	}
	if label.ServingsPerContainer != "" {
		_, _ = fmt.Fprintf(out, "<div class=\"nutrition-label-servings\">%s</div>\n",
			stdhtml.EscapeString(servingsLine(label.ServingsPerContainer)))
	}
	_, _ = fmt.Fprintf(out, "<div class=\"nutrition-label-serving-size\">Serving size <span class=\"nutrition-label-serving-value\">%s</span></div>\n",
		stdhtml.EscapeString(label.ServingSize))
}

// renderNutritionRows writes the table (calories row, main nutrient rows,
// vitamins/minerals block) and the not-significant notice when no vitamins
// are present.
func renderNutritionRows(out *strings.Builder, label *NutritionLabelData) {
	out.WriteString("<table class=\"nutrition-label-table\">\n")
	out.WriteString("<thead><tr><th class=\"nutrition-label-amount-head\"></th><th class=\"nutrition-label-dv-head\">% Daily Value*</th></tr></thead>\n")
	out.WriteString("<tbody>\n")
	_, _ = fmt.Fprintf(out, "<tr class=\"nutrition-label-calories\"><td>Calories</td><td class=\"nutrition-label-calories-value\">%s</td></tr>\n",
		formatRat(label.Calories))
	if label.CaloriesFromFat != nil {
		_, _ = fmt.Fprintf(out, "<tr class=\"nutrition-label-row\"><td>Calories from Fat %s</td><td class=\"nutrition-label-dv\"></td></tr>\n",
			formatRat(label.CaloriesFromFat))
	}
	for _, spec := range nutritionRowSpecs {
		if spec.vitamin {
			continue
		}
		out.WriteString(renderNutritionRow(label.Rows[spec.key], spec))
	}
	out.WriteString("</tbody>\n")

	if len(label.Vitamins) > 0 {
		out.WriteString("<tbody class=\"nutrition-label-vitamins\">\n")
		for _, spec := range nutritionRowSpecs {
			if !spec.vitamin {
				continue
			}
			out.WriteString(renderNutritionRow(label.Vitamins[spec.key], spec))
		}
		out.WriteString("</tbody>\n")
	}
	out.WriteString("</table>\n")
	if len(label.Vitamins) == 0 {
		_, _ = fmt.Fprintf(out, "<div class=\"nutrition-label-not-significant\">%s</div>\n", nutritionNotSignificant)
	}
}

// servingsLine renders the servings-per-container line in FDA phrasing. A
// bare number becomes "About N servings per container" (or the singular
// for exactly 1); anything else is shown verbatim.
func servingsLine(authored string) string {
	match := servingsNumberPattern.FindString(authored)
	if match == "" || strings.TrimSpace(authored) != match && !strings.EqualFold(strings.TrimSpace(authored), "about "+match) {
		return authored
	}
	if match == "1" {
		return "1 serving per container"
	}
	return "About " + match + " servings per container"
}

// renderNutritionRow renders one nutrient row. A row that was never
// authored (nil) renders with blank amount and DV cells; an authored 0
// renders "0" and "0%".
func renderNutritionRow(row *NutritionRowData, spec nutritionRowSpec) string {
	amount := ""
	dv := ""
	if row != nil {
		amount = formatAmount(row)
		dv = rowDVText(row)
	}
	name := spec.label
	if spec.key == "added_sugars" && row != nil && row.Amount != nil {
		name = "Includes " + formatAmount(row) + " Added Sugars"
		amount = ""
	}
	rowClass := "nutrition-label-row"
	if spec.indent {
		rowClass += " nutrition-label-indent"
	}
	nameClass := "nutrition-label-name"
	if spec.bold {
		nameClass += " nutrition-label-name-bold"
	}
	labelCell := fmt.Sprintf("<span class=\"%s\">%s</span>", nameClass, stdhtml.EscapeString(name))
	if amount != "" {
		labelCell += " " + stdhtml.EscapeString(amount)
	}
	return fmt.Sprintf("<tr class=\"%s\"><td>%s</td><td class=\"nutrition-label-dv\">%s</td></tr>\n",
		rowClass, labelCell, stdhtml.EscapeString(dv))
}

// rowDVText returns the % DV cell text for a row: the authored value
// verbatim when a third column supplied one, otherwise the computed FDA
// 2020 percentage, otherwise blank.
func rowDVText(row *NutritionRowData) string {
	if row.AuthoredDV != "" {
		return row.AuthoredDV
	}
	if percent := computeDVPercent(row); percent != nil {
		return percent.String() + "%"
	}
	return ""
}
