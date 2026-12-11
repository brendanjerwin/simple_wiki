//revive:disable:dot-imports
package v1_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc/codes"

	"google.golang.org/protobuf/types/known/structpb"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/wikipage"
)

// mustStruct builds a structpb.Struct, failing the test on error.
func mustStruct(m map[string]any) *structpb.Struct {
	st, err := structpb.NewStruct(m)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return st
}

const pageAppCounterProgram = "$counter = 0\nroot = Card(\"Counter\", Stack([\n  Text(\"count: \" + $counter),\n]))\n"

func pageAppStampsFromFM(fm wikipage.FrontMatter) map[string]any {
	wiki, ok := fm["wiki"].(map[string]any)
	ExpectWithOffset(1, ok).To(BeTrue())
	pageApp, ok := wiki["page_app"].(map[string]any)
	ExpectWithOffset(1, ok).To(BeTrue())
	return pageApp
}

// wikiLibraryVersionPattern extracts the client library's WIKI_LIBRARY_VERSION
// literal so the Go stamp and the shipped JS library cannot silently drift.
var wikiLibraryVersionPattern = regexp.MustCompile(`WIKI_LIBRARY_VERSION\s*=\s*'([^']+)'`)

// clientLibrarySourcePath locates the bundled client library source from this
// package's directory (go test runs with the working directory set to it).
const clientLibrarySourcePath = "../../../../static/js/openui-lang/library.ts"

// readClientWikiLibraryVersion reads the version the bundled client library
// reports. The two literals live in different languages, so a test is the only
// place their agreement can be enforced.
func readClientWikiLibraryVersion() (string, error) {
	source, err := os.ReadFile(clientLibrarySourcePath)
	if err != nil {
		return "", fmt.Errorf("read client library source: %w", err)
	}
	matches := wikiLibraryVersionPattern.FindStringSubmatch(string(source))
	if len(matches) < 2 {
		return "", errors.New("no WIKI_LIBRARY_VERSION literal in client library source")
	}
	return matches[1], nil
}

var _ = Describe("PageAppService", func() {
	var (
		ctx    context.Context
		mock   *MockPageReaderMutator
		server *v1.Server
	)

	BeforeEach(func() {
		ctx = context.Background()
		mock = &MockPageReaderMutator{
			Frontmatter: wikipage.FrontMatter{"identifier": "app-page"},
			Markdown:    wikipage.Markdown("# My notes\n\nBody prose.\n"),
		}
		server = mustNewServer(mock, nil, nil)
	})

	Describe("GetPageApp", func() {
		When("the page has no page app", func() {
			var err error

			BeforeEach(func() {
				_, err = server.GetPageApp(ctx, &apiv1.GetPageAppRequest{Page: "app-page"})
			})

			It("should return NotFound", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.NotFound, ""))
			})
		})

		When("the page is empty input", func() {
			var err error

			BeforeEach(func() {
				_, err = server.GetPageApp(ctx, &apiv1.GetPageAppRequest{})
			})

			It("should return InvalidArgument", func() {
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, ""))
			})
		})
	})

	Describe("SetPageApp", func() {
		When("writing a valid program to a page without one", func() {
			var (
				resp *apiv1.SetPageAppResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.SetPageApp(ctx, &apiv1.SetPageAppRequest{
					Page:   "app-page",
					Source: pageAppCounterProgram,
				})
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should stamp version 1 and a hash", func() {
				Expect(resp.GetVersion()).To(Equal(int64(1)))
				Expect(resp.GetVersionHash()).To(HavePrefix("sha256:"))
				Expect(resp.GetLibrary()).To(Equal("wiki-core@10"))
			})

			It("should write the fence into the markdown body, preserving prose", func() {
				Expect(string(mock.Markdown)).To(ContainSubstring(wikipage.PageAppFenceOpen))
				Expect(string(mock.Markdown)).To(ContainSubstring("```" + "wiki-page-app"))
				Expect(string(mock.Markdown)).To(ContainSubstring("# My notes"))
				Expect(string(mock.Markdown)).To(ContainSubstring("Body prose."))
			})

			It("should stamp wiki.page_app frontmatter", func() {
				stamps := pageAppStampsFromFM(mock.Frontmatter)
				Expect(stamps["lang"]).To(Equal("openui-lang"))
				Expect(stamps["version"]).To(Equal(int64(1)))
				Expect(stamps["library"]).To(Equal("wiki-core@10"))
				Expect(stamps["version_hash"]).To(Equal(resp.GetVersionHash()))
			})
		})

		When("writing a program with Go-template-breaking syntax", func() {
			var err error

			BeforeEach(func() {
				_, err = server.SetPageApp(ctx, &apiv1.SetPageAppRequest{
					Page:   "app-page",
					Source: "root = Text(\"{{ .Identifier }}\")\n",
				})
			})

			It("should succeed (the fence never reaches Go template parsing)", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("the program is a gross violation", func() {
			It("should reject an empty source", func() {
				_, err := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{Page: "app-page", Source: "  \n"})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, ""))
			})

			It("should reject a program without a root statement", func() {
				_, err := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{
					Page:   "app-page",
					Source: "label = Text(\"no root here\")\n",
				})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, ""))
			})

			It("should reject an oversized program", func() {
				big := "root = Text(\"" + strings.Repeat("x", 1<<17) + "\")\n"
				_, err := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{Page: "app-page", Source: big})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, ""))
			})

			It("should reject a program containing its own fence terminator", func() {
				_, err := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{
					Page:   "app-page",
					Source: "root = Text(\"```\")\n",
				})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.InvalidArgument, ""))
			})
		})

		When("OCC conflict", func() {
			var firstHash string

			BeforeEach(func() {
				resp, err := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{Page: "app-page", Source: pageAppCounterProgram})
				Expect(err).NotTo(HaveOccurred())
				firstHash = resp.GetVersionHash()
			})

			It("should reject a stale expected hash with Aborted", func() {
				_, err := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{
					Page:                "app-page",
					Source:              "root = Text(\"v2\")\n",
					ExpectedVersionHash: "sha256:stale",
				})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.Aborted, ""))
			})

			It("should accept the current hash and bump the version", func() {
				resp, err := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{
					Page:                "app-page",
					Source:              "root = Text(\"v2\")\n",
					ExpectedVersionHash: firstHash,
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(resp.GetVersion()).To(Equal(int64(2)))
			})
		})
	})

	Describe("ClearPageApp", func() {
		When("the page has a page app", func() {
			BeforeEach(func() {
				_, err := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{Page: "app-page", Source: pageAppCounterProgram})
				Expect(err).NotTo(HaveOccurred())
			})

			It("should remove the fence and stamps, keeping prose", func() {
				_, err := server.ClearPageApp(ctx, &apiv1.ClearPageAppRequest{Page: "app-page"})
				Expect(err).NotTo(HaveOccurred())
				Expect(string(mock.Markdown)).NotTo(ContainSubstring("wiki-page-app"))
				Expect(mock.Frontmatter).NotTo(HaveKey("wiki"))
				Expect(string(mock.Markdown)).To(ContainSubstring("# My notes"))
			})

			It("should return NotFound when there is nothing to clear", func() {
				// First clear within THIS It: the BeforeEach page app exists,
				// so the first call succeeds — the second must be NotFound.
				_, firstErr := server.ClearPageApp(ctx, &apiv1.ClearPageAppRequest{Page: "app-page"})
				Expect(firstErr).NotTo(HaveOccurred())
				_, secondErr := server.ClearPageApp(ctx, &apiv1.ClearPageAppRequest{Page: "app-page"})
				Expect(secondErr).To(HaveOccurred())
				Expect(secondErr).To(HaveGrpcStatusWithSubstr(codes.NotFound, ""))
			})
		})
	})
})

var _ = Describe("PageAppStateService", func() {
	var (
		ctx    context.Context
		mock   *MockPageReaderMutator
		server *v1.Server
	)

	BeforeEach(func() {
		ctx = context.Background()
		mock = &MockPageReaderMutator{
			Frontmatter: wikipage.FrontMatter{"identifier": "app-page"},
			Markdown:    wikipage.Markdown("# My notes\n\nBody prose.\n"),
		}
		server = mustNewServer(mock, nil, nil)
	})

	Describe("GetPageAppState", func() {
		When("no state has ever been persisted", func() {
			var (
				resp *apiv1.GetPageAppStateResponse
				err  error
			)

			BeforeEach(func() {
				resp, err = server.GetPageAppState(ctx, &apiv1.GetPageAppStateRequest{Page: "app-page"})
			})

			It("should return an empty state and a hash", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(resp.GetState().AsMap()).To(BeEmpty())
				Expect(resp.GetStateVersionHash()).To(HavePrefix("sha256:"))
			})
		})
	})

	Describe("MergePageAppState", func() {
		When("merging into fresh state", func() {
			var (
				resp *apiv1.MergePageAppStateResponse
				err  error
			)

			BeforeEach(func() {
				_, _ = server.SetPageApp(ctx, &apiv1.SetPageAppRequest{Page: "app-page", Source: pageAppCounterProgram})
				resp, err = server.MergePageAppState(ctx, &apiv1.MergePageAppStateRequest{
					Page:  "app-page",
					State: mustStruct(map[string]any{"count": float64(3), "tags": []any{"a"}}),
				})
			})

			It("should succeed and return the merged state", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(resp.GetState().AsMap()).To(HaveKeyWithValue("count", float64(3)))
			})

			It("must NOT destroy the page body (the counter-delete regression)", func() {
				Expect(string(mock.Markdown)).To(ContainSubstring(wikipage.PageAppFenceOpen))
				Expect(string(mock.Markdown)).To(ContainSubstring("Body prose."))
			})
		})

		When("OCC conflict on state", func() {
			var firstStateHash string

			BeforeEach(func() {
				resp, err := server.MergePageAppState(ctx, &apiv1.MergePageAppStateRequest{
					Page:  "app-page",
					State: mustStruct(map[string]any{"count": float64(1)}),
				})
				Expect(err).NotTo(HaveOccurred())
				firstStateHash = resp.GetStateVersionHash()
			})

			It("should reject a stale state hash with Aborted", func() {
				_, err := server.MergePageAppState(ctx, &apiv1.MergePageAppStateRequest{
					Page:                     "app-page",
					State:                    mustStruct(map[string]any{"count": float64(2)}),
					StateExpectedVersionHash: "sha256:stale",
				})
				Expect(err).To(HaveGrpcStatusWithSubstr(codes.Aborted, ""))
			})

			It("should accept the current hash", func() {
				resp, err := server.MergePageAppState(ctx, &apiv1.MergePageAppStateRequest{
					Page:                     "app-page",
					State:                    mustStruct(map[string]any{"count": float64(2)}),
					StateExpectedVersionHash: firstStateHash,
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(resp.GetState().AsMap()["count"]).To(Equal(float64(2)))
			})
		})

		When("a state hash is independent of page-markdown edits", func() {
			It("should not be invalidated by an unrelated page edit", func() {
				resp, err := server.MergePageAppState(ctx, &apiv1.MergePageAppStateRequest{
					Page:  "app-page",
					State: mustStruct(map[string]any{"count": float64(1)}),
				})
				Expect(err).NotTo(HaveOccurred())

				// An unrelated page-markdown edit does not change the state hash
				// (namespace-scoped OCC — the two-streams rule).
				mock.Markdown = wikipage.Markdown("# Unrelated edit\n")
				subsequent, err := server.MergePageAppState(ctx, &apiv1.MergePageAppStateRequest{
					Page:                     "app-page",
					State:                    mustStruct(map[string]any{"count": float64(2)}),
					StateExpectedVersionHash: resp.GetStateVersionHash(),
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(subsequent.GetState().AsMap()["count"]).To(Equal(float64(2)))
			})
		})
	})

	Describe("DeletePageAppState", func() {
		It("should remove the subtree and keep the page body", func() {
			_, mErr := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{Page: "app-page", Source: pageAppCounterProgram})
			Expect(mErr).NotTo(HaveOccurred())
			_, err := server.GetPageAppState(ctx, &apiv1.GetPageAppStateRequest{Page: "app-page"})
			Expect(err).NotTo(HaveOccurred())
			_, dErr := server.DeletePageAppState(ctx, &apiv1.DeletePageAppStateRequest{Page: "app-page"})
			Expect(dErr).NotTo(HaveOccurred())
			Expect(string(mock.Markdown)).To(ContainSubstring(wikipage.PageAppFenceOpen))
			resp, gErr := server.GetPageAppState(ctx, &apiv1.GetPageAppStateRequest{Page: "app-page"})
			Expect(gErr).NotTo(HaveOccurred())
			Expect(resp.GetState().AsMap()).To(BeEmpty())
		})
	})
})

var _ = Describe("page app placement guard", func() {
	var (
		ctx    context.Context
		mock   *MockPageReaderMutator
		server *v1.Server
	)

	BeforeEach(func() {
		ctx = context.Background()
		prose := "# Notes\n\n" + strings.Repeat("Substantial roadmap prose. ", 60) + "\n" // >1KB
		mock = &MockPageReaderMutator{
			Frontmatter: wikipage.FrontMatter{"identifier": "roadmap"},
			Markdown:    wikipage.Markdown(prose),
		}
		server = mustNewServer(mock, nil, nil)
	})
	Describe("SetPageApp default path", func() {
		It("should compose (keep prose) without any confirmation flag", func() {
			_, err := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{
				Page:   "roadmap",
				Source: "root = Stack([Text(\"roadmap dashboard\")])\n",
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(string(mock.Markdown)).To(ContainSubstring("Substantial roadmap prose."))
			Expect(string(mock.Markdown)).To(ContainSubstring(wikipage.PageAppFenceOpen))
		})
	})

	Describe("UpdatePageContent fence-only candidate", func() {
		It("rejects the prose-clear (edit path has no confirm field)", func() {
			// The page-app prose guard owns this failure mode; the generic shrink
			// breaker yields on page-app-shaped writes so its message surfaces.
			// Supply expected_version_hash (body-only) to pass the hash check so
			// the prose guard (not the hash check) surfaces the error.
			versionHash := computeExpectedPageHash(nil, string(mock.Markdown))
			_, err := server.UpdatePageContent(ctx, &apiv1.UpdatePageContentRequest{
				Page:                "roadmap",
				NewContentMarkdown:  "```wiki-page-app\n$n = 0\nroot = Card(\"Lone\", [])\n```\n",
				ExpectedVersionHash: &versionHash,
			})
			Expect(err).To(MatchError(ContainSubstring("FailedPrecondition")))
			Expect(err.Error()).To(ContainSubstring("drop 100% of the page's prose"))
			// Unchanged: the prose survives.
			Expect(string(mock.Markdown)).To(ContainSubstring("Substantial roadmap prose."))
		})
	})

	Describe("SetPageApp confirm_replace_content path", func() {
		It("clears the prose when the flag is set (app-standalone conversion)", func() {
			_, err := server.SetPageApp(ctx, &apiv1.SetPageAppRequest{
				Page:                  "roadmap",
				Source:                "root = Stack([Text(\"dashboard\")])\n",
				ConfirmReplaceContent: true,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(string(mock.Markdown)).NotTo(ContainSubstring("Substantial roadmap prose."))
			Expect(string(mock.Markdown)).To(ContainSubstring(wikipage.PageAppFenceOpen))
		})
	})
})

var _ = Describe("PageAppLibrary stamp", func() {
	When("compared with the client component library version", func() {
		var (
			clientVersion string
			readErr       error
		)

		BeforeEach(func() {
			clientVersion, readErr = readClientWikiLibraryVersion()
		})

		It("should read the client library version", func() {
			Expect(readErr).NotTo(HaveOccurred())
		})

		It("should match the client library version so the stamp cannot drift", func() {
			Expect(readErr).NotTo(HaveOccurred())
			Expect(v1.PageAppLibrary).To(Equal(clientVersion))
		})
	})
})
