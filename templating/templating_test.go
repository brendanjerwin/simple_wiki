//revive:disable:dot-imports
package templating_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"text/template"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/templating"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

const (
	containerA    = "container_a"
	containerB    = "container_b"
	titleKey      = "title"
	identifierKey = "identifier"
	inventoryKey  = "inventory"
	itemsKey      = "items"
	maxTestLevels = 12
	levelTemplate = "level_%d"
)

// Mock implementations for testing
type mockPageReader struct {
	pages    map[string]wikipage.FrontMatter
	markdown map[string]string
}

func (m *mockPageReader) ReadFrontMatter(identifier wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.FrontMatter, error) {
	if fm, exists := m.pages[string(identifier)]; exists {
		// Return the identifier from frontmatter if present, otherwise use the lookup key
		if fmID, ok := fm[identifierKey].(string); ok {
			return wikipage.PageIdentifier(fmID), fm, nil
		}
		return identifier, fm, nil
	}
	return identifier, nil, errors.New("page not found")
}

func (m *mockPageReader) ReadMarkdown(identifier wikipage.PageIdentifier) (wikipage.PageIdentifier, wikipage.Markdown, error) {
	if m.markdown != nil {
		if md, exists := m.markdown[string(identifier)]; exists {
			return identifier, wikipage.Markdown(md), nil
		}
	}
	return identifier, "", nil
}

type mockFrontmatterIndex struct {
	index  map[string]map[string][]wikipage.PageIdentifier
	values map[string]map[string]string
}

func (m *mockFrontmatterIndex) QueryExactMatch(key, value string) []wikipage.PageIdentifier {
	if keyMap, exists := m.index[key]; exists {
		if results, exists := keyMap[value]; exists {
			return results
		}
	}
	return []wikipage.PageIdentifier{}
}

func (*mockFrontmatterIndex) QueryPrefixMatch(key, prefix string) []wikipage.PageIdentifier {
	return []wikipage.PageIdentifier{}
}

func (*mockFrontmatterIndex) QueryKeyExistence(key string) []wikipage.PageIdentifier {
	return []wikipage.PageIdentifier{}
}

func (m *mockFrontmatterIndex) GetValue(identifier wikipage.PageIdentifier, key string) string {
	if idMap, exists := m.values[string(identifier)]; exists {
		if value, exists := idMap[key]; exists {
			return value
		}
	}
	return ""
}

//revive:disable-next-line:flag-parameter interface implementation requires ascending parameter
func (m *mockFrontmatterIndex) QueryExactMatchSortedBy(matchKey, matchValue, sortByKey string, ascending bool, maxResults int) []wikipage.PageIdentifier {
	matches := m.QueryExactMatch(matchKey, matchValue)
	if len(matches) == 0 {
		return nil
	}

	sorted := make([]wikipage.PageIdentifier, len(matches))
	copy(sorted, matches)

	sort.Slice(sorted, func(i, j int) bool {
		valI := m.GetValue(sorted[i], sortByKey)
		valJ := m.GetValue(sorted[j], sortByKey)
		if ascending {
			return valI < valJ
		}
		return valI > valJ
	})

	if maxResults > 0 && len(sorted) > maxResults {
		sorted = sorted[:maxResults]
	}

	return sorted
}

var _ = Describe("BuildShowInventoryContentsOf", func() {
	Describe("when handling circular references", func() {
		var (
			mockSite  *mockPageReader
			mockIndex *mockFrontmatterIndex
			result    string
		)

		BeforeEach(func() {
			// Arrange - Create circular container references
			// Container A contains Container B, Container B contains Container A
			mockSite = &mockPageReader{
				pages: map[string]wikipage.FrontMatter{
					containerA: {
						identifierKey: containerA,
						titleKey:      "Container A",
						inventoryKey: map[string]any{
							itemsKey: []string{containerB},
						},
					},
					containerB: {
						identifierKey: containerB,
						titleKey:      "Container B",
						inventoryKey: map[string]any{
							itemsKey: []string{containerA},
						},
					},
				},
			}

			mockIndex = &mockFrontmatterIndex{
				index: map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{
					containerA: {
						"inventory.items": containerB,
						titleKey:          "Container A",
					},
					containerB: {
						"inventory.items": containerA,
						titleKey:          "Container B",
					},
				},
			}

			// Act - Execute the template function that should prevent infinite recursion
			// We use a timeout to ensure the test doesn't hang forever
			done := make(chan string, 1)
			go func() {
				showInventoryFunc := templating.BuildShowInventoryContentsOf(mockSite, mockIndex, 0)
				result := showInventoryFunc(containerA)
				done <- result
			}()

			select {
			case result = <-done:
				// Function returned without hanging
			case <-time.After(5 * time.Second):
				Fail("Test timed out - function likely has infinite recursion")
			}
		})

		It("should return non-empty result", func() {
			Expect(result).NotTo(BeEmpty())
		})

		It("should not contain stack overflow indication", func() {
			Expect(result).NotTo(ContainSubstring("stack overflow"))
		})
	})

	Describe("when handling deep nesting", func() {
		var (
			mockSite  *mockPageReader
			mockIndex *mockFrontmatterIndex
			result    string
		)

		BeforeEach(func() {
			// Arrange - Create a deep nested container structure (deeper than max depth of 10)
			mockSite = &mockPageReader{pages: createDeepNestedPages()}
			mockIndex = createDeepNestedIndex()

			// Act
			showInventoryFunc := templating.BuildShowInventoryContentsOf(mockSite, mockIndex, 0)
			result = showInventoryFunc("level_0")
		})

		It("should contain max depth message", func() {
			Expect(result).To(ContainSubstring("[Maximum depth reached]"))
		})
	})

	Describe("when container has items from frontmatter index", func() {
		var (
			mockSite  *mockPageReader
			mockIndex *mockFrontmatterIndex
			result    string
		)

		BeforeEach(func() {
			// Arrange - Container with no direct inventory.items but items in index pointing to it
			mockSite = &mockPageReader{
				pages: map[string]wikipage.FrontMatter{
					"test_container": {
						identifierKey: "test_container",
						titleKey:      "Test Container",
						// No inventory.items in direct frontmatter
					},
					"item_from_index": {
						identifierKey: "item_from_index",
						titleKey:      "Item From Index",
						inventoryKey: map[string]any{
							"container": "test_container", // This item points to test_container
						},
					},
				},
			}

			// Set up index to return item_from_index when querying for inventory.container = test_container
			mockIndex = &mockFrontmatterIndex{
				index: map[string]map[string][]wikipage.PageIdentifier{
					"inventory.container": {
						"test_container": []wikipage.PageIdentifier{"item_from_index"}, // This is the key integration
					},
				},
				values: map[string]map[string]string{
					"test_container": {
						titleKey: "Test Container",
					},
					"item_from_index": {
						titleKey: "Item From Index",
					},
				},
			}

			// Act
			showInventoryFunc := templating.BuildShowInventoryContentsOf(mockSite, mockIndex, 0)
			result = showInventoryFunc("test_container")
		})

		It("should include items from index in output", func() {
			Expect(result).To(ContainSubstring("Item From Index"))
		})

		It("should generate proper markdown list format", func() {
			Expect(result).To(ContainSubstring("- [Item From Index]"))
		})

		It("should use proper link format", func() {
			Expect(result).To(ContainSubstring("](/item_from_index)"))
		})

		It("should not be empty", func() {
			Expect(result).NotTo(BeEmpty())
		})
	})

	Describe("when container has mixed inventory sources", func() {
		var (
			isolatedMockSite  *mockPageReader
			isolatedMockIndex *mockFrontmatterIndex
			result            string
		)

		BeforeEach(func() {
			// Arrange - Container with BOTH direct items AND index items - completely isolated
			isolatedMockSite = &mockPageReader{
				pages: map[string]wikipage.FrontMatter{
					"isolated_mixed_container": {
						identifierKey: "isolated_mixed_container",
						titleKey:      "Isolated Mixed Container",
						inventoryKey: map[string]any{
							itemsKey: []string{"isolated_direct_item"}, // Direct inventory item
						},
					},
					"isolated_direct_item": {
						identifierKey: "isolated_direct_item",
						titleKey:      "Isolated Direct Item",
					},
					"isolated_index_item": {
						identifierKey: "isolated_index_item",
						titleKey:      "Isolated Index Item",
						inventoryKey: map[string]any{
							"container": "isolated_mixed_container", // This item points to mixed_container
						},
					},
				},
			}

			// Set up index to return index_item for mixed_container
			isolatedMockIndex = &mockFrontmatterIndex{
				index: map[string]map[string][]wikipage.PageIdentifier{
					"inventory.container": {
						"isolated_mixed_container": []wikipage.PageIdentifier{"isolated_index_item"},
					},
				},
				values: map[string]map[string]string{
					"isolated_mixed_container": {
						titleKey: "Isolated Mixed Container",
					},
					"isolated_direct_item": {
						titleKey: "Isolated Direct Item",
					},
					"isolated_index_item": {
						titleKey: "Isolated Index Item",
					},
				},
			}

			// Act
			showInventoryFunc := templating.BuildShowInventoryContentsOf(isolatedMockSite, isolatedMockIndex, 0)
			result = showInventoryFunc("isolated_mixed_container")
		})

		It("should include both direct and index items", func() {
			Expect(result).To(ContainSubstring("Isolated Direct Item"))
			Expect(result).To(ContainSubstring("Isolated Index Item"))
		})
	})

	Describe("when testing template execution directly", func() {
		var (
			mockSite  *mockPageReader
			mockIndex *mockFrontmatterIndex
			result    string
		)

		BeforeEach(func() {
			// Arrange - Simplified setup to test template execution
			mockSite = &mockPageReader{
				pages: map[string]wikipage.FrontMatter{
					"test_container": {
						identifierKey: "test_container",
						titleKey:      "Test Container",
						inventoryKey: map[string]any{
							itemsKey: []string{"simple_item"}, // Direct inventory item
						},
					},
					"simple_item": {
						identifierKey: "simple_item",
						titleKey:      "Simple Item",
					},
				},
			}

			mockIndex = &mockFrontmatterIndex{
				index: map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{
					"simple_item": {
						titleKey: "Simple Item",
					},
				},
			}

			// Act
			showInventoryFunc := templating.BuildShowInventoryContentsOf(mockSite, mockIndex, 0)
			result = showInventoryFunc("test_container")
		})

		It("should produce markdown output for direct inventory item", func() {
			Expect(result).To(ContainSubstring("Simple Item"))
		})
	})

	Describe("when testing manual template execution", func() {
		var (
			containerFrontmatter wikipage.FrontMatter
			templateContext      templating.TemplateContext
			tmplString           string
			funcs                map[string]any
			tmpl                 *template.Template
			buf                  *bytes.Buffer
			result               string
			err                  error
		)

		BeforeEach(func() {
			// Arrange
			mockSite := &mockPageReader{
				pages: map[string]wikipage.FrontMatter{
					"test_container": {
						identifierKey: "test_container",
						titleKey:      "Test Container",
						inventoryKey: map[string]any{
							itemsKey: []string{"simple_item"}, // Direct inventory item
						},
					},
					"simple_item": {
						identifierKey: "simple_item",
						titleKey:      "Simple Item",
					},
				},
			}

			mockIndex := &mockFrontmatterIndex{
				index: map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{
					"simple_item": {
						titleKey: "Simple Item",
					},
				},
			}

			// Act - manually execute the same template that BuildShowInventoryContentsOf uses
			_, containerFrontmatter, err = mockSite.ReadFrontMatter("test_container")
			Expect(err).NotTo(HaveOccurred())

			templateContext, err = templating.ConstructTemplateContextFromFrontmatterWithVisited(
				containerFrontmatter, mockIndex, make(map[string]bool),
			)
			Expect(err).NotTo(HaveOccurred())

			// Use a simplified template string (without ShowInventoryContentsOf for now)
			tmplString = `
{{ range .Inventory.Items }}
{{ if IsContainer . }}
 - **{{ LinkTo . }}**
{{ else }}
 - {{ LinkTo . }}
{{ end }}
{{ end }}
`

			// Build the same functions
			funcs = map[string]any{
				"LinkTo":      templating.BuildLinkTo(mockSite, templateContext, mockIndex),
				"IsContainer": templating.BuildIsContainer(mockIndex),
			}

			tmpl, err = template.New("test").Funcs(funcs).Parse(tmplString)
			Expect(err).NotTo(HaveOccurred())

			buf = &bytes.Buffer{}
			err = tmpl.Execute(buf, templateContext)
			Expect(err).NotTo(HaveOccurred())

			result = buf.String()
		})

		It("should produce markdown output for direct inventory item", func() {
			Expect(result).To(ContainSubstring("Simple Item"))
		})

		It("should test manual template with mixed inventory", func() {
			// Test the exact template execution with mixed inventory that's failing
			mockSite := &mockPageReader{
				pages: map[string]wikipage.FrontMatter{
					"mixed_container": {
						identifierKey: "mixed_container",
						titleKey:      "Mixed Container",
						inventoryKey: map[string]any{
							itemsKey: []string{"direct_item"}, // Direct inventory item
						},
					},
					"direct_item": {
						identifierKey: "direct_item",
						titleKey:      "Direct Item",
					},
					"index_item": {
						identifierKey: "index_item",
						titleKey:      "Index Item",
					},
				},
			}

			mockIndex := &mockFrontmatterIndex{
				index: map[string]map[string][]wikipage.PageIdentifier{
					"inventory.container": {
						"mixed_container": []wikipage.PageIdentifier{"index_item"},
					},
				},
				values: map[string]map[string]string{
					"direct_item": {titleKey: "Direct Item"},
					"index_item":  {titleKey: "Index Item"},
				},
			}

			_, containerFrontmatter, err := mockSite.ReadFrontMatter("mixed_container")
			Expect(err).NotTo(HaveOccurred())

			templateContext, err := templating.ConstructTemplateContextFromFrontmatterWithVisited(
				containerFrontmatter, mockIndex, make(map[string]bool),
			)
			Expect(err).NotTo(HaveOccurred())

			// Use the exact same template string from BuildShowInventoryContentsOfWithLimit
			tmplString := `
{{ range .Inventory.Items }}
{{ if IsContainer . }}
 - **{{ LinkTo . }}**
{{ else }}
 - {{ LinkTo . }}
{{ end }}
{{ end }}
`

			// Build the same functions exactly as in BuildShowInventoryContentsOfWithLimit
			funcs := map[string]any{
				"LinkTo":      templating.BuildLinkTo(mockSite, templateContext, mockIndex),
				"IsContainer": templating.BuildIsContainer(mockIndex),
			}

			tmpl, err := template.New("test").Funcs(funcs).Parse(tmplString)
			Expect(err).NotTo(HaveOccurred())

			buf := &bytes.Buffer{}
			err = tmpl.Execute(buf, templateContext)
			Expect(err).NotTo(HaveOccurred())

			result := buf.String()

			// This should work if the template execution is correct
			Expect(result).To(ContainSubstring("Direct Item"))
			Expect(result).To(ContainSubstring("Index Item"))
		})

		It("should test exact BuildShowInventoryContentsOfWithLimit setup", func() {
			// Use the EXACT same setup as BuildShowInventoryContentsOfWithLimit
			mockSite := &mockPageReader{
				pages: map[string]wikipage.FrontMatter{
					"mixed_container": {
						identifierKey: "mixed_container",
						titleKey:      "Mixed Container",
						inventoryKey: map[string]any{
							itemsKey: []string{"direct_item"},
						},
					},
					"direct_item": {
						identifierKey: "direct_item",
						titleKey:      "Direct Item",
					},
					"index_item": {
						identifierKey: "index_item",
						titleKey:      "Index Item",
					},
				},
			}

			mockIndex := &mockFrontmatterIndex{
				index: map[string]map[string][]wikipage.PageIdentifier{
					"inventory.container": {
						"mixed_container": []wikipage.PageIdentifier{"index_item"},
					},
				},
				values: map[string]map[string]string{
					"direct_item": {titleKey: "Direct Item"},
					"index_item":  {titleKey: "Index Item"},
				},
			}

			_, containerFrontmatter, err := mockSite.ReadFrontMatter("mixed_container")
			Expect(err).NotTo(HaveOccurred())

			templateContext, err := templating.ConstructTemplateContextFromFrontmatterWithVisited(
				containerFrontmatter, mockIndex, make(map[string]bool),
			)
			Expect(err).NotTo(HaveOccurred())

			// Use the EXACT template and functions from BuildShowInventoryContentsOfWithLimit
			tmplString := `
{{ range .Inventory.Items }}
{{ if IsContainer . }}
{{ __Indent }} - **{{ LinkTo . }}**
{{ ShowInventoryContentsOf . }}
{{ else }}
{{ __Indent }} - {{ LinkTo . }}
{{ end }}
{{ end }}
`
			// EXACT same functions as BuildShowInventoryContentsOf
			isContainer := templating.BuildIsContainer(mockIndex)

			funcs := template.FuncMap{
				"LinkTo":                  templating.BuildLinkTo(mockSite, templateContext, mockIndex),
				"ShowInventoryContentsOf": templating.BuildShowInventoryContentsOf(mockSite, mockIndex, 1),
				"IsContainer":             isContainer,
				"FindBy":                  mockIndex.QueryExactMatch,
				"FindByPrefix":            mockIndex.QueryPrefixMatch,
				"FindByKeyExistence":      mockIndex.QueryKeyExistence,
				"__Indent":                func() string { return strings.Repeat(" ", 0*2) },
			}

			tmpl, err := template.New("test").Funcs(funcs).Parse(tmplString)
			Expect(err).NotTo(HaveOccurred())

			buf := &bytes.Buffer{}
			err = tmpl.Execute(buf, templateContext)
			Expect(err).NotTo(HaveOccurred())

			result := buf.String()

			// This should work if the bug is not in the template setup
			Expect(result).To(ContainSubstring("Direct Item"))
			Expect(result).To(ContainSubstring("Index Item"))
		})
	})

	Describe("when reading frontmatter fails", func() {
		var (
			mockSite  *mockPageReader
			mockIndex *mockFrontmatterIndex
			result    string
		)

		BeforeEach(func() {
			// Create a mock site that returns error for a specific container
			mockSite = &mockPageReader{
				pages: map[string]wikipage.FrontMatter{},
			}

			mockIndex = &mockFrontmatterIndex{
				index:  map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{},
			}

			// Act - Try to show inventory for non-existent container
			showInventoryFunc := templating.BuildShowInventoryContentsOf(mockSite, mockIndex, 0)
			result = showInventoryFunc("nonexistent_container")
		})

		It("should return error message", func() {
			Expect(result).To(ContainSubstring("page not found"))
		})
	})

	Describe("when ConstructTemplateContextFromFrontmatter fails", func() {
		var (
			mockSite  *mockPageReader
			mockIndex *mockFrontmatterIndex
			result    string
		)

		BeforeEach(func() {
			// Use a function type which cannot be marshaled to JSON
			unmarshalableFunc := func() {
				// No-op — used only for its type (functions are not JSON-serializable)
			}

			// Create container with invalid frontmatter structure
			mockSite = &mockPageReader{
				pages: map[string]wikipage.FrontMatter{
					"bad_container": {
						identifierKey: unmarshalableFunc, // Function type that can't be marshaled
						titleKey:      "Bad Container",
					},
				},
			}

			mockIndex = &mockFrontmatterIndex{
				index:  map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{},
			}

			// Act
			showInventoryFunc := templating.BuildShowInventoryContentsOf(mockSite, mockIndex, 0)
			result = showInventoryFunc("bad_container")
		})

		It("should return error message containing error details", func() {
			Expect(result).NotTo(BeEmpty())
			Expect(result).To(Or(ContainSubstring("error"), ContainSubstring("unsupported")))
		})
	})
})

var _ = Describe("ConstructTemplateContextFromFrontmatterWithVisited", func() {
	When("inventory item has invalid identifier", func() {
		var (
			err       error
			mockIndex *mockFrontmatterIndex
		)

		BeforeEach(func() {
			// Use an identifier that will fail MungeIdentifier (only symbols -> empty after sanitization)
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_container",
				titleKey:      "Test Container",
				inventoryKey: map[string]any{
					itemsKey: []string{"///"}, // This will fail MungeIdentifier
				},
			}

			mockIndex = &mockFrontmatterIndex{
				index:  map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{},
			}

			// Act
			_, err = templating.ConstructTemplateContextFromFrontmatterWithVisited(
				frontmatter, mockIndex, make(map[string]bool),
			)
		})

		It("should return an error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should include munging context in error", func() {
			Expect(err.Error()).To(ContainSubstring("munging inventory item"))
		})

		It("should include the invalid identifier in error", func() {
			Expect(err.Error()).To(ContainSubstring("///"))
		})
	})

	Describe("when frontmatter index contains items for container", func() {
		var (
			templateContext templating.TemplateContext
			err             error
			mockIndex       *mockFrontmatterIndex
			frontmatter     wikipage.FrontMatter
		)

		BeforeEach(func() {
			// Arrange - Set up realistic frontmatter and index
			frontmatter = wikipage.FrontMatter{
				identifierKey: "test_container",
				titleKey:      "Test Container",
				// No direct inventory.items
			}

			mockIndex = &mockFrontmatterIndex{
				index: map[string]map[string][]wikipage.PageIdentifier{
					"inventory.container": {
						"test_container": []wikipage.PageIdentifier{"item_from_index"},
					},
				},
				values: map[string]map[string]string{
					"item_from_index": {
						titleKey: "Item From Index",
					},
				},
			}

			// Act
			templateContext, err = templating.ConstructTemplateContextFromFrontmatterWithVisited(
				frontmatter, mockIndex, make(map[string]bool),
			)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should include items from index in inventory", func() {
			Expect(templateContext.Inventory.Items).To(ContainElement("item_from_index"))
		})

		It("should have non-empty inventory items", func() {
			Expect(len(templateContext.Inventory.Items)).To(BeNumerically(">", 0))
		})
	})

	Describe("when frontmatter contains wiki.authorization", func() {
		var (
			templateContext templating.TemplateContext
			err             error
			mockIndex       *mockFrontmatterIndex
		)

		BeforeEach(func() {
			frontmatter := wikipage.FrontMatter{
				identifierKey: "profile_alice",
				titleKey:      "Profile: alice@example.com",
				"wiki": map[string]any{
					"authorization": map[string]any{
						"acl": map[string]any{
							"owner": "alice@example.com",
						},
						"allow_agent_access": false,
					},
				},
			}
			mockIndex = &mockFrontmatterIndex{
				index:  map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{},
			}
			templateContext, err = templating.ConstructTemplateContextFromFrontmatterWithVisited(
				frontmatter, mockIndex, make(map[string]bool),
			)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should populate WikiAuthorization.ACL.Owner from wiki.authorization.acl.owner", func() {
			Expect(templateContext.WikiAuthorization.ACL.Owner).To(Equal("alice@example.com"))
		})

		It("should populate WikiAuthorization.AllowAgentAccess from wiki.authorization.allow_agent_access", func() {
			Expect(templateContext.WikiAuthorization.AllowAgentAccess).To(BeFalse())
		})
	})

	Describe("when frontmatter has no wiki.authorization subtree", func() {
		var (
			templateContext templating.TemplateContext
			err             error
			mockIndex       *mockFrontmatterIndex
		)

		BeforeEach(func() {
			frontmatter := wikipage.FrontMatter{
				identifierKey: "ordinary_page",
				titleKey:      "Ordinary",
			}
			mockIndex = &mockFrontmatterIndex{
				index:  map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{},
			}
			templateContext, err = templating.ConstructTemplateContextFromFrontmatterWithVisited(
				frontmatter, mockIndex, make(map[string]bool),
			)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should leave WikiAuthorization at its zero value", func() {
			Expect(templateContext.WikiAuthorization).To(Equal(templating.WikiAuthorization{}))
		})
	})

	Describe("when wiki.authorization.allow_agent_access is true", func() {
		var (
			templateContext templating.TemplateContext
			err             error
			mockIndex       *mockFrontmatterIndex
		)

		BeforeEach(func() {
			frontmatter := wikipage.FrontMatter{
				identifierKey: "shared_page",
				"wiki": map[string]any{
					"authorization": map[string]any{
						"allow_agent_access": true,
					},
				},
			}
			mockIndex = &mockFrontmatterIndex{
				index:  map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{},
			}
			templateContext, err = templating.ConstructTemplateContextFromFrontmatterWithVisited(
				frontmatter, mockIndex, make(map[string]bool),
			)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should reflect AllowAgentAccess as true", func() {
			Expect(templateContext.WikiAuthorization.AllowAgentAccess).To(BeTrue())
		})
	})
})

var _ = Describe("ConstructTemplateContextFromFrontmatterWithVisited with circular reference", func() {
	var (
		mockIndex       *mockFrontmatterIndex
		templateContext templating.TemplateContext
		err             error
	)

	BeforeEach(func() {
		mockIndex = &mockFrontmatterIndex{
			index: map[string]map[string][]wikipage.PageIdentifier{
				"inventory.container": {
					"circular_container": {"item1", "item2"},
				},
			},
			values: map[string]map[string]string{
				"item1": {titleKey: "Item 1"},
				"item2": {titleKey: "Item 2"},
			},
		}

		frontmatter := wikipage.FrontMatter{
			identifierKey: "circular_container",
			titleKey:      "Circular Container",
		}

		// Create a visited map with the container already visited
		visited := map[string]bool{
			"circular_container": true,
		}

		// Act - this should handle circular reference gracefully
		templateContext, err = templating.ConstructTemplateContextFromFrontmatterWithVisited(
			frontmatter, mockIndex, visited,
		)
	})

	It("should not return an error", func() {
		Expect(err).NotTo(HaveOccurred())
	})

	It("should have empty inventory items to prevent infinite recursion", func() {
		Expect(templateContext.Inventory.Items).To(BeEmpty())
	})

	It("should have correct identifier", func() {
		Expect(templateContext.Identifier).To(Equal("circular_container"))
	})
})

func createDeepNestedPages() map[string]wikipage.FrontMatter {
	pages := make(map[string]wikipage.FrontMatter)
	for i := 0; i <= maxTestLevels; i++ {
		levelKey := fmt.Sprintf(levelTemplate, i)
		nextItems := []string{}
		if i < maxTestLevels {
			nextItems = []string{fmt.Sprintf(levelTemplate, i+1)}
		}

		pages[levelKey] = wikipage.FrontMatter{
			identifierKey: levelKey,
			titleKey:      fmt.Sprintf("Level %d", i),
			inventoryKey: map[string]any{
				itemsKey: nextItems,
			},
		}
	}
	return pages
}

func createDeepNestedIndex() *mockFrontmatterIndex {
	mockIndex := &mockFrontmatterIndex{
		index:  map[string]map[string][]wikipage.PageIdentifier{},
		values: make(map[string]map[string]string),
	}

	// Set up values for all levels
	for i := 0; i <= maxTestLevels; i++ {
		levelKey := fmt.Sprintf(levelTemplate, i)
		mockIndex.values[levelKey] = map[string]string{
			titleKey: fmt.Sprintf("Level %d", i),
			// Mark all levels as containers so they get processed recursively
			"inventory.is_container": "true",
		}
		if i < maxTestLevels {
			nextLevel := fmt.Sprintf(levelTemplate, i+1)
			mockIndex.values[levelKey]["inventory.items"] = nextLevel
		}
	}
	return mockIndex
}

var _ = Describe("BuildLinkTo", func() {
	var (
		mockSite                   *mockPageReader
		mockIndex                  *mockFrontmatterIndex
		currentPageTemplateContext templating.TemplateContext
		linkToFunc                 func(string) string
		result                     string
	)

	BeforeEach(func() {
		mockSite = &mockPageReader{
			pages: map[string]wikipage.FrontMatter{},
		}
		mockIndex = &mockFrontmatterIndex{
			index:  map[string]map[string][]wikipage.PageIdentifier{},
			values: map[string]map[string]string{},
		}
		currentPageTemplateContext = templating.TemplateContext{
			Identifier: "current_page",
			Title:      "Current Page",
		}
		linkToFunc = templating.BuildLinkTo(mockSite, currentPageTemplateContext, mockIndex)
	})

	Describe("when linking to identifier with spaces", func() {
		BeforeEach(func() {
			// Act - Try to link to an identifier with spaces
			result = linkToFunc("Kinect to Windows adapter")
		})

		It("should use munged identifier in URL path", func() {
			// This test will fail until we fix the LinkTo function
			// The URL should contain 'kinect_to_windows_adapter' not 'Kinect to Windows adapter'
			Expect(result).To(ContainSubstring("/kinect_to_windows_adapter?"))
		})

		It("should preserve original title in link text", func() {
			// The link text should still show the human-readable title
			Expect(result).To(ContainSubstring("[Kinect To Windows Adapter]"))
		})

		It("should properly encode title parameter", func() {
			// The title parameter should be URL encoded
			Expect(result).To(ContainSubstring("title=Kinect+To+Windows+Adapter"))
		})
	})

	Describe("when linking to existing page with spaces in identifier", func() {
		BeforeEach(func() {
			// Setup an existing page with spaces in identifier
			mockSite.pages["kinect_to_windows_adapter"] = wikipage.FrontMatter{
				identifierKey: "kinect_to_windows_adapter",
				titleKey:      "Kinect To Windows Adapter",
			}

			// Act
			result = linkToFunc("Kinect to Windows adapter")
		})

		It("should use munged identifier in URL path", func() {
			// Should use the munged version in URL (without the closing paren since there may be query params)
			Expect(result).To(ContainSubstring("/kinect_to_windows_adapter"))
		})

		It("should use existing page title", func() {
			// Should use the title from the existing page
			Expect(result).To(ContainSubstring("[Kinect To Windows Adapter]"))
		})
	})

	Describe("when current page is container and linking to inventory item with spaces", func() {
		BeforeEach(func() {
			// Setup current page as container (using is_container flag)
			mockIndex.values["current_page"] = map[string]string{
				"inventory.is_container": "true",
			}

			// Act
			result = linkToFunc("Kinect to Windows adapter")
		})

		It("should use munged identifier in inventory item URL", func() {
			// Should use munged identifier in the special inventory item link
			Expect(result).To(ContainSubstring("/kinect_to_windows_adapter?tmpl=inv_item"))
		})

		It("should include container reference", func() {
			// Should include the container reference
			Expect(result).To(ContainSubstring("inventory.container=current_page"))
		})
	})

	Describe("when linking to empty identifier", func() {
		BeforeEach(func() {
			// Act - Link to empty identifier
			result = linkToFunc("")
		})

		It("should return N/A", func() {
			Expect(result).To(Equal("N/A"))
		})
	})

	Describe("when circular reference is detected", func() {
		BeforeEach(func() {
			// Create a page that would cause circular reference
			mockSite.pages["circular_page"] = wikipage.FrontMatter{
				identifierKey: "circular_page",
				titleKey:      "Circular Page",
			}

			// Use BuildLinkToWithVisited with a visited map that already contains the page
			visited := map[string]bool{
				"circular_page": true,
			}
			linkToFunc = templating.BuildLinkToWithVisited(mockSite, currentPageTemplateContext, mockIndex, visited)

			// Act
			result = linkToFunc("circular_page")
		})

		It("should return circular reference link", func() {
			Expect(result).To(ContainSubstring("(circular reference)"))
		})

		It("should use munged identifier", func() {
			Expect(result).To(ContainSubstring("/circular_page"))
		})
	})

	Describe("when linking to non-existent page from non-container", func() {
		BeforeEach(func() {
			// Ensure current page is not a container
			currentPageTemplateContext = templating.TemplateContext{
				Identifier: "regular_page",
				Title:      "Regular Page",
			}
			linkToFunc = templating.BuildLinkTo(mockSite, currentPageTemplateContext, mockIndex)

			// Act - link to non-existent page
			result = linkToFunc("new_page")
		})

		It("should create a link to create the page", func() {
			Expect(result).To(ContainSubstring("/new_page?title="))
		})

		It("should not include inventory container parameter", func() {
			Expect(result).NotTo(ContainSubstring("inventory.container"))
		})
	})

	When("linking to invalid identifier (circular reference path)", func() {
		BeforeEach(func() {
			// Use BuildLinkToWithVisited with the identifier already visited
			visited := map[string]bool{
				"///": true, // Invalid identifier that's already visited
			}
			linkToFunc = templating.BuildLinkToWithVisited(mockSite, currentPageTemplateContext, mockIndex, visited)

			// Act - try to link to invalid identifier (triggers circular reference path)
			result = linkToFunc("///")
		})

		It("should return error message", func() {
			Expect(result).To(ContainSubstring("[ERROR: LinkTo circular reference"))
		})

		It("should include the invalid identifier", func() {
			Expect(result).To(ContainSubstring("///"))
		})
	})

	When("linking to invalid identifier from container (new inventory item path)", func() {
		BeforeEach(func() {
			// Set up current page as container
			mockIndex.values["current_page"] = map[string]string{
				"inventory.is_container": "true",
			}
			linkToFunc = templating.BuildLinkTo(mockSite, currentPageTemplateContext, mockIndex)

			// Act - try to link to invalid identifier (non-existent page, from container)
			result = linkToFunc("???")
		})

		It("should return error message", func() {
			Expect(result).To(ContainSubstring("[ERROR: LinkTo new inventory item"))
		})

		It("should include the invalid identifier", func() {
			Expect(result).To(ContainSubstring("???"))
		})
	})

	When("linking to invalid identifier from non-container (new page path)", func() {
		BeforeEach(func() {
			// Ensure current page is NOT a container
			currentPageTemplateContext = templating.TemplateContext{
				Identifier: "regular_page",
				Title:      "Regular Page",
			}
			linkToFunc = templating.BuildLinkTo(mockSite, currentPageTemplateContext, mockIndex)

			// Act - try to link to invalid identifier (non-existent page, from non-container)
			result = linkToFunc("@@@")
		})

		It("should return error message", func() {
			Expect(result).To(ContainSubstring("[ERROR: LinkTo new page"))
		})

		It("should include the invalid identifier", func() {
			Expect(result).To(ContainSubstring("@@@"))
		})
	})

	When("linking to existing page with invalid identifier after read", func() {
		BeforeEach(func() {
			// Set up a page that exists but has an identifier that fails munging
			// We need to use a real identifier for lookup, but the returned identifier
			// from ReadFrontMatter will be the one we control
			mockSite.pages["valid_lookup"] = wikipage.FrontMatter{
				identifierKey: "###", // This will fail munging after successful read
				titleKey:      "Test Page",
			}
			linkToFunc = templating.BuildLinkTo(mockSite, currentPageTemplateContext, mockIndex)

			// Act - link to a page that exists but has invalid identifier
			result = linkToFunc("valid_lookup")
		})

		It("should return error message", func() {
			Expect(result).To(ContainSubstring("[ERROR: LinkTo existing page"))
		})
	})
})

var _ = Describe("BuildIsContainer edge cases", func() {
	var (
		mockIndex       *mockFrontmatterIndex
		isContainerFunc func(string) bool
	)

	BeforeEach(func() {
		mockIndex = &mockFrontmatterIndex{
			index:  map[string]map[string][]wikipage.PageIdentifier{},
			values: map[string]map[string]string{},
		}
		isContainerFunc = templating.BuildIsContainer(mockIndex)
	})

	Context("with empty identifier", func() {
		It("should return false", func() {
			Expect(isContainerFunc("")).To(BeFalse())
		})
	})

	Context("with container marked by is_container field", func() {
		BeforeEach(func() {
			mockIndex.values["explicit_container"] = map[string]string{
				"inventory.is_container": "true",
			}
		})

		It("should return true", func() {
			Expect(isContainerFunc("explicit_container")).To(BeTrue())
		})
	})

	Context("with legacy container (items reference it)", func() {
		BeforeEach(func() {
			mockIndex.index["inventory.container"] = map[string][]wikipage.PageIdentifier{
				"legacy_container": {"item1", "item2"},
			}
		})

		It("should return true", func() {
			Expect(isContainerFunc("legacy_container")).To(BeTrue())
		})
	})

	Context("with non-container identifier", func() {
		It("should return false", func() {
			Expect(isContainerFunc("regular_page")).To(BeFalse())
		})
	})
})

var _ = Describe("ExecuteTemplate", func() {
	var (
		mockSite  *mockPageReader
		mockIndex *mockFrontmatterIndex
	)

	BeforeEach(func() {
		mockSite = &mockPageReader{
			pages: map[string]wikipage.FrontMatter{
				"test_page": {
					identifierKey: "test_page",
					titleKey:      "Test Page",
					"description": "Test Description",
				},
			},
		}

		mockIndex = &mockFrontmatterIndex{
			index:  map[string]map[string][]wikipage.PageIdentifier{},
			values: map[string]map[string]string{},
		}
	})

	Context("with simple template", func() {
		var result []byte
		var err error

		BeforeEach(func() {
			templateString := "Title: {{ .Title }}, Description: {{ .Description }}"
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "My Page",
				"description": "My Description",
			}

			result, err = templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should include the title", func() {
			Expect(string(result)).To(ContainSubstring("Title: My Page"))
		})

		It("should include the description", func() {
			Expect(string(result)).To(ContainSubstring("Description: My Description"))
		})
	})

	Context("with LinkTo function", func() {
		It("should execute template with LinkTo function", func() {
			mockSite.pages["linked_page"] = wikipage.FrontMatter{
				identifierKey: "linked_page",
				titleKey:      "Linked Page",
			}

			templateString := "Link: {{ LinkTo \"linked_page\" }}"
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			result, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(result)).To(ContainSubstring("Linked Page"))
		})
	})

	Context("with ShowInventoryContentsOf function", func() {
		It("should execute template with ShowInventoryContentsOf function", func() {
			mockSite.pages["container"] = wikipage.FrontMatter{
				identifierKey: "container",
				titleKey:      "Container",
				inventoryKey: map[string]any{
					itemsKey: []string{"item1"},
				},
			}
			mockSite.pages["item1"] = wikipage.FrontMatter{
				identifierKey: "item1",
				titleKey:      "Item 1",
			}
			mockIndex.values["item1"] = map[string]string{
				titleKey: "Item 1",
			}

			templateString := "{{ ShowInventoryContentsOf \"container\" }}"
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			result, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(result)).To(ContainSubstring("Item 1"))
		})
	})

	Context("with IsContainer function", func() {
		It("should execute template with IsContainer function", func() {
			mockIndex.values["test_container"] = map[string]string{
				"inventory.is_container": "true",
			}

			templateString := "{{ if IsContainer \"test_container\" }}Is Container{{ else }}Not Container{{ end }}"
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			result, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(result)).To(ContainSubstring("Is Container"))
		})
	})

	Context("with FindBy function", func() {
		It("should execute template with FindBy function", func() {
			mockIndex.index["tag"] = map[string][]wikipage.PageIdentifier{
				"electronics": {"item1", "item2"},
			}

			templateString := "{{ $items := FindBy \"tag\" \"electronics\" }}Count: {{ len $items }}"
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			result, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(result)).To(ContainSubstring("Count: 2"))
		})
	})

	Context("with invalid template", func() {
		It("should return error for invalid template syntax", func() {
			templateString := "{{ .Title"
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			_, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).To(HaveOccurred())
		})
	})

	Context("with circular reference in template", func() {
		It("should handle circular references gracefully", func() {
			mockSite.pages["container_a"] = wikipage.FrontMatter{
				identifierKey: "container_a",
				titleKey:      "Container A",
				inventoryKey: map[string]any{
					itemsKey: []string{"container_b"},
				},
			}
			mockSite.pages["container_b"] = wikipage.FrontMatter{
				identifierKey: "container_b",
				titleKey:      "Container B",
				inventoryKey: map[string]any{
					itemsKey: []string{"container_a"},
				},
			}
			mockIndex.values["container_a"] = map[string]string{
				"inventory.is_container": "true",
			}
			mockIndex.values["container_b"] = map[string]string{
				"inventory.is_container": "true",
			}

			templateString := "{{ ShowInventoryContentsOf \"container_a\" }}"
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			// Use context with timeout to ensure proper cleanup
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			}()

			select {
			case <-done:
				// Success - function completed
			case <-ctx.Done():
				Fail("ExecuteTemplate timed out with circular reference")
			}
		})
	})

	Context("with template parsing error", func() {
		It("should return error with context", func() {
			templateString := "{{ .Title }" // Missing closing brace
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			_, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to build template"))
		})
	})

	Context("with template execution error", func() {
		It("should return error with context", func() {
			templateString := "{{ .NonExistentField.SubField }}" // Will cause nil pointer during execution
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			_, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("template execution failed"))
		})
	})

	Context("with FindByPrefix function", func() {
		It("should execute template with FindByPrefix function", func() {
			mockIndex.index["tag"] = map[string][]wikipage.PageIdentifier{
				"electronics": {"item1", "item2"},
			}

			templateString := "{{ $items := FindByPrefix \"tag\" \"elect\" }}Count: {{ len $items }}"
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			result, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(result)).To(ContainSubstring("Count:"))
		})
	})

	Context("with FindByKeyExistence function", func() {
		It("should execute template with FindByKeyExistence function", func() {
			mockIndex.index["has_serial"] = map[string][]wikipage.PageIdentifier{
				"": {"item1", "item2"},
			}

			templateString := "{{ $items := FindByKeyExistence \"has_serial\" }}Count: {{ len $items }}"
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			result, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(result)).To(ContainSubstring("Count:"))
		})
	})

	Context("with nested template functions", func() {
		It("should execute nested ShowInventoryContentsOf calls", func() {
			mockSite.pages["outer_container"] = wikipage.FrontMatter{
				identifierKey: "outer_container",
				titleKey:      "Outer Container",
				inventoryKey: map[string]any{
					itemsKey: []string{"inner_container"},
				},
			}
			mockSite.pages["inner_container"] = wikipage.FrontMatter{
				identifierKey: "inner_container",
				titleKey:      "Inner Container",
				inventoryKey: map[string]any{
					itemsKey: []string{"nested_item"},
				},
			}
			mockSite.pages["nested_item"] = wikipage.FrontMatter{
				identifierKey: "nested_item",
				titleKey:      "Nested Item",
			}
			mockIndex.values["inner_container"] = map[string]string{
				"inventory.is_container": "true",
			}
			mockIndex.values["nested_item"] = map[string]string{
				titleKey: "Nested Item",
			}

			templateString := "{{ ShowInventoryContentsOf \"outer_container\" }}"
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			result, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(result)).To(ContainSubstring("Inner Container"))
			Expect(string(result)).To(ContainSubstring("Nested Item"))
		})
	})

	Context("with multiple function types in same template", func() {
		It("should execute all functions correctly", func() {
			mockSite.pages["page1"] = wikipage.FrontMatter{
				identifierKey: "page1",
				titleKey:      "Page 1",
			}
			mockIndex.index["tag"] = map[string][]wikipage.PageIdentifier{
				"important": {"page1"},
			}
			mockIndex.values["test_container"] = map[string]string{
				"inventory.is_container": "true",
			}

			templateString := `
{{ LinkTo "page1" }}
{{ $items := FindBy "tag" "important" }}
Found {{ len $items }} items
{{ if IsContainer "test_container" }}Container exists{{ end }}
`
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			result, err := templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(result)).To(ContainSubstring("Page 1"))
			Expect(string(result)).To(ContainSubstring("Found 1 items"))
			Expect(string(result)).To(ContainSubstring("Container exists"))
		})
	})

	Context("with Checklist function", func() {
		It("should produce a wiki-checklist tag with list-name and page attributes", func() {
			frontmatter := wikipage.FrontMatter{
				identifierKey: "my_page",
				titleKey:      "My Page",
			}

			result, err := templating.ExecuteTemplate(`{{ Checklist "grocery_list" }}`, frontmatter, mockSite, mockIndex)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(result)).To(ContainSubstring(`list-name="grocery_list"`))
			Expect(string(result)).To(ContainSubstring(`page="my_page"`))
			Expect(string(result)).To(ContainSubstring(`<wiki-checklist`))
			Expect(string(result)).To(ContainSubstring(`></wiki-checklist>`))
		})
	})
})

var _ = Describe("BuildChecklist", func() {
	var (
		templateContext templating.TemplateContext
		checklistFunc   func(string) string
		result          string
	)

	BeforeEach(func() {
		templateContext = templating.TemplateContext{
			Identifier: "my_page",
			Title:      "My Page",
		}
		checklistFunc = templating.BuildChecklist(templateContext)
	})

	When("rendering a checklist", func() {
		BeforeEach(func() {
			result = checklistFunc("my-list")
		})

		It("should produce the correct wiki-checklist element", func() {
			Expect(result).To(Equal(`<wiki-checklist list-name="my-list" page="my_page"></wiki-checklist>`))
		})
	})

	When("rendering a checklist for a different page identifier", func() {
		BeforeEach(func() {
			otherContext := templating.TemplateContext{
				Identifier: "other_page",
				Title:      "Other Page",
			}
			otherChecklistFunc := templating.BuildChecklist(otherContext)
			result = otherChecklistFunc("my-list")
		})

		It("should use the correct page identifier in the output", func() {
			Expect(result).To(Equal(`<wiki-checklist list-name="my-list" page="other_page"></wiki-checklist>`))
		})
	})

	When("list name contains special characters", func() {
		BeforeEach(func() {
			result = checklistFunc(`<script>alert("xss")</script>`)
		})

		It("should properly escape the list-name attribute", func() {
			Expect(result).NotTo(ContainSubstring("<script>"))
			Expect(result).To(ContainSubstring(`list-name="&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;"`))
		})
	})

	When("used in full template execution", func() {
		var (
			mockSite   *mockPageReader
			mockIndex  *mockFrontmatterIndex
			execResult []byte
			execErr    error
		)

		BeforeEach(func() {
			mockSite = &mockPageReader{
				pages: map[string]wikipage.FrontMatter{},
			}
			mockIndex = &mockFrontmatterIndex{
				index:  map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{},
			}

			templateString := `{{ Checklist "my-list" }}`
			frontmatter := wikipage.FrontMatter{
				identifierKey: "test_page",
				titleKey:      "Test Page",
			}

			execResult, execErr = templating.ExecuteTemplate(templateString, frontmatter, mockSite, mockIndex)
		})

		It("should not return an error", func() {
			Expect(execErr).NotTo(HaveOccurred())
		})

		It("should render the correct wiki-checklist element", func() {
			Expect(string(execResult)).To(Equal(`<wiki-checklist list-name="my-list" page="test_page"></wiki-checklist>`))
		})
	})

	Describe("when frontmatter has checklist items", func() {
		var result string

		BeforeEach(func() {
			templateContext = templating.TemplateContext{
				Identifier: "my_page_id",
				Map: map[string]any{
					"checklists": map[string]any{
						"todos": map[string]any{
							"items": []any{
								map[string]any{"text": "Buy milk", "checked": false},
								map[string]any{"text": "Walk the dog", "checked": true},
								map[string]any{"text": "Write tests", "checked": false},
							},
						},
					},
				},
			}
			checklistFunc = templating.BuildChecklist(templateContext)
			result = checklistFunc("todos")
		})

		It("should include fallback content with item text", func() {
			Expect(result).To(ContainSubstring("Buy milk"))
			Expect(result).To(ContainSubstring("Walk the dog"))
			Expect(result).To(ContainSubstring("Write tests"))
		})

		It("should show unchecked marker for unchecked items", func() {
			Expect(result).To(ContainSubstring("[ ] Buy milk"))
		})

		It("should show checked marker for checked items", func() {
			Expect(result).To(ContainSubstring("[x] Walk the dog"))
		})

		It("should not contain newlines that could break goldmark", func() {
			Expect(result).NotTo(ContainSubstring("\n"))
		})
	})

	Describe("when frontmatter has no checklist data", func() {
		var result string

		BeforeEach(func() {
			templateContext = templating.TemplateContext{
				Identifier: "my_page_id",
				Map:        map[string]any{},
			}
			checklistFunc = templating.BuildChecklist(templateContext)
			result = checklistFunc("todos")
		})

		It("should render empty element without fallback", func() {
			Expect(result).To(ContainSubstring(`<wiki-checklist`))
			Expect(result).To(ContainSubstring(`></wiki-checklist>`))
		})
	})
})

var _ = Describe("BuildBlog", func() {
	var (
		mockSite  *mockPageReader
		mockIndex *mockFrontmatterIndex
	)

	BeforeEach(func() {
		mockSite = &mockPageReader{
			pages: map[string]wikipage.FrontMatter{},
			markdown: map[string]string{
				"post_one":   "This is the content of post one with some interesting details.",
				"post_two":   "Second post content here.",
				"post_three": "Third post with a lot of content that should be truncated if it exceeds the limit.",
			},
		}
		mockIndex = &mockFrontmatterIndex{
			index: map[string]map[string][]wikipage.PageIdentifier{
				"blog.identifier": {
					"my-blog": {"post_one", "post_two", "post_three"},
				},
			},
			values: map[string]map[string]string{
				"post_one": {
					"title":               "First Post",
					"blog.identifier":     "my-blog",
					"blog.published-date": "2026-03-15",
				},
				"post_two": {
					"title":               "Second Post",
					"blog.identifier":     "my-blog",
					"blog.published-date": "2026-03-10",
					"blog.subtitle":       "A great subtitle",
				},
				"post_three": {
					"title":                 "Third Post",
					"blog.identifier":       "my-blog",
					"blog.published-date":   "2026-03-01",
					"blog.summary_markdown": "Custom summary for the blog list.",
				},
			},
		}
	})

	Describe("when rendering a blog with posts", func() {
		var result string

		BeforeEach(func() {
			ctx := templating.TemplateContext{
				Identifier: "blog_page",
				Title:      "My Blog",
			}
			blogFunc := templating.BuildBlog(ctx, mockIndex, mockSite)
			result = blogFunc("my-blog", 10)
		})

		It("should render a wiki-blog element", func() {
			Expect(result).To(ContainSubstring("<wiki-blog"))
			Expect(result).To(ContainSubstring("</wiki-blog>"))
		})

		It("should include the blog-id attribute", func() {
			Expect(result).To(ContainSubstring(`blog-id="my-blog"`))
		})

		It("should include the max-articles attribute", func() {
			Expect(result).To(ContainSubstring(`max-articles="10"`))
		})

		It("should include the page attribute", func() {
			Expect(result).To(ContainSubstring(`page="blog_page"`))
		})

		It("should include article elements for each post", func() {
			Expect(strings.Count(result, "blog-article")).To(Equal(3))
		})

		It("should include post titles as links", func() {
			Expect(result).To(ContainSubstring("First Post"))
			Expect(result).To(ContainSubstring("Second Post"))
			Expect(result).To(ContainSubstring("Third Post"))
		})

		It("should include published dates", func() {
			Expect(result).To(ContainSubstring("2026-03-15"))
			Expect(result).To(ContainSubstring("2026-03-10"))
		})

		It("should include subtitle when present", func() {
			Expect(result).To(ContainSubstring("A great subtitle"))
		})

		It("should use summary_markdown when present instead of content excerpt", func() {
			Expect(result).To(ContainSubstring("Custom summary for the blog list."))
		})

		It("should use content excerpt as fallback snippet", func() {
			Expect(result).To(ContainSubstring("This is the content of post one"))
		})
	})

	Describe("when snippet contains markdown syntax and newlines", func() {
		var result string

		BeforeEach(func() {
			mockSite.markdown["post_one"] = "# Heading\n\nSome **bold** text with [links](http://example.com).\n\nAnother paragraph."
			mockIndex.values["post_one"]["blog.summary_markdown"] = ""
			ctx := templating.TemplateContext{Identifier: "blog_page"}
			blogFunc := templating.BuildBlog(ctx, mockIndex, mockSite)
			result = blogFunc("my-blog", 10)
		})

		It("should strip markdown heading markers", func() {
			Expect(result).NotTo(ContainSubstring("# "))
		})

		It("should collapse newlines to single-line text", func() {
			Expect(result).NotTo(ContainSubstring("\n"))
		})

		It("should preserve the readable text content", func() {
			Expect(result).To(ContainSubstring("Heading"))
			Expect(result).To(ContainSubstring("Some"))
			Expect(result).To(ContainSubstring("text"))
		})
	})

	Describe("when rendering with external URL", func() {
		var result string

		BeforeEach(func() {
			mockIndex.values["post_one"]["blog.external_url"] = "https://example.com/post"
			ctx := templating.TemplateContext{Identifier: "blog_page"}
			blogFunc := templating.BuildBlog(ctx, mockIndex, mockSite)
			result = blogFunc("my-blog", 10)
		})

		It("should link title to external URL", func() {
			Expect(result).To(ContainSubstring(`href="https://example.com/post"`))
		})

		It("should include a wiki page link", func() {
			Expect(result).To(ContainSubstring(`class="wiki-link"`))
		})
	})

	Describe("when limiting results", func() {
		var result string

		BeforeEach(func() {
			ctx := templating.TemplateContext{Identifier: "blog_page"}
			blogFunc := templating.BuildBlog(ctx, mockIndex, mockSite)
			result = blogFunc("my-blog", 2)
		})

		It("should only include the limited number of articles", func() {
			Expect(strings.Count(result, "blog-article")).To(Equal(2))
		})
	})

	Describe("when no posts match", func() {
		var result string

		BeforeEach(func() {
			ctx := templating.TemplateContext{Identifier: "blog_page"}
			blogFunc := templating.BuildBlog(ctx, mockIndex, mockSite)
			result = blogFunc("nonexistent-blog", 10)
		})

		It("should render an empty wiki-blog element", func() {
			Expect(result).To(ContainSubstring("<wiki-blog"))
			Expect(result).NotTo(ContainSubstring("blog-article"))
		})
	})

	Describe("when hosting page has hide-new-post set", func() {
		var result string

		BeforeEach(func() {
			ctx := templating.TemplateContext{
				Identifier: "blog_page",
				Map: map[string]any{
					"blog": map[string]any{
						"hide-new-post": true,
					},
				},
			}
			blogFunc := templating.BuildBlog(ctx, mockIndex, mockSite)
			result = blogFunc("my-blog", 10)
		})

		It("should include the hide-new-post attribute", func() {
			Expect(result).To(ContainSubstring("hide-new-post"))
		})
	})

	Describe("when hosting page has hide-new-post set as string true", func() {
		var result string

		BeforeEach(func() {
			ctx := templating.TemplateContext{
				Identifier: "blog_page",
				Map: map[string]any{
					"blog": map[string]any{
						"hide-new-post": "true",
					},
				},
			}
			blogFunc := templating.BuildBlog(ctx, mockIndex, mockSite)
			result = blogFunc("my-blog", 10)
		})

		It("should include the hide-new-post attribute", func() {
			Expect(result).To(ContainSubstring("hide-new-post"))
		})
	})

	Describe("when hosting page does not have hide-new-post", func() {
		var result string

		BeforeEach(func() {
			ctx := templating.TemplateContext{Identifier: "blog_page"}
			blogFunc := templating.BuildBlog(ctx, mockIndex, mockSite)
			result = blogFunc("my-blog", 10)
		})

		It("should not include the hide-new-post attribute", func() {
			Expect(result).NotTo(ContainSubstring("hide-new-post"))
		})
	})
})

var _ = Describe("ValidateTemplate", func() {
	It("should return nil for valid markdown with no template actions", func() {
		Expect(templating.ValidateTemplate("# Hello\n\nSome plain **markdown**.")).To(BeNil())
	})

	It("should return nil for valid use of a known macro", func() {
		Expect(templating.ValidateTemplate(`{{ Checklist "todos" }}`)).To(BeNil())
	})

	It("should return nil for all registered macros", func() {
		Expect(templating.ValidateTemplate(
			`{{ Checklist "list" }} {{ LinkTo "page" }} {{ IsContainer "p" }} {{ ShowInventoryContentsOf "c" }} {{ FindBy "key" "val" }} {{ FindByPrefix "key" "prefix" }} {{ FindByKeyExistence "key" }}`,
		)).To(BeNil())
	})

	It("should return an error for an unknown macro", func() {
		err := templating.ValidateTemplate(`{{ UnknownMacro "arg" }}`)
		Expect(err).NotTo(BeNil())
		Expect(err.Error()).To(ContainSubstring(`"UnknownMacro"`))
		Expect(err.Error()).To(ContainSubstring("available macros"))
	})

	It("should include position info in the error message", func() {
		err := templating.ValidateTemplate("line one\n{{ BadMacro }}")
		Expect(err).NotTo(BeNil())
		Expect(err.Error()).To(ContainSubstring("line 2"))
	})

	It("should suggest the correct macro name for a case mismatch", func() {
		// CheckList vs Checklist — the motivating example from the issue
		err := templating.ValidateTemplate(`{{ CheckList "todos" }}`)
		Expect(err).NotTo(BeNil())
		Expect(err.Error()).To(ContainSubstring(`"CheckList"`))
		Expect(err.Error()).To(ContainSubstring(`"Checklist"`))
	})

	It("should return an error for other template syntax errors", func() {
		err := templating.ValidateTemplate("{{ .Unclosed")
		Expect(err).NotTo(BeNil())
		Expect(err.Error()).To(ContainSubstring("invalid template syntax"))
	})
})

var _ = Describe("BuildGoogleTasksConnect", func() {
	When("invoked", func() {
		var rendered string

		BeforeEach(func() {
			fn := templating.BuildGoogleTasksConnect(templating.TemplateContext{Identifier: "alice_profile"})
			rendered = fn()
		})

		It("should render the google-tasks-connect custom element", func() {
			Expect(rendered).To(ContainSubstring("<google-tasks-connect"))
		})

		It("should not emit a profile-id attribute (the server derives the profile from the caller's identity)", func() {
			Expect(rendered).NotTo(ContainSubstring("profile-id"))
		})

		It("should close the element", func() {
			Expect(rendered).To(ContainSubstring("</google-tasks-connect>"))
		})
	})
})

var _ = Describe("BuildGoogleMapsEmbed", func() {
	const validMapsURL = "https://www.google.com/maps/embed?pb=!1m18!1m12!1m3"

	var fn func(string) string

	BeforeEach(func() {
		fn = templating.BuildGoogleMapsEmbed(templating.TemplateContext{Identifier: "test_page"})
	})

	When("called with a valid Google Maps embed URL", func() {
		var rendered string

		BeforeEach(func() {
			rendered = fn(validMapsURL)
		})

		It("should render an iframe element", func() {
			Expect(rendered).To(ContainSubstring("<iframe"))
		})

		It("should include the src attribute with the provided URL", func() {
			Expect(rendered).To(ContainSubstring(`src="` + validMapsURL))
		})

		It("should include allowfullscreen", func() {
			Expect(rendered).To(ContainSubstring("allowfullscreen"))
		})

		It("should include loading=lazy", func() {
			Expect(rendered).To(ContainSubstring(`loading="lazy"`))
		})

		It("should include referrerpolicy", func() {
			Expect(rendered).To(ContainSubstring("referrerpolicy="))
		})

		It("should wrap the iframe in a map-embed div", func() {
			Expect(rendered).To(ContainSubstring(`class="map-embed"`))
		})
	})

	When("called with an empty string", func() {
		It("should render an error placeholder", func() {
			rendered := fn("")
			Expect(rendered).NotTo(ContainSubstring("<iframe"))
			Expect(rendered).To(ContainSubstring("map-embed-error"))
		})
	})

	When("called with a non-Google-Maps URL", func() {
		It("should render an error placeholder instead of an iframe", func() {
			rendered := fn("https://evil.example.com/embed?foo=bar")
			Expect(rendered).NotTo(ContainSubstring("<iframe"))
			Expect(rendered).To(ContainSubstring("map-embed-error"))
		})
	})

	When("called with a URL that has the correct prefix but extra path components", func() {
		It("should render an iframe (prefix check passes)", func() {
			rendered := fn("https://www.google.com/maps/embed?pb=abc&zoom=12")
			Expect(rendered).To(ContainSubstring("<iframe"))
			Expect(rendered).To(ContainSubstring("https://www.google.com/maps/embed"))
		})
	})
})

var _ = Describe(" templating artifact-fence choke points", func() {
	// Lang programs may contain {{ }} — both choke points must strip the
	// ```wiki-page-app fence BEFORE template parsing/execution, and the
	// program must never appear in rendered output (removal, not bypass).
	const artifactFence = "```wiki-page-app\n@Card {\n  Text [\"{{ .Identifier }}\"]\n}\n```"

	Describe("when ValidateTemplate sees a page with an artifact fence", func() {
		It("should accept a fence whose program contains Go-template-breaking syntax", func() {
			md := "# Page\n\n" + artifactFence + "\n\nSome prose.\n"
			Expect(templating.ValidateTemplate(md)).To(BeNil())
		})

		It("should still reject template errors in the prose remainder", func() {
			md := "```wiki-page-app\n@Card {}\n```\n\n{{ UnknownMacro }}\n"
			err := templating.ValidateTemplate(md)
			Expect(err).NotTo(BeNil())
			Expect(err.Error()).To(ContainSubstring("UnknownMacro"))
		})
	})

	Describe("when ExecuteTemplate sees a page with an artifact fence", func() {
		var (
			mockSite  *mockPageReader
			mockIndex *mockFrontmatterIndex
		)

		BeforeEach(func() {
			mockSite = &mockPageReader{pages: map[string]wikipage.FrontMatter{}}
			mockIndex = &mockFrontmatterIndex{
				index:  map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{},
			}
		})

		It("should execute prose around the fence and never emit the program", func() {
			md := "Before {{ .Identifier }}.\n\n" + artifactFence + "\n\nAfter.\n"
			out, err := templating.ExecuteTemplate(md, wikipage.FrontMatter{"identifier": "test_page"}, mockSite, mockIndex)
			Expect(err).To(BeNil())
			outStr := string(out)
			Expect(outStr).To(ContainSubstring("Before test_page."))
			Expect(outStr).To(ContainSubstring("After."))
			// Removal, not bypass: the program never renders as prose.
			Expect(outStr).NotTo(ContainSubstring("wiki-page-app"))
			Expect(outStr).NotTo(ContainSubstring("@Card"))
		})

		It("should keep ordinary fenced code blocks in execution", func() {
			md := "```go\nfmt.Println()\n```\n\nplain prose with {{ .Identifier }}\n"
			out, err := templating.ExecuteTemplate(md, wikipage.FrontMatter{"identifier": "p"}, mockSite, mockIndex)
			Expect(err).To(BeNil())
			Expect(string(out)).To(ContainSubstring("fmt.Println()"))
			Expect(string(out)).To(ContainSubstring("plain prose with p"))
		})
	})

	Describe("when templates generate or interpolate inline openui fences", func() {
		var (
			mockSite  *mockPageReader
			mockIndex *mockFrontmatterIndex
			fm        wikipage.FrontMatter
		)

		BeforeEach(func() {
			mockSite = &mockPageReader{pages: map[string]wikipage.FrontMatter{}}
			mockIndex = &mockFrontmatterIndex{
				index:  map[string]map[string][]wikipage.PageIdentifier{},
				values: map[string]map[string]string{},
			}
			fm = wikipage.FrontMatter{
				"identifier": "pantry_inventory",
				"pantry": map[string]any{
					"items": []any{
						map[string]any{"name": "Olive oil", "status": "out"},
						map[string]any{"name": "Tempeh", "status": "in_stock"},
					},
				},
			}
		})

		Describe("when a literal openui fence sits inside a range loop", func() {
			const md = "{{ range .Map.pantry.items }}\n### {{ .name }}\n```openui\nroot = Row([\n  {{ if eq .status \"out\" }}Button(\"Restocked\", @ToAssistant({{ printf \"%q\" .name }})){{ else }}Button(\"Mark Out\", @ToAssistant({{ printf \"%q\" .name }})){{ end }}\n])\n```\n{{ end }}\n"

			var (
				validateErr error
				out         []byte
				execErr     error
			)

			BeforeEach(func() {
				validateErr = templating.ValidateTemplate(md)
				out, execErr = templating.ExecuteTemplate(md, fm, mockSite, mockIndex)
			})

			It("should pass template validation", func() {
				Expect(validateErr).NotTo(HaveOccurred())
			})

			It("should execute without error", func() {
				Expect(execErr).NotTo(HaveOccurred())
			})

			It("should expand Go template directives inside each emitted openui fence", func() {
				outStr := string(out)
				Expect(outStr).To(ContainSubstring(`Button("Restocked", @ToAssistant("Olive oil"))`))
				Expect(outStr).To(ContainSubstring(`Button("Mark Out", @ToAssistant("Tempeh"))`))
				Expect(outStr).NotTo(ContainSubstring("{{"))
			})
		})

		Describe("when a template emits an openui fence dynamically via string literal", func() {
			const md = "{{ range .Map.pantry.items }}\n{{ \"```openui\" }}\nroot = Text({{ printf \"%q\" .name }})\n{{ \"```\" }}\n{{ end }}\n"

			var (
				out     []byte
				execErr error
			)

			BeforeEach(func() {
				out, execErr = templating.ExecuteTemplate(md, fm, mockSite, mockIndex)
			})

			It("should execute without error", func() {
				Expect(execErr).NotTo(HaveOccurred())
			})

			It("should emit extractable openui fences for each item", func() {
				fences, _ := wikipage.ExtractInlinePageAppFences(string(out))
				Expect(fences).To(Equal([]string{
					`root = Text("Olive oil")`,
					`root = Text("Tempeh")`,
				}))
			})
		})

		Describe("when an inline openui fence uses MicButton's {{transcript}} token", func() {
			const md = "```openui\nmic = MicButton(\"Speak\", \"Log on {{ .Identifier }}: {{transcript}}\")\nroot = Card(\"Voice\", mic)\n```\n"

			var (
				validateErr error
				out         []byte
				execErr     error
			)

			BeforeEach(func() {
				validateErr = templating.ValidateTemplate(md)
				out, execErr = templating.ExecuteTemplate(md, fm, mockSite, mockIndex)
			})

			It("should pass template validation without choking on {{transcript}}", func() {
				Expect(validateErr).NotTo(HaveOccurred())
			})

			It("should execute without error", func() {
				Expect(execErr).NotTo(HaveOccurred())
			})

			It("should expand Go expressions while preserving literal {{transcript}}", func() {
				Expect(string(out)).To(ContainSubstring(`Log on pantry_inventory: {{transcript}}`))
			})
		})
	})
})
