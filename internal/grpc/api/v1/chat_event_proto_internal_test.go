// Internal tests for bufferEventToProto and the event converters it dispatches
// to. These complement the external ChatService tests in chat_test.go.
package v1

import (
	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("bufferEventToProto", func() {
	When("the event is a turn status update", func() {
		It("maps the page and active flag onto ChatTurnStatus", func() {
			ev := bufferEventToProto(chatbuffer.Event{
				Type:       chatbuffer.EventTypeTurnStatus,
				TurnStatus: &chatbuffer.TurnStatusEvent{Page: "recipes", Active: true},
			})
			Expect(ev).NotTo(BeNil())
			Expect(ev.GetTurnStatus()).NotTo(BeNil())
			Expect(ev.GetTurnStatus().GetPage()).To(Equal("recipes"))
			Expect(ev.GetTurnStatus().GetActive()).To(BeTrue())
		})

		It("preserves the inactive state", func() {
			ev := bufferEventToProto(chatbuffer.Event{
				Type:       chatbuffer.EventTypeTurnStatus,
				TurnStatus: &chatbuffer.TurnStatusEvent{Page: "", Active: false},
			})
			Expect(ev).NotTo(BeNil())
			Expect(ev.GetTurnStatus().GetPage()).To(BeEmpty())
			Expect(ev.GetTurnStatus().GetActive()).To(BeFalse())
		})
	})

	When("the event is a background task update", func() {
		It("maps every background task field", func() {
			ev := bufferEventToProto(chatbuffer.Event{
				Type: chatbuffer.EventTypeBackgroundTask,
				BackgroundTask: &chatbuffer.BackgroundTaskEvent{
					MessageID:   "msg-1",
					ToolCallID:  "call-1",
					Title:       "Scanning pages",
					Status:      "working",
					Detail:      "12 of 40",
					StartedAtMs: 1728000000000,
				},
			})
			Expect(ev).NotTo(BeNil())
			task := ev.GetBackgroundTask()
			Expect(task).NotTo(BeNil())
			Expect(task.GetMessageId()).To(Equal("msg-1"))
			Expect(task.GetToolCallId()).To(Equal("call-1"))
			Expect(task.GetTitle()).To(Equal("Scanning pages"))
			Expect(task.GetStatus()).To(Equal("working"))
			Expect(task.GetDetail()).To(Equal("12 of 40"))
			Expect(task.GetStartedAtMs()).To(Equal(int64(1728000000000)))
		})

		It("maps terminal statuses without alteration", func() {
			ev := bufferEventToProto(chatbuffer.Event{
				Type: chatbuffer.EventTypeBackgroundTask,
				BackgroundTask: &chatbuffer.BackgroundTaskEvent{
					MessageID: "msg-2",
					Status:    "completed",
				},
			})
			Expect(ev).NotTo(BeNil())
			Expect(ev.GetBackgroundTask().GetStatus()).To(Equal("completed"))
			Expect(ev.GetBackgroundTask().GetToolCallId()).To(BeEmpty())
			Expect(ev.GetBackgroundTask().GetStartedAtMs()).To(BeZero())
		})
	})

	When("the event is a memories update", func() {
		var (
			ev         *apiv1.ChatEvent
			nilEv      *apiv1.ChatEvent
			indexReady bool
		)

		BeforeEach(func() {
			indexReady = false
			ev = bufferEventToProto(chatbuffer.Event{
				Type: chatbuffer.EventTypeMemories,
				Memories: &chatbuffer.MemoriesEvent{
					MessageID: "msg-mem",
					Calls: []chatbuffer.MemorySearchCall{
						{
							ToolCallID: "tc-1",
							ToolName:   "api_v1_SearchService_SemanticSearch",
							Query:      "trash day",
							IndexReady: &indexReady,
							Results: []chatbuffer.MemorySearchResult{
								{
									Rank:         1,
									Identifier:   "trash_schedule",
									Title:        "Trash Schedule",
									Score:        0.92,
									ChunkText:    "Curbside pickup is Tuesday.",
									HeadingPath:  []string{"Schedule"},
									HeadingSlug:  "schedule",
									ChunkOrdinal: 1,
									ChunkCount:   3,
								},
							},
						},
						{
							ToolCallID: "tc-2",
							ToolName:   "api_v1_SearchService_SemanticSearch",
							Query:      "failed query",
							IsError:    true,
							Error:      "FAILED_PRECONDITION: disabled",
						},
					},
				},
			})
			nilEv = bufferEventToProto(chatbuffer.Event{
				Type:     chatbuffer.EventTypeMemories,
				Memories: nil,
			})
		})

		It("maps every call and result field including optional index_ready", func() {
			Expect(ev).NotTo(BeNil())
			Expect(ev.GetMemories()).NotTo(BeNil())
			Expect(ev.GetMemories().GetMessageId()).To(Equal("msg-mem"))
			Expect(ev.GetMemories().GetCalls()).To(HaveLen(2))
			Expect(ev.GetMemories().GetCalls()[0].GetIndexReady()).To(BeFalse())
			Expect(ev.GetMemories().GetCalls()[0].IndexReady).NotTo(BeNil())
			Expect(ev.GetMemories().GetCalls()[0].GetResults()).To(HaveLen(1))
			Expect(ev.GetMemories().GetCalls()[0].GetResults()[0].GetRank()).To(Equal(int32(1)))
			Expect(ev.GetMemories().GetCalls()[0].GetResults()[0].GetChunkText()).To(Equal("Curbside pickup is Tuesday."))
			Expect(ev.GetMemories().GetCalls()[0].GetResults()[0].GetChunkOrdinal()).To(Equal(int32(1)))
			Expect(ev.GetMemories().GetCalls()[0].GetResults()[0].GetChunkCount()).To(Equal(int32(3)))
			Expect(ev.GetMemories().GetCalls()[1].IndexReady).To(BeNil())
			Expect(ev.GetMemories().GetCalls()[1].GetIsError()).To(BeTrue())
			Expect(ev.GetMemories().GetCalls()[1].GetError()).To(Equal("FAILED_PRECONDITION: disabled"))
		})

		It("returns nil when memories payload is nil", func() {
			Expect(nilEv).To(BeNil())
		})
	})
})
