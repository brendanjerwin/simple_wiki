package goldmarkrenderer

import (
	"math/big"

	"github.com/yuin/goldmark/ast"
)

// KindNutritionLabel is the AST node kind for Nutrition Facts label blocks
// parsed from nutrition-verified / nutrition-estimated / nutrition-packaged
// fenced code blocks.
var KindNutritionLabel = ast.NewNodeKind("NutritionLabel")

// NutritionVariant identifies which provenance fence produced a label. The
// variant is derived solely from the fence info string; it is never inferred
// from the fence content.
type NutritionVariant string

const (
	// NutritionVerified marks values read off a photographed package panel.
	NutritionVerified NutritionVariant = "verified"
	// NutritionEstimated marks values that were not read off a panel
	// (USDA averages, calculations, guesses).
	NutritionEstimated NutritionVariant = "estimated"
	// NutritionPackaged marks values read off a panel whose numbers are
	// per-container rather than per-serving.
	NutritionPackaged NutritionVariant = "packaged"
)

// nutritionInfoStrings maps each accepted fence info string to its variant.
var nutritionInfoStrings = map[string]NutritionVariant{
	"nutrition-verified":  NutritionVerified,
	"nutrition-estimated": NutritionEstimated,
	"nutrition-packaged":  NutritionPackaged,
}

// NutritionRowData is one parsed nutrient row: a typed amount in the row's
// canonical unit, ready for rendering. Amount is nil when the row was
// authored with an empty cell (or an unparseable one) — the renderer draws a
// blank cell, which is a different fact from an authored zero.
type NutritionRowData struct {
	// Key is the canonical row key, e.g. "total_fat".
	Key string
	// Label is the display label, e.g. "Total Fat".
	Label string
	// Amount is the value in Unit; nil means no data.
	Amount *big.Rat
	// Unit is the canonical unit for the row: "g", "mg", "mcg", or "".
	Unit string
	// LessThan records an authored "<" prefix (e.g. "<1 g").
	LessThan bool
	// AuthoredDV is the verbatim % DV cell from an authored third column,
	// or "" when the value must be computed.
	AuthoredDV string
	// Indent marks indented sub-rows (Saturated Fat, Dietary Fiber, ...).
	Indent bool
	// Bold marks rows whose label renders bold (Total Fat, Sodium,
	// Total Carbohydrate, Protein).
	Bold bool
}

// NutritionLabelData is the fully parsed content of one nutrition fence:
// typed row data plus any diagnostics. Parsing lives in nutrition_parser.go;
// rendering lives in nutrition_renderer.go; neither half knows about the
// other's internals.
type NutritionLabelData struct {
	// Variant is the provenance variant from the fence info string.
	Variant NutritionVariant
	// Title is the optional authored product name from a bold line at the
	// top of the fence, rendered as the label unit's caption. Decorative:
	// like the citation, it is rendered verbatim and never interpreted.
	Title string
	// ServingSize is the authored free-text serving size.
	ServingSize string
	// ServingsPerContainer is the authored servings-per-container text.
	ServingsPerContainer string
	// Calories is the authored calorie count; nil when missing.
	Calories *big.Rat
	// CaloriesFromFat is the optional legacy calorie-from-fat count.
	CaloriesFromFat *big.Rat
	// Rows holds the authored main nutrient rows, keyed by canonical key.
	Rows map[string]*NutritionRowData
	// Vitamins holds the authored vitamin/mineral rows, keyed by canonical key.
	Vitamins map[string]*NutritionRowData
	// Citation is the optional italic citation line, rendered verbatim.
	Citation string
	// Diagnostics are visible parse problems. Non-fatal diagnostics render
	// alongside the panel; fatal ones replace it.
	Diagnostics []string
	// Fatal is true when the fence cannot render a panel at all (missing
	// Serving size or Calories, packaged without Servings per container,
	// or an unrecognized info string).
	Fatal bool
}

// NutritionNode is the AST node replacing a nutrition fenced code block.
type NutritionNode struct {
	ast.BaseBlock
	// Label is the parsed label data.
	Label *NutritionLabelData
}

// Kind implements ast.Node.Kind.
func (*NutritionNode) Kind() ast.NodeKind { //nolint:revive // receiver unused by design
	return KindNutritionLabel
}

// Dump implements ast.Node.Dump.
func (n *NutritionNode) Dump(source []byte, level int) {
	variant := ""
	if n.Label != nil {
		variant = string(n.Label.Variant)
	}
	ast.DumpHelper(n, source, level, map[string]string{
		"Variant": variant,
	}, nil)
}

// NewNutritionNode creates a NutritionNode wrapping parsed label data.
func NewNutritionNode(label *NutritionLabelData) *NutritionNode {
	return &NutritionNode{Label: label}
}
