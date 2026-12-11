package lazy

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/brendanjerwin/simple_wiki/wikiidentifiers"
	"github.com/pelletier/go-toml/v2"
)

// InventoryContainerMungingMigration ensures inventory.container values are munged.
type InventoryContainerMungingMigration struct{}

func NewInventoryContainerMungingMigration() *InventoryContainerMungingMigration {
	return &InventoryContainerMungingMigration{}
}

func (*InventoryContainerMungingMigration) SupportedTypes() []FrontmatterType {
	return []FrontmatterType{FrontmatterTOML}
}

func (*InventoryContainerMungingMigration) AppliesTo(content []byte) bool {
	fm := extractTOMLFrontmatterBytes(content)
	if len(fm) == 0 || !bytes.Contains(fm, inventoryKeyBytes) || !bytes.Contains(fm, containerKeyBytes) {
		return false
	}

	if line, found, ambiguous := extractTableKeyLine(fm, inventoryKeyBytes, containerKeyBytes); !ambiguous {
		if !found {
			return false
		}
		var lineData map[string]any
		if err := toml.Unmarshal(line, &lineData); err == nil {
			container, ok := lineData[containerFieldKey].(string)
			if !ok {
				return false
			}
			munged, mungeErr := wikiidentifiers.MungeIdentifier(container)
			if mungeErr != nil || container == munged {
				return false
			}
		}
	}

	return appliesInventoryContainerMungingFull(fm)
}

func appliesInventoryContainerMungingFull(fm []byte) bool {
	var data map[string]any
	if err := toml.Unmarshal(fm, &data); err != nil {
		return false
	}

	inventory, ok := data[inventoryFieldKey].(map[string]any)
	if !ok {
		return false
	}

	container, ok := inventory[containerFieldKey].(string)
	if !ok {
		return false
	}

	munged, err := wikiidentifiers.MungeIdentifier(container)
	if err != nil {
		return false
	}
	return container != munged
}

func (*InventoryContainerMungingMigration) Apply(content []byte) ([]byte, error) {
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

	// Check if inventory.container exists
	inventory, ok := data[inventoryFieldKey].(map[string]any)
	if !ok {
		return content, nil // No inventory section
	}

	container, ok := inventory[containerFieldKey].(string)
	if !ok {
		return content, nil // No container field
	}

	// Munge the container value
	munged, err := wikiidentifiers.MungeIdentifier(container)
	if err != nil {
		return content, fmt.Errorf("cannot munge container %q: %w", container, err)
	}
	if container == munged {
		return content, nil // Already munged
	}

	// Update the container value
	inventory[containerFieldKey] = munged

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
