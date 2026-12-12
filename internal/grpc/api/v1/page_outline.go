package v1

import (
	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/markdown"
)

type headingSlugger struct {
	inner *markdown.HeadingSlugger
}

func newHeadingSlugger() *headingSlugger {
	return &headingSlugger{inner: markdown.NewHeadingSlugger()}
}

func (s *headingSlugger) slug(text string) string {
	return s.inner.Slug(text)
}

func goldmarkSlugify(text string) string {
	return markdown.GoldmarkSlugify(text)
}

func parseATXHeading(line string) (int, string, bool) {
	return markdown.ParseATXHeading(line)
}

// parseHeadings parses markdown content, extracts all ATX headings (# through ######)
// that are not inside fenced code blocks, and returns them as []*apiv1.PageHeading
// with goldmark-compatible slugs and section byte spans.
func parseHeadings(content string) []*apiv1.PageHeading {
	parsed := markdown.ParseHeadings(content)
	if len(parsed) == 0 {
		return nil
	}

	headings := make([]*apiv1.PageHeading, len(parsed))
	for i, h := range parsed {
		headings[i] = &apiv1.PageHeading{
			Level:      int32(h.Level),
			Text:       h.Text,
			Slug:       h.Slug,
			ByteOffset: int64(h.BodyStart),
			ByteLength: int64(h.BodyEnd - h.BodyStart),
		}
	}

	return headings
}
