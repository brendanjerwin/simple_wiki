//revive:disable:dot-imports
package pagestore_test

import (
	"errors"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/brendanjerwin/simple_wiki/server/pagestore"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

var _ = Describe("Store.SubscribePageChanges", func() {
	var (
		tempDir string
		store   *pagestore.Store
		events  []wikipage.PageIdentifier
		unsub   func()
	)

	BeforeEach(func() {
		var err error
		tempDir, err = os.MkdirTemp("", "pagestore-change-listener-*")
		Expect(err).NotTo(HaveOccurred())
		store = pagestore.NewStore(tempDir)
		events = nil
		unsub = store.SubscribePageChanges(func(page wikipage.PageIdentifier) {
			events = append(events, page)
		})
	})

	AfterEach(func() {
		unsub()
		Expect(os.RemoveAll(tempDir)).To(Succeed())
	})

	When("a page is created and modified", func() {
		BeforeEach(func() {
			err := store.ModifyOrCreatePage("test_page", wikipage.AnonymousIdentity, "test", func(_ string) (string, error) {
				return "+++\nidentifier = \"test_page\"\n+++\n# Hello\n", nil
			})
			Expect(err).NotTo(HaveOccurred())
		})

		It("should notify listeners with the page identifier", func() {
			Expect(events).To(Equal([]wikipage.PageIdentifier{"test_page"}))
		})

		When("a subsequent write leaves the content unchanged", func() {
			BeforeEach(func() {
				events = nil
				err := store.ModifyExistingPage("test_page", wikipage.AnonymousIdentity, "test", func(cur string) (string, error) {
					return cur, nil
				})
				Expect(err).NotTo(HaveOccurred())
			})

			It("should not emit a redundant notification", func() {
				Expect(events).To(BeEmpty())
			})
		})

		When("a modifier returns an error", func() {
			BeforeEach(func() {
				events = nil
				err := store.ModifyExistingPage("test_page", wikipage.AnonymousIdentity, "test", func(_ string) (string, error) {
					return "", errors.New("boom")
				})
				Expect(err).To(MatchError("boom"))
			})

			It("should not notify listeners", func() {
				Expect(events).To(BeEmpty())
			})
		})

		When("the page is soft-deleted and restored", func() {
			BeforeEach(func() {
				events = nil
				Expect(store.SoftDeletePage("test_page", wikipage.AnonymousIdentity)).To(Succeed())
				entries, err := store.ListTrash()
				Expect(err).NotTo(HaveOccurred())
				Expect(entries).To(HaveLen(1))
				Expect(store.RestorePage(entries[0].TrashID)).To(Succeed())
			})

			It("should notify listeners on both delete and restore", func() {
				Expect(events).To(Equal([]wikipage.PageIdentifier{"test_page", "test_page"}))
			})
		})

		When("the listener unsubscribes", func() {
			BeforeEach(func() {
				events = nil
				unsub()
				err := store.ModifyOrCreatePage("test_page", wikipage.AnonymousIdentity, "test", func(_ string) (string, error) {
					return "+++\nidentifier = \"test_page\"\n+++\n# Changed\n", nil
				})
				Expect(err).NotTo(HaveOccurred())
			})

			It("should stop receiving notifications", func() {
				Expect(events).To(BeEmpty())
			})
		})
	})

	When("a listener reads the page inside the callback", func() {
		var readBack string

		BeforeEach(func() {
			unsub()
			readBack = ""
			unsub = store.SubscribePageChanges(func(page wikipage.PageIdentifier) {
				p, err := store.ReadPage(page)
				Expect(err).NotTo(HaveOccurred())
				readBack = p.Text
			})
			err := store.ModifyOrCreatePage("reentrant_page", wikipage.AnonymousIdentity, "test", func(_ string) (string, error) {
				return "+++\nidentifier = \"reentrant_page\"\n+++\n# Reentrant\n", nil
			})
			Expect(err).NotTo(HaveOccurred())
		})

		It("should read the updated content without deadlocking", func() {
			Expect(readBack).To(ContainSubstring("# Reentrant"))
		})
	})
})
