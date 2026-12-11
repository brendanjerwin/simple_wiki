package lazy

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/brendanjerwin/simple_wiki/wikiidentifiers"
	"github.com/pelletier/go-toml/v2"
)

// IdentifierMungingMigration ensures identifier values are munged.
type IdentifierMungingMigration struct{}

func NewIdentifierMungingMigration() *IdentifierMungingMigration {
	return &IdentifierMungingMigration{}
}

func (*IdentifierMungingMigration) SupportedTypes() []FrontmatterType {
	return []FrontmatterType{FrontmatterTOML}
}

func (*IdentifierMungingMigration) AppliesTo(content []byte) bool {
	fm := extractTOMLFrontmatterBytes(content)
	if len(fm) == 0 || !bytes.Contains(fm, identifierKeyBytes) {
		return false
	}

	if line, found, ambiguous := extractTopLevelKeyLine(fm, identifierKeyBytes); !ambiguous {
		if !found {
			return false
		}
		var lineData map[string]any
		if err := toml.Unmarshal(line, &lineData); err == nil {
			identifier, ok := lineData[identifierFieldKey].(string)
			if !ok {
				return false
			}
			munged, mungeErr := wikiidentifiers.MungeIdentifier(identifier)
			if mungeErr != nil || identifier == munged {
				return false
			}
		}
	}

	return appliesIdentifierMungingFull(fm)
}

func appliesIdentifierMungingFull(fm []byte) bool {
	var data map[string]any
	if err := toml.Unmarshal(fm, &data); err != nil {
		return false
	}

	identifier, ok := data[identifierFieldKey].(string)
	if !ok {
		return false
	}

	munged, err := wikiidentifiers.MungeIdentifier(identifier)
	if err != nil {
		return false
	}
	return identifier != munged
}

func (*IdentifierMungingMigration) Apply(content []byte) ([]byte, error) {
	// Extract frontmatter and body using existing helper
	parts := splitTOMLContent(content)
	if len(parts) != tomlDelimiterLength {
		return content, nil // Invalid format, return unchanged
	}

	frontmatter := parts[1]
	body := parts[2]

	// Parse TOML
	var data map[string]any
	if err := toml.Unmarshal([]byte(frontmatter), &data); err != nil {
		return content, err
	}

	// Check if identifier exists
	identifier, ok := data[identifierFieldKey].(string)
	if !ok {
		return content, nil // No identifier field
	}

	// Munge the identifier value
	munged, err := wikiidentifiers.MungeIdentifier(identifier)
	if err != nil {
		return content, fmt.Errorf("cannot munge identifier %q: %w", identifier, err)
	}
	if identifier == munged {
		return content, nil // Already munged
	}

	// Update the identifier value
	data[identifierFieldKey] = munged

	// Marshal back to TOML
	newFrontmatterBytes, err := toml.Marshal(data)
	if err != nil {
		return content, err
	}

	// Reconstruct the full content
	newFrontmatter := strings.TrimSpace(string(newFrontmatterBytes))
	result := "+++\n" + newFrontmatter + "\n+++\n" + body
	return []byte(result), nil
}
