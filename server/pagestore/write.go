package pagestore

import (
	"fmt"

	"github.com/brendanjerwin/simple_wiki/wikipage"
)

// WriteFrontMatter atomically reads the page's current markdown body,
// combines it with fm, and writes the result back under the page's lock.
// The identity parameter is used for history attribution.
// Side effects beyond bytes-on-disk (indexing, scheduling) are NOT
// performed here — those are the caller's responsibility.
func (s *Store) WriteFrontMatter(id wikipage.PageIdentifier, fm wikipage.FrontMatter, identity wikipage.Identity) error {
	return s.ModifyOrCreatePage(string(id), identity, "write_frontmatter", func(currentText string) (string, error) {
		p := &wikipage.Page{Text: currentText}
		md, err := p.GetMarkdown()
		if err != nil {
			return "", fmt.Errorf("failed to parse markdown for frontmatter write: %w", err)
		}
		return wikipage.CombineFrontMatterAndMarkdown(fm, md)
	})
}

// WriteMarkdown atomically reads the page's current frontmatter, combines
// it with md, and writes the result back under the page's lock.
// The identity parameter is used for history attribution.
func (s *Store) WriteMarkdown(id wikipage.PageIdentifier, md wikipage.Markdown, identity wikipage.Identity) error {
	return s.ModifyOrCreatePage(string(id), identity, "write_markdown", func(currentText string) (string, error) {
		p := &wikipage.Page{Text: currentText}
		currentFM, err := p.GetFrontMatter()
		if err != nil {
			return "", fmt.Errorf("failed to parse frontmatter for markdown write: %w", err)
		}
		return wikipage.CombineFrontMatterAndMarkdown(currentFM, md)
	})
}

// ModifyMarkdown atomically reads both the frontmatter and markdown sections,
// calls fn with them, and writes the returned markdown back while preserving
// the existing frontmatter. The full read-modify-write is held under the page's
// lock. Frontmatter is passed to fn so callers can compute a whole-page hash
// covering both sections for optimistic concurrency control.
// The identity parameter is used for history attribution.
func (s *Store) ModifyMarkdown(id wikipage.PageIdentifier, fn func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.Markdown, error), identity wikipage.Identity) error {
	return s.ModifyOrCreatePage(string(id), identity, "modify_markdown", func(currentText string) (string, error) {
		p := &wikipage.Page{Text: currentText}

		currentFM, err := p.GetFrontMatter()
		if err != nil {
			return "", fmt.Errorf("failed to parse frontmatter for markdown modification: %w", err)
		}

		currentMD, err := p.GetMarkdown()
		if err != nil {
			return "", fmt.Errorf("failed to parse markdown for modification: %w", err)
		}

		newMD, err := fn(currentFM, currentMD)
		if err != nil {
			return "", err
		}

		return wikipage.CombineFrontMatterAndMarkdown(currentFM, newMD)
	})
}

// ModifyFrontMatterAndMarkdown atomically reads both page sections, calls fn,
// and writes both returned sections under the page lock.
// The identity parameter is used for history attribution.
func (s *Store) ModifyFrontMatterAndMarkdown(id wikipage.PageIdentifier, fn func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error), identity wikipage.Identity) error {
	return s.ModifyOrCreatePage(string(id), identity, "modify_fm_md", buildFrontMatterAndMarkdownModifier(fn))
}

// ModifyExistingFrontMatterAndMarkdown atomically reads both page sections,
// calls fn, and writes both returned sections under the page lock. Returns
// os.ErrNotExist without creating the page when it does not exist on disk.
func (s *Store) ModifyExistingFrontMatterAndMarkdown(id wikipage.PageIdentifier, fn func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error), identity wikipage.Identity) error {
	return s.ModifyExistingPage(string(id), identity, "modify_fm_md", buildFrontMatterAndMarkdownModifier(fn))
}

func buildFrontMatterAndMarkdownModifier(fn func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error)) func(string) (string, error) {
	return func(currentText string) (string, error) {
		p := &wikipage.Page{Text: currentText}

		currentFM, err := p.GetFrontMatter()
		if err != nil {
			return "", fmt.Errorf("failed to parse frontmatter for page modification: %w", err)
		}
		currentMD, err := p.GetMarkdown()
		if err != nil {
			return "", fmt.Errorf("failed to parse markdown for page modification: %w", err)
		}

		newFM, newMD, err := fn(currentFM, currentMD)
		if err != nil {
			return "", err
		}
		return wikipage.CombineFrontMatterAndMarkdown(newFM, newMD)
	}
}
