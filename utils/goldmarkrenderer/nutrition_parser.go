package goldmarkrenderer

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// nutritionRowSpec describes one accepted row label: its canonical key,
// display label, canonical unit, and panel placement.
type nutritionRowSpec struct {
	key   string
	label string
	unit  string
	// vitamin marks rows in the vitamins/minerals block below the final
	// thick rule; all other specs are main nutrient rows.
	vitamin bool
	indent  bool
	bold    bool
}

// nutritionRowSpecs lists every accepted row label in FDA panel order.
// First-column matching is case-insensitive against these labels.
var nutritionRowSpecs = []nutritionRowSpec{
	{key: "total_fat", label: "Total Fat", unit: "g", bold: true},
	{key: "saturated_fat", label: "Saturated Fat", unit: "g", indent: true},
	{key: "trans_fat", label: "Trans Fat", unit: "g", indent: true},
	{key: "cholesterol", label: "Cholesterol", unit: "mg"},
	{key: "sodium", label: "Sodium", unit: "mg", bold: true},
	{key: "total_carbohydrate", label: "Total Carbohydrate", unit: "g", bold: true},
	{key: "dietary_fiber", label: "Dietary Fiber", unit: "g", indent: true},
	{key: "total_sugars", label: "Total Sugars", unit: "g", indent: true},
	{key: "added_sugars", label: "Added Sugars", unit: "g", indent: true},
	{key: "protein", label: "Protein", unit: "g", bold: true},
	{key: "vitamin_d", label: "Vitamin D", unit: "mcg", vitamin: true},
	{key: "calcium", label: "Calcium", unit: "mg", vitamin: true},
	{key: "iron", label: "Iron", unit: "mg", vitamin: true},
	{key: "potassium", label: "Potassium", unit: "mg", vitamin: true},
}

// nutritionSpecByLabel maps a lowercased authored label to its spec.
var nutritionSpecByLabel = buildNutritionSpecIndex()

func buildNutritionSpecIndex() map[string]nutritionRowSpec {
	index := make(map[string]nutritionRowSpec, len(nutritionRowSpecs))
	for _, spec := range nutritionRowSpecs {
		index[strings.ToLower(spec.label)] = spec
	}
	return index
}

// nutritionSpecByKey maps a canonical row key to its spec.
var nutritionSpecByKey = buildNutritionKeyIndex()

func buildNutritionKeyIndex() map[string]nutritionRowSpec {
	index := make(map[string]nutritionRowSpec, len(nutritionRowSpecs))
	for _, spec := range nutritionRowSpecs {
		index[spec.key] = spec
	}
	return index
}

// amountPattern matches a numeric amount with an optional "<" prefix and an
// optional unit suffix: "6", "6 g", "1,020 mg", "<1 g", "0.5 mcg",
// "3 fl oz". The unit is captured loosely (letters and spaces) so that an
// unconvertible unit reaches the converter and is diagnosed by name rather
// than failing the whole amount as non-numeric.
var amountPattern = regexp.MustCompile(`^(<)?\s*([0-9][0-9,]*(?:\.[0-9]+)?)\s*([a-zA-Zµμ%][a-zA-Zµμ% ]*)?$`)

// servingsNumberPattern extracts the number from a Servings per container
// cell, which may be authored as "2.7" or "About 2.7".
var servingsNumberPattern = regexp.MustCompile(`[0-9][0-9,]*(?:\.[0-9]+)?`)

// addedSugarsLabelPattern matches the FDA nested label form
// "Includes 12 g Added Sugars", where the amount lives in the label text.
var addedSugarsLabelPattern = regexp.MustCompile(`(?i)^includes\s+(<)?\s*([0-9][0-9,]*(?:\.[0-9]+)?)\s*([a-zA-Zµμ%]*)\s+added sugars$`)

// massToGrams converts one unit of a mass unit to grams, exactly. Mass
// conversions are always lossless in rational arithmetic; anything outside
// the mass family (or outside kcal for Calories) is a diagnostic, never a
// silent drop.
var massToGrams = map[string]*big.Rat{
	"g":   big.NewRat(1, 1),
	"mg":  big.NewRat(1, 1000),
	"mcg": big.NewRat(1, 1000000),
}

// Capture group indices shared by amountPattern and
// addedSugarsLabelPattern, whose group layouts coincide.
const (
	amountLessThanGroup = 1
	amountNumberGroup   = 2
	amountUnitGroup     = 3
)

// tableDelimiter is the markdown table cell separator.
const tableDelimiter = "|"

// dvColumnCount is the number of columns in a table carrying a % DV column.
const dvColumnCount = 3

// minCitationLen is the shortest possible italic citation line ("*x*").
const minCitationLen = 3

// minTitleLen is the shortest possible bold title line ("**x**").
const minTitleLen = 5

// unitKcal is the canonical unit for calorie rows.
const unitKcal = "kcal"

// normalizeUnit folds unit spellings to their canonical short form.
func normalizeUnit(unit string) string {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "g", "gram", "grams":
		return "g"
	case "mg", "milligram", "milligrams":
		return "mg"
	case "mcg", "µg", "μg", "ug", "microgram", "micrograms":
		return "mcg"
	case unitKcal:
		return unitKcal
	case "":
		return ""
	default:
		return strings.ToLower(strings.TrimSpace(unit))
	}
}

// parseAmount parses one Amount cell into a value in the row's canonical
// unit. An empty cell is a legitimately missing value (nil amount, no
// diagnostic). Anything else that cannot be understood produces a
// diagnostic and a nil amount, so the row renders blank next to a visible
// explanation instead of vanishing.
func parseAmount(cell, label, canonicalUnit string) (*big.Rat, bool, string) {
	cell = strings.TrimSpace(cell)
	if cell == "" {
		return nil, false, ""
	}
	match := amountPattern.FindStringSubmatch(cell)
	if match == nil {
		return nil, false, fmt.Sprintf("NutritionLabel: non-numeric amount %q for row %q", cell, label)
	}
	value, ok := parseDecimal(match[amountNumberGroup])
	if !ok {
		return nil, false, fmt.Sprintf("NutritionLabel: non-numeric amount %q for row %q", cell, label)
	}
	unit := normalizeUnit(match[amountUnitGroup])
	if unit == "" {
		unit = canonicalUnit
	}
	converted, diag := convertUnit(value, unit, canonicalUnit, label)
	if diag != "" {
		return nil, false, diag
	}
	return converted, match[amountLessThanGroup] == "<", ""
}

// parseDecimal parses a possibly comma-grouped decimal into an exact Rat.
func parseDecimal(s string) (*big.Rat, bool) {
	s = strings.ReplaceAll(s, ",", "")
	rat, ok := new(big.Rat).SetString(s)
	return rat, ok
}

// convertUnit converts value from one unit to the canonical unit. kcal only
// converts to kcal; mass units convert among themselves exactly; anything
// else is a diagnostic.
func convertUnit(value *big.Rat, from, to, label string) (*big.Rat, string) {
	if from == to {
		return value, ""
	}
	fromFactor, fromIsMass := massToGrams[from]
	toFactor, toIsMass := massToGrams[to]
	if fromIsMass && toIsMass {
		grams := new(big.Rat).Mul(value, fromFactor)
		return new(big.Rat).Quo(grams, toFactor), ""
	}
	return nil, fmt.Sprintf("NutritionLabel: unit %q for row %q cannot be converted to %s", from, label, to)
}

// nutritionTransformer is a goldmark AST transformer that finds fenced code
// blocks whose info string names a nutrition variant (or the bare word
// "nutrition", which diagnoses) and replaces them with NutritionNodes.
type nutritionTransformer struct{}

// NewNutritionTransformer creates an AST transformer for nutrition fences.
func NewNutritionTransformer() parser.ASTTransformer {
	return &nutritionTransformer{}
}

// Transform walks the document finding nutrition FencedCodeBlocks and
// replacing them with parsed NutritionNodes.
func (*nutritionTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) { //nolint:revive // receiver unused by design
	source := reader.Source()

	var fences []*ast.FencedCodeBlock
	// ast.Walk only errors if the visitor returns one; ours always returns nil.
	// nosemgrep: go.error-discarded-with-blank-identifier
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if fence, ok := n.(*ast.FencedCodeBlock); ok {
			if _, relevant := nutritionVariantFor(fenceLanguage(fence, source)); relevant {
				fences = append(fences, fence)
				return ast.WalkSkipChildren, nil
			}
		}
		return ast.WalkContinue, nil
	})

	for _, fence := range fences {
		node := NewNutritionNode(parseNutritionFence(fence, source))
		if parent := fence.Parent(); parent != nil {
			parent.ReplaceChild(parent, fence, node)
		}
	}
}

// fenceLanguage returns the first word of a fenced code block's info string.
func fenceLanguage(fence *ast.FencedCodeBlock, source []byte) string {
	return strings.TrimSpace(string(fence.Language(source)))
}

// nutritionVariantFor reports whether an info string belongs to the
// nutrition family at all, and if so which variant it names. The bare word
// "nutrition" and any unrecognized "nutrition-*" string are in the family
// (so they render a diagnostic) but name no variant.
func nutritionVariantFor(info string) (NutritionVariant, bool) {
	if variant, ok := nutritionInfoStrings[info]; ok {
		return variant, true
	}
	if info == "nutrition" || strings.HasPrefix(info, "nutrition-") {
		return "", true
	}
	return "", false
}

// parseNutritionFence parses one fenced code block's content into label
// data. The content must be an optional bold title line, one markdown
// table, and an optional italic citation line; everything else becomes a
// visible diagnostic.
func parseNutritionFence(fence *ast.FencedCodeBlock, source []byte) *NutritionLabelData {
	info := fenceLanguage(fence, source)
	variant, _ := nutritionVariantFor(info)
	label := &NutritionLabelData{
		Variant:  variant,
		Rows:     map[string]*NutritionRowData{},
		Vitamins: map[string]*NutritionRowData{},
	}
	if variant == "" {
		label.Fatal = true
		label.Diagnostics = append(label.Diagnostics, fmt.Sprintf(
			"NutritionLabel: unrecognized fence %q — use nutrition-verified, nutrition-estimated, or nutrition-packaged", info))
		return label
	}

	var content strings.Builder
	lines := fence.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		content.WriteString(string(seg.Value(source)))
	}
	parseNutritionContent(content.String(), label)
	return label
}

// parseNutritionContent parses the fence body (optional title, table,
// optional citation) into label. Split from parseNutritionFence so the
// table parser can be unit-tested without a goldmark document.
func parseNutritionContent(content string, label *NutritionLabelData) {
	var tableRows [][]string
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		classifyNutritionLine(line, label, &tableRows)
	}

	if len(tableRows) == 0 {
		label.Fatal = true
		label.Diagnostics = append(label.Diagnostics, "NutritionLabel: no table found in fence")
		return
	}

	header := tableRows[0]
	hasDVColumn := len(header) >= dvColumnCount && isDVHeader(header[2])
	if len(header) < 2 || !strings.EqualFold(strings.TrimSpace(header[0]), "Nutrient") ||
		!strings.EqualFold(strings.TrimSpace(header[1]), "Amount") {
		label.Fatal = true
		label.Diagnostics = append(label.Diagnostics,
			"NutritionLabel: table must start with a | Nutrient | Amount | header row")
		return
	}

	for _, cells := range tableRows[1:] {
		if isSeparatorRow(cells) {
			continue
		}
		dvCell := ""
		if hasDVColumn && len(cells) >= dvColumnCount {
			dvCell = cells[2]
		}
		applyTableRow(cells, dvCell, label)
	}

	validateRequiredRows(label)
}

// classifyNutritionLine classifies one trimmed non-empty fence line and
// updates tableRows and label accordingly.
func classifyNutritionLine(line string, label *NutritionLabelData, tableRows *[][]string) {
	if strings.HasPrefix(line, tableDelimiter) {
		*tableRows = append(*tableRows, splitTableRow(line))
		return
	}
	if title, ok := parseTitleLine(line); ok {
		applyBoldLine(line, title, label, *tableRows)
		return
	}
	if citation, ok := parseCitationLine(line); ok && label.Citation == "" {
		label.Citation = citation
		return
	}
	label.Diagnostics = append(label.Diagnostics, fmt.Sprintf("NutritionLabel: unrecognized content %q", line))
}

// applyBoldLine handles a bold (title-candidate) line. The first bold line
// before any table rows becomes the product title; every other bold line is
// an unrecognized content diagnostic.
func applyBoldLine(rawLine, title string, label *NutritionLabelData, tableRows [][]string) {
	if label.Title == "" && len(tableRows) == 0 {
		label.Title = title
		return
	}
	// A bold line that is not the one title before the table must
	// diagnose, not fall through and be read as a citation.
	label.Diagnostics = append(label.Diagnostics, fmt.Sprintf("NutritionLabel: unrecognized content %q", rawLine))
}

// splitTableRow splits one markdown table line into trimmed cells.
func splitTableRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, tableDelimiter)
	line = strings.TrimSuffix(line, tableDelimiter)
	parts := strings.Split(line, tableDelimiter)
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// isSeparatorRow reports whether a row is the | --- | --- | divider.
func isSeparatorRow(cells []string) bool {
	for _, cell := range cells {
		trimmed := strings.Trim(cell, ":- ")
		if trimmed != "" {
			return false
		}
	}
	return len(cells) > 0
}

// isDVHeader reports whether a third-column header names the % DV column.
func isDVHeader(header string) bool {
	normalized := strings.ToLower(strings.TrimSpace(header))
	return normalized == "% dv" || normalized == "% daily value" || normalized == "% daily value*"
}

// parseTitleLine extracts the text of a single bold line (**...**). The
// title is the authored product name: like the citation it is decorative,
// rendered verbatim and never interpreted. It is only accepted before the
// table; a bold line anywhere else is unrecognized content.
func parseTitleLine(line string) (string, bool) {
	if len(line) >= minTitleLen && strings.HasPrefix(line, "**") && strings.HasSuffix(line, "**") {
		return strings.TrimSpace(line[2 : len(line)-2]), true
	}
	return "", false
}

// parseCitationLine extracts the text of a single italic line (*...* or
// _..._). The citation is decorative: it is rendered verbatim and never
// interpreted.
func parseCitationLine(line string) (string, bool) {
	if len(line) >= minCitationLen && line[0] == '*' && line[len(line)-1] == '*' {
		return strings.TrimSpace(line[1 : len(line)-1]), true
	}
	if len(line) >= minCitationLen && line[0] == '_' && line[len(line)-1] == '_' {
		return strings.TrimSpace(line[1 : len(line)-1]), true
	}
	return "", false
}

// applyTableRow folds one data row into the label, diagnosing unknown rows
// rather than dropping them silently.
func applyTableRow(cells []string, dvCell string, label *NutritionLabelData) {
	if len(cells) < 2 {
		label.Diagnostics = append(label.Diagnostics, fmt.Sprintf("NutritionLabel: malformed row %q", strings.Join(cells, " | ")))
		return
	}
	name := cells[0]
	amountCell := cells[1]

	switch {
	case strings.EqualFold(name, "Serving size"):
		label.ServingSize = amountCell
	case strings.EqualFold(name, "Servings per container"):
		label.ServingsPerContainer = amountCell
	case strings.EqualFold(name, "Calories"):
		amount, _, diag := parseAmount(amountCell, name, unitKcal)
		if diag != "" {
			label.Diagnostics = append(label.Diagnostics, diag)
		}
		label.Calories = amount
	case strings.EqualFold(name, "Calories from Fat"):
		amount, _, diag := parseAmount(amountCell, name, unitKcal)
		if diag != "" {
			label.Diagnostics = append(label.Diagnostics, diag)
		}
		label.CaloriesFromFat = amount
	case isAddedSugarsLabel(name):
		applyAddedSugarsRow(name, amountCell, dvCell, label)
	default:
		applyNutrientRow(name, amountCell, dvCell, label)
	}
}

// isAddedSugarsLabel reports whether a first-column label names the
// Added Sugars row in either of its spellings.
func isAddedSugarsLabel(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "added sugars" || addedSugarsLabelPattern.MatchString(name)
}

// applyAddedSugarsRow handles both "Added Sugars | 12 g" and the FDA nested
// form "Includes 12 g Added Sugars |", where the amount lives in the label.
func applyAddedSugarsRow(name, amountCell, dvCell string, label *NutritionLabelData) {
	spec := nutritionSpecByLabel["added sugars"]
	amountText := amountCell
	if match := addedSugarsLabelPattern.FindStringSubmatch(name); match != nil {
		amountText = match[amountLessThanGroup] + match[amountNumberGroup] + " " + match[amountUnitGroup]
	}
	amount, lessThan, diag := parseAmount(amountText, spec.label, spec.unit)
	if diag != "" {
		label.Diagnostics = append(label.Diagnostics, diag)
	}
	storeRow(label, &NutritionRowData{
		Key: spec.key, Label: spec.label, Amount: amount, Unit: spec.unit,
		LessThan: lessThan, AuthoredDV: dvCell, Indent: spec.indent, Bold: spec.bold,
	})
}

// applyNutrientRow parses a row from the accepted vocabulary.
func applyNutrientRow(name, amountCell, dvCell string, label *NutritionLabelData) {
	spec, ok := nutritionSpecByLabel[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		label.Diagnostics = append(label.Diagnostics, fmt.Sprintf("NutritionLabel: unknown row %q", name))
		return
	}
	amount, lessThan, diag := parseAmount(amountCell, name, spec.unit)
	if diag != "" {
		label.Diagnostics = append(label.Diagnostics, diag)
	}
	storeRow(label, &NutritionRowData{
		Key: spec.key, Label: spec.label, Amount: amount, Unit: spec.unit,
		LessThan: lessThan, AuthoredDV: dvCell, Indent: spec.indent, Bold: spec.bold,
	})
}

// storeRow records a parsed row in the main or vitamin map, diagnosing a
// duplicate instead of silently overwriting the first value.
func storeRow(label *NutritionLabelData, row *NutritionRowData) {
	target := label.Rows
	if nutritionSpecByKey[row.Key].vitamin {
		target = label.Vitamins
	}
	if _, exists := target[row.Key]; exists {
		label.Diagnostics = append(label.Diagnostics, fmt.Sprintf("NutritionLabel: duplicate row %q", row.Label))
		return
	}
	target[row.Key] = row
}

// validateRequiredRows enforces the required-row rules: Serving size and
// Calories always; Servings per container for the packaged variant, whose
// numbers must never be recomputed onto a per-serving basis.
func validateRequiredRows(label *NutritionLabelData) {
	if label.ServingSize == "" {
		label.Fatal = true
		label.Diagnostics = append(label.Diagnostics, "NutritionLabel: missing required row \"Serving size\"")
	}
	if label.Calories == nil {
		label.Fatal = true
		label.Diagnostics = append(label.Diagnostics, "NutritionLabel: missing required row \"Calories\"")
	}
	if label.Variant == NutritionPackaged && label.ServingsPerContainer == "" {
		label.Fatal = true
		label.Diagnostics = append(label.Diagnostics,
			"NutritionLabel: nutrition-packaged requires a \"Servings per container\" row")
	}
}
