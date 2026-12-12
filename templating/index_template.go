package templating

import (
	"context"
	"fmt"
	"strings"
	"text/template"

	"github.com/brendanjerwin/simple_wiki/wikipage"
)

// ExecuteIndexTemplate executes a page template for semantic indexing.
// Unlike ExecuteTemplate, it renders page-local structured macros (Checklist, Survey)
// directly as newline-separated plain markdown/text without HTML wrapper spans, and
// stubs cross-page aggregators (Blog, ShowInventoryContentsOf, FindBy*) plus UI-only
// widgets (Map, KeepConnect, GoogleTasksConnect). This keeps every page's indexed
// prose a pure function of that page's own data, preventing cross-page ACL leaks
// and hub-page staleness.
func ExecuteIndexTemplate(templateString string, fm wikipage.FrontMatter) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), templateExecutionTimeout)
	defer cancel()

	_, prose, _ := wikipage.SplitPageAppFences(templateString)
	protected := wikipage.ProtectOpenUITemplateTokens(prose)

	templateContext, err := ConstructTemplateContextFromFrontmatterWithVisited(fm, noopFrontmatterQueryer{}, make(map[string]bool))
	if err != nil {
		return nil, fmt.Errorf("failed to construct index template context: %w", err)
	}

	tmpl, err := buildIndexTemplateWithFunctions(ctx, protected, templateContext)
	if err != nil {
		return nil, fmt.Errorf("failed to build index template: %w", err)
	}

	out, err := executeTemplateInternal(ctx, tmpl, templateContext)
	if err != nil {
		return nil, err
	}
	return []byte(wikipage.RestoreOpenUITemplateTokens(string(out))), nil
}

type noopFrontmatterQueryer struct{}

func (noopFrontmatterQueryer) QueryExactMatch(wikipage.DottedKeyPath, wikipage.Value) []wikipage.PageIdentifier {
	return nil
}

func (noopFrontmatterQueryer) QueryKeyExistence(wikipage.DottedKeyPath) []wikipage.PageIdentifier {
	return nil
}

func (noopFrontmatterQueryer) QueryPrefixMatch(wikipage.DottedKeyPath, string) []wikipage.PageIdentifier {
	return nil
}

func (noopFrontmatterQueryer) QueryExactMatchSortedBy(wikipage.DottedKeyPath, wikipage.Value, wikipage.DottedKeyPath, bool, int) []wikipage.PageIdentifier {
	return nil
}

func (noopFrontmatterQueryer) GetValue(wikipage.PageIdentifier, wikipage.DottedKeyPath) wikipage.Value {
	return ""
}

func buildIndexTemplateWithFunctions(ctx context.Context, templateString string, templateContext TemplateContext) (*template.Template, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	funcs := indexTemplateFuncMap(templateContext)
	return template.New("page").Funcs(funcs).Parse(templateString)
}

func indexTemplateFuncMap(templateContext TemplateContext) template.FuncMap {
	return template.FuncMap{
		funcNameChecklist:          buildIndexChecklist(templateContext),
		funcNameSurvey:             buildIndexSurvey(templateContext),
		funcNameLinkTo:             func(target string) string { return target },
		funcNameShowInventory:      func(string) string { return "" },
		funcNameIsContainer:        func(string) bool { return false },
		funcNameFindBy:             func(string, string) []string { return nil },
		funcNameFindByPrefix:       func(string, string) []string { return nil },
		funcNameFindByKeyExists:    func(string) []string { return nil },
		funcNameBlog:               func(string, int) string { return "" },
		funcNameKeepConnect:        func() string { return "" },
		funcNameGoogleTasksConnect: func() string { return "" },
		funcNameMap:                func(string) string { return "" },
		funcNameDeprecatedMapEmbed: func(string) string { return "" },
		funcNameGoogleMapsEmbed:    func(string) string { return "" },
	}
}

func buildIndexChecklist(templateContext TemplateContext) func(string) string {
	return func(listName string) string {
		items := lookupChecklistItems(templateContext.Map, listName)
		if len(items) == 0 {
			return ""
		}

		var buf strings.Builder
		for _, raw := range items {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			text, textOk := item["text"].(string)
			if !textOk || text == "" {
				continue
			}
			checked, checkedOk := item["checked"].(bool)
			marker := "- [ ]"
			if checkedOk && checked {
				marker = "- [x]"
			}
			if buf.Len() > 0 {
				buf.WriteByte('\n')
			}
			_, _ = fmt.Fprintf(&buf, "%s %s", marker, text)
		}
		return buf.String()
	}
}

func buildIndexSurvey(templateContext TemplateContext) func(string) string {
	return func(surveyName string) string {
		surveysMap := readSurveyRootFromFrontmatter(templateContext.Map)
		if surveysMap == nil {
			return ""
		}
		survey, ok := surveysMap[surveyName].(map[string]any)
		if !ok {
			return ""
		}

		var lines []string
		if question, isString := survey["question"].(string); isString && question != "" {
			lines = append(lines, question)
		}

		responses, ok := survey["responses"].([]any)
		if ok {
			for _, raw := range responses {
				resp, isMap := raw.(map[string]any)
				if !isMap {
					continue
				}
				lines = append(lines, formatIndexSurveyResponse(resp))
			}
		}

		return strings.Join(lines, "\n")
	}
}

func formatIndexSurveyResponse(resp map[string]any) string {
	user, ok := resp["user"].(string)
	if !ok {
		user = ""
	}
	submittedAt, ok := resp["submitted_at"].(string)
	if !ok {
		submittedAt = ""
	}
	dateStr := submittedAt
	if len(dateStr) >= surveyDatePrefixLength {
		dateStr = dateStr[:surveyDatePrefixLength]
	}
	values, valuesOk := resp["values"].(map[string]any)
	if !valuesOk {
		values = map[string]any{}
	}
	return fmt.Sprintf("%s (%s): %s", user, dateStr, formatSurveyResponseValues(values))
}
