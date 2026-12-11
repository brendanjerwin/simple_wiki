//revive:disable:dot-imports
package lazy_test

import (
	"fmt"
	"strings"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/migrations/lazy"
)

func buildLargeCanonicalTOMLPage(numItems int) []byte {
	var b strings.Builder
	b.WriteString("+++\n")
	b.WriteString("identifier = 'pantry_bench'\n")
	b.WriteString("title = 'Pantry Inventory'\n")
	b.WriteString("tags = ['pantry', 'kitchen']\n\n")
	b.WriteString("[pantry]\n")
	b.WriteString("last_checked = '2026-12-01'\n")
	for i := range numItems {
		b.WriteString("\n[[pantry.items]]\n")
		b.WriteString(fmt.Sprintf("id = 'item-%04d'\n", i))
		b.WriteString(fmt.Sprintf("name = 'Pantry Item %d'\n", i))
		b.WriteString("status = 'in_stock'\n")
		b.WriteString(fmt.Sprintf("qty = %d\n", i%5+1))
	}
	b.WriteString("\n[wiki]\n[wiki.page_app]\nlang = 'openui-lang'\nversion = 1\n")
	b.WriteString("+++\n\n# Pantry Inventory\n")
	return []byte(b.String())
}

var _ = Describe("TOML migration AppliesTo edge cases and fast paths", func() {
	Describe("IdentifierMungingMigration edge cases", func() {
		var migration *lazy.IdentifierMungingMigration

		BeforeEach(func() {
			migration = lazy.NewIdentifierMungingMigration()
		})

		When("identifier is only inside a nested table and not at top level", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\ntitle = 'Test'\n\n[nested]\nidentifier = 'UnmungedValue'\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should not apply", func() {
				Expect(applies).To(BeFalse())
			})
		})

		When("identifier is a quoted top-level key with an unmunged value", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\n\"identifier\" = 'UnmungedValue'\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should apply", func() {
				Expect(applies).To(BeTrue())
			})
		})

		When("a multiline triple-quoted string appears before an unmunged identifier", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\ndesc = \"\"\"\n[not_a_table]\nline 2\n\"\"\"\nidentifier = 'UnmungedValue'\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should apply", func() {
				Expect(applies).To(BeTrue())
			})
		})

		When("identifier appears after a multiline nested array without commas", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\nmatrix = [\n  [1]\n]\nidentifier = 'UnmungedValue'\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should detect the unmunged identifier", func() {
				Expect(applies).To(BeTrue())
			})
		})

		When("identifier appears only in a comment", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\n# identifier = 'UnmungedValue'\ntitle = 'Hello'\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should not apply", func() {
				Expect(applies).To(BeFalse())
			})
		})

		When("identifier is unmunged but later TOML is malformed", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\nidentifier = 'UnmungedValue'\nbroken = \"unclosed\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should not apply", func() {
				Expect(applies).To(BeFalse())
			})
		})

		When("identifier is nested after a multiline array containing sub-arrays", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\nmatrix = [\n  [1, 2],\n  [3, 4],\n]\nidentifier = 'UnmungedValue'\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should apply", func() {
				Expect(applies).To(BeTrue())
			})
		})
	})

	Describe("InventoryContainerMungingMigration edge cases", func() {
		var migration *lazy.InventoryContainerMungingMigration

		BeforeEach(func() {
			migration = lazy.NewInventoryContainerMungingMigration()
		})

		When("inventory.container is defined via an inline table with an unmunged value", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\ninventory = { container = 'GarageShelf' }\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should apply", func() {
				Expect(applies).To(BeTrue())
			})
		})

		When("inventory.container is defined via a quoted table header with an unmunged value", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\n[\"inventory\"]\ncontainer = 'GarageShelf'\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should apply", func() {
				Expect(applies).To(BeTrue())
			})
		})

		When("container key exists only in a different table", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\ntitle = 'inventory notes'\n\n[other]\ncontainer = 'UnmungedBox'\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should not apply", func() {
				Expect(applies).To(BeFalse())
			})
		})

		When("inventory.container appears after a multiline nested array without commas", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\n[inventory]\nmatrix = [\n  [1]\n]\ncontainer = 'GarageShelf'\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should detect the unmunged inventory container", func() {
				Expect(applies).To(BeTrue())
			})
		})

		When("inventory table header is commented out", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\n# [inventory]\ncontainer = 'GarageShelf'\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should not apply", func() {
				Expect(applies).To(BeFalse())
			})
		})

		When("inventory.container is unmunged but later TOML is malformed", func() {
			var applies bool

			BeforeEach(func() {
				content := []byte("+++\n[inventory]\ncontainer = 'GarageShelf'\nbroken = \"unclosed\n+++\nbody\n")
				applies = migration.AppliesTo(content)
			})

			It("should not apply", func() {
				Expect(applies).To(BeFalse())
			})
		})
	})

	Describe("DefaultApplicator allocation ceiling on canonical pages", func() {
		var (
			applicator *lazy.DefaultApplicator
			content    []byte
			result     []byte
			err        error
			allocs     float64
		)

		BeforeEach(func() {
			applicator = lazy.NewApplicator()
			content = buildLargeCanonicalTOMLPage(200)
			result, err = applicator.ApplyMigrations(content)
			allocs = testing.AllocsPerRun(5, func() {
				if _, runErr := applicator.ApplyMigrations(content); runErr != nil {
					Fail(runErr.Error())
				}
			})
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return canonical content unchanged", func() {
			Expect(result).To(Equal(content))
		})

		It("should keep allocations minimal on canonical pages", func() {
			Expect(allocs).To(BeNumerically("<", 50))
		})
	})
})
