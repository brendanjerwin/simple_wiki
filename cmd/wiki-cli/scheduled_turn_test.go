package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	acp "github.com/coder/acp-go-sdk"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/gen/go/api/v1/apiv1connect"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type scheduledTurnContextKey string

// NOTE: Phase 4B end-to-end coverage (full ephemeral-instance spawn + teardown
// verification) is NOT testable as a unit because it shells out to the real
// agent binary via exec.Cmd. End-to-end coverage of that path is provided by
// Phase 7 manual verification.

var _ = Describe("scheduledTurnClient SessionUpdate max_turns enforcement", func() {
	When("ToolCall notifications reach maxTurns (no-messageId fallback path)", func() {
		var (
			client       *scheduledTurnClient
			cancelCalls  atomic.Int32
			recordCancel context.CancelFunc
		)

		BeforeEach(func() {
			cancelCalls.Store(0)
			recordCancel = func() {
				cancelCalls.Add(1)
			}
			client = newScheduledTurnClient("test-page", 3, nil, recordCancel)

			toolCallNotification := acp.SessionNotification{
				SessionId: "session-1",
				Update:    acp.StartToolCall("tc-1", "Read file"),
			}

			Expect(client.SessionUpdate(context.Background(), toolCallNotification)).To(Succeed())
			Expect(client.SessionUpdate(context.Background(), acp.SessionNotification{
				SessionId: "session-1",
				Update:    acp.StartToolCall("tc-2", "Write file"),
			})).To(Succeed())
			Expect(client.SessionUpdate(context.Background(), acp.SessionNotification{
				SessionId: "session-1",
				Update:    acp.StartToolCall("tc-3", "List files"),
			})).To(Succeed())
		})

		It("should call cancel exactly once after the third ToolCall", func() {
			Expect(cancelCalls.Load()).To(Equal(int32(1)))
		})

		It("should report HitLimit as true", func() {
			Expect(client.HitLimit()).To(BeTrue())
		})

		When("a fourth ToolCall notification arrives after the limit was hit", func() {
			BeforeEach(func() {
				Expect(client.SessionUpdate(context.Background(), acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.StartToolCall("tc-4", "Extra tool"),
				})).To(Succeed())
			})

			It("should not call cancel again (first-trigger latching)", func() {
				Expect(cancelCalls.Load()).To(Equal(int32(1)))
			})

			It("should still report HitLimit as true", func() {
				Expect(client.HitLimit()).To(BeTrue())
			})
		})
	})
})

var _ = Describe("scheduledTurnClient SessionUpdate message-boundary turn counting", func() {
	When("multiple chunks share the same messageId", func() {
		var (
			client      *scheduledTurnClient
			cancelCalls atomic.Int32
		)

		BeforeEach(func() {
			cancelCalls.Store(0)
			client = newScheduledTurnClient("test-page", 500, nil, func() {
				cancelCalls.Add(1)
			})

			msgID := acp.MessageId("msg-uuid-1")
			chunkWithID := acp.SessionNotification{
				SessionId: "session-1",
				Update: acp.SessionUpdate{
					AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
						Content:   acp.TextBlock("chunk"),
						MessageId: &msgID,
					},
				},
			}

			// Send 100 chunks, all belonging to the same message.
			for range 100 {
				Expect(client.SessionUpdate(context.Background(), chunkWithID)).To(Succeed())
			}
		})

		It("should count them as exactly one turn", func() {
			Expect(client.turnCount.Load()).To(Equal(int32(1)))
		})

		It("should not trip the 500-turn budget", func() {
			Expect(client.HitLimit()).To(BeFalse())
		})

		It("should not invoke cancel", func() {
			Expect(cancelCalls.Load()).To(Equal(int32(0)))
		})
	})

	When("chunks arrive with distinct messageIds", func() {
		var (
			client      *scheduledTurnClient
			cancelCalls atomic.Int32
		)

		BeforeEach(func() {
			cancelCalls.Store(0)
			client = newScheduledTurnClient("test-page", 500, nil, func() {
				cancelCalls.Add(1)
			})

			// Send 3 messages, each with 10 chunks — total 30 chunks, 3 turns.
			for msgNum := range 3 {
				msgID := acp.MessageId(fmt.Sprintf("msg-uuid-%d", msgNum))
				chunk := acp.SessionNotification{
					SessionId: "session-1",
					Update: acp.SessionUpdate{
						AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
							Content:   acp.TextBlock("chunk"),
							MessageId: &msgID,
						},
					},
				}
				for range 10 {
					Expect(client.SessionUpdate(context.Background(), chunk)).To(Succeed())
				}
			}
		})

		It("should count 3 turns for 3 distinct message IDs", func() {
			Expect(client.turnCount.Load()).To(Equal(int32(3)))
		})

		It("should not trip the 500-turn budget", func() {
			Expect(client.HitLimit()).To(BeFalse())
		})
	})

	When("exactly maxTurns distinct messageIds arrive", func() {
		var (
			client      *scheduledTurnClient
			cancelCalls atomic.Int32
		)

		BeforeEach(func() {
			cancelCalls.Store(0)
			client = newScheduledTurnClient("test-page", 500, nil, func() {
				cancelCalls.Add(1)
			})

			// Send 500 distinct messages, each with multiple chunks.
			for msgNum := range 500 {
				msgID := acp.MessageId(fmt.Sprintf("msg-uuid-%d", msgNum))
				chunk := acp.SessionNotification{
					SessionId: "session-1",
					Update: acp.SessionUpdate{
						AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
							Content:   acp.TextBlock("chunk"),
							MessageId: &msgID,
						},
					},
				}
				// Each message has 3 streaming chunks.
				for range 3 {
					Expect(client.SessionUpdate(context.Background(), chunk)).To(Succeed())
				}
			}
		})

		It("should trip the 500-turn budget", func() {
			Expect(client.HitLimit()).To(BeTrue())
		})

		It("should call cancel exactly once", func() {
			Expect(cancelCalls.Load()).To(Equal(int32(1)))
		})
	})
})

var _ = Describe("scheduledTurnClient SessionUpdate with non-message updates", func() {
	When("a ToolCall update is received and maxTurns has not been reached", func() {
		var (
			client       *scheduledTurnClient
			cancelCalls  atomic.Int32
			recordCancel context.CancelFunc
			updateErr    error
		)

		BeforeEach(func() {
			cancelCalls.Store(0)
			recordCancel = func() {
				cancelCalls.Add(1)
			}
			client = newScheduledTurnClient("test-page", 3, nil, recordCancel)

			toolCallNotification := acp.SessionNotification{
				SessionId: "session-1",
				Update:    acp.StartToolCall("tc-1", "Read file"),
			}
			updateErr = client.SessionUpdate(context.Background(), toolCallNotification)
		})

		It("should not return an error", func() {
			Expect(updateErr).NotTo(HaveOccurred())
		})

		It("should not trip the limit with one ToolCall below maxTurns=3", func() {
			Expect(client.HitLimit()).To(BeFalse())
		})

		It("should not invoke cancel", func() {
			Expect(cancelCalls.Load()).To(Equal(int32(0)))
		})

		It("should count the ToolCall as one turn", func() {
			Expect(client.turnCount.Load()).To(Equal(int32(1)))
		})
	})
})

var _ = Describe("scheduledTurnClient SessionUpdate fallback turn counting (no messageId)", func() {
	When("many AgentMessageChunks arrive with no messageId followed by one ToolCall", func() {
		// This is the decisive scenario from #1490: the ACP client does not populate
		// messageId. Under the fix, text chunks do NOT count as turns; ToolCall
		// notifications do.
		var (
			client      *scheduledTurnClient
			cancelCalls atomic.Int32
		)

		BeforeEach(func() {
			cancelCalls.Store(0)
			client = newScheduledTurnClient("test-page", 500, nil, func() {
				cancelCalls.Add(1)
			})

			// Send 100 text chunks with no messageId.
			for range 100 {
				Expect(client.SessionUpdate(context.Background(), acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.UpdateAgentMessageText("delta"),
				})).To(Succeed())
			}

			// One ToolCall notification represents the real "turn" boundary.
			Expect(client.SessionUpdate(context.Background(), acp.SessionNotification{
				SessionId: "session-1",
				Update:    acp.StartToolCall("tc-1", "Read"),
			})).To(Succeed())
		})

		It("should count exactly one turn (the ToolCall, not the text chunks)", func() {
			Expect(client.turnCount.Load()).To(Equal(int32(1)))
		})

		It("should record all 100 chunks in chunkCount", func() {
			chunks, _ := client.Counts()
			Expect(chunks).To(Equal(int32(100)))
		})

		It("should record zero messageCount (no messageId was seen)", func() {
			_, msgs := client.Counts()
			Expect(msgs).To(Equal(int32(0)))
		})

		It("should not trip the 500-turn budget", func() {
			Expect(client.HitLimit()).To(BeFalse())
		})

		It("should not invoke cancel", func() {
			Expect(cancelCalls.Load()).To(Equal(int32(0)))
		})
	})

	When("ToolCalls arrive while messageId chunks are also present", func() {
		// Guard condition: once a messageId has been seen, ToolCall notifications
		// must NOT increment turnCount (to avoid over-counting in the messageId path).
		var (
			client *scheduledTurnClient
		)

		BeforeEach(func() {
			client = newScheduledTurnClient("test-page", 500, nil, func() {})

			// Send one chunk with a messageId to enter messageId mode.
			msgID := acp.MessageId("msg-uuid-1")
			Expect(client.SessionUpdate(context.Background(), acp.SessionNotification{
				SessionId: "session-1",
				Update: acp.SessionUpdate{
					AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
						Content:   acp.TextBlock("chunk"),
						MessageId: &msgID,
					},
				},
			})).To(Succeed())

			// A ToolCall should NOT count now that messageId mode is active.
			Expect(client.SessionUpdate(context.Background(), acp.SessionNotification{
				SessionId: "session-1",
				Update:    acp.StartToolCall("tc-1", "Read"),
			})).To(Succeed())
		})

		It("should count exactly one turn (the messageId chunk, not the ToolCall)", func() {
			Expect(client.turnCount.Load()).To(Equal(int32(1)))
		})

		It("should record one messageCount", func() {
			_, msgs := client.Counts()
			Expect(msgs).To(Equal(int32(1)))
		})
	})

	When("chunks with no messageId arrive without any ToolCall", func() {
		// Without messageId and without ToolCall, nothing should count as a turn.
		var (
			client *scheduledTurnClient
		)

		BeforeEach(func() {
			client = newScheduledTurnClient("test-page", 10, nil, func() {})

			for range 10 {
				Expect(client.SessionUpdate(context.Background(), acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.UpdateAgentMessageText("text"),
				})).To(Succeed())
			}
		})

		It("should count zero turns", func() {
			Expect(client.turnCount.Load()).To(Equal(int32(0)))
		})

		It("should record all chunks in chunkCount", func() {
			chunks, _ := client.Counts()
			Expect(chunks).To(Equal(int32(10)))
		})

		It("should not trip the budget even though chunkCount equals maxTurns", func() {
			Expect(client.HitLimit()).To(BeFalse())
		})
	})
})

var _ = Describe("scheduledTurnClient Counts", func() {
	When("messageId chunks are streamed", func() {
		var (
			client *scheduledTurnClient
		)

		BeforeEach(func() {
			client = newScheduledTurnClient("test-page", 500, nil, func() {})

			// 2 messages × 10 chunks each = 20 chunks, 2 turns.
			for msgNum := range 2 {
				msgID := acp.MessageId(fmt.Sprintf("msg-%d", msgNum))
				for range 10 {
					Expect(client.SessionUpdate(context.Background(), acp.SessionNotification{
						SessionId: "session-1",
						Update: acp.SessionUpdate{
							AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
								Content:   acp.TextBlock("chunk"),
								MessageId: &msgID,
							},
						},
					})).To(Succeed())
				}
			}
		})

		It("should return chunkCount equal to total AgentMessageChunks received", func() {
			chunks, _ := client.Counts()
			Expect(chunks).To(Equal(int32(20)))
		})

		It("should return messageCount equal to distinct messageIds seen", func() {
			_, msgs := client.Counts()
			Expect(msgs).To(Equal(int32(2)))
		})
	})
})

var _ = Describe("scheduledTurnClient RequestPermission", func() {
	When("called without an allowlist", func() {
		var (
			client *scheduledTurnClient
			resp   acp.RequestPermissionResponse
			err    error
		)

		BeforeEach(func() {
			client = newScheduledTurnClient("test-page", 3, nil, func() {})
			resp, err = client.RequestPermission(context.Background(), acp.RequestPermissionRequest{
				SessionId: "session-1",
				ToolCall: acp.ToolCallUpdate{
					ToolCallId: "tc-1",
				},
				Options: []acp.PermissionOption{
					{OptionId: "allow", Name: "Allow"},
				},
			})
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return the cancelled-permission outcome", func() {
			Expect(resp).To(Equal(permissionCancelledResponse()))
		})

		It("should not return a Selected outcome", func() {
			Expect(resp.Outcome.Selected).To(BeNil())
		})

		It("should return a Cancelled outcome", func() {
			Expect(resp.Outcome.Cancelled).NotTo(BeNil())
		})
	})

	When("the tool title matches an allowed_tools pattern", func() {
		var (
			client *scheduledTurnClient
			resp   acp.RequestPermissionResponse
			err    error
		)

		BeforeEach(func() {
			client = newScheduledTurnClient("test-page", 3, []string{"Bash(mkdir:*)"}, func() {})
			resp, err = client.RequestPermission(context.Background(), acp.RequestPermissionRequest{
				SessionId: "session-1",
				ToolCall: acp.ToolCallUpdate{
					ToolCallId: "tc-allow",
					Title:      acp.PatchSet("Bash(mkdir:/tmp/menu)"),
				},
				Options: []acp.PermissionOption{
					{OptionId: "opt-allow", Name: "Allow"},
					{OptionId: "opt-deny", Name: "Deny"},
				},
			})
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return a Selected outcome", func() {
			Expect(resp.Outcome.Selected).NotTo(BeNil())
		})

		It("should select the first option", func() {
			Expect(resp.Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("opt-allow")))
		})
	})

	When("the tool title does not match an allowed_tools pattern", func() {
		var (
			client *scheduledTurnClient
			resp   acp.RequestPermissionResponse
			err    error
		)

		BeforeEach(func() {
			client = newScheduledTurnClient("test-page", 3, []string{"Bash(mkdir:*)"}, func() {})
			resp, err = client.RequestPermission(context.Background(), acp.RequestPermissionRequest{
				SessionId: "session-1",
				ToolCall: acp.ToolCallUpdate{
					ToolCallId: "tc-deny",
					Title:      acp.PatchSet("Bash(rm:/tmp/menu)"),
				},
				Options: []acp.PermissionOption{
					{OptionId: "opt-allow", Name: "Allow"},
					{OptionId: "opt-deny", Name: "Deny"},
				},
			})
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return a Cancelled outcome", func() {
			Expect(resp.Outcome.Cancelled).NotTo(BeNil())
		})
	})
})

var _ = Describe("wildcardMatch", func() {
	When("pattern has no wildcard", func() {
		var matched bool

		BeforeEach(func() {
			matched = wildcardMatch("Bash(date:now)", "Bash(date:now)")
		})

		It("should require an exact match", func() {
			Expect(matched).To(BeTrue())
		})
	})

	When("pattern has a wildcard suffix", func() {
		var matched bool

		BeforeEach(func() {
			matched = wildcardMatch("Bash(mkdir:*)", "Bash(mkdir:/tmp/menu)")
		})

		It("should match command arguments containing slashes", func() {
			Expect(matched).To(BeTrue())
		})
	})

	When("pattern has multiple wildcard segments", func() {
		var matched bool

		BeforeEach(func() {
			matched = wildcardMatch("Bash(*mkdir*menu*)", "Bash(mkdir:/tmp/menu)")
		})

		It("should match segments in order", func() {
			Expect(matched).To(BeTrue())
		})
	})

	When("pattern does not match target", func() {
		var matched bool

		BeforeEach(func() {
			matched = wildcardMatch("Bash(mkdir:*)", "Bash(rm:/tmp/menu)")
		})

		It("should return false", func() {
			Expect(matched).To(BeFalse())
		})
	})
})

var _ = Describe("scheduledTurnCompletionContext", func() {
	When("the parent context has values and is canceled", func() {
		var (
			parentCtx   context.Context
			parentDone  context.CancelFunc
			completeCtx context.Context
			cancel      context.CancelFunc
		)

		BeforeEach(func() {
			parentCtx = context.WithValue(context.Background(), scheduledTurnContextKey("trace-id"), "trace-123")
			parentCtx, parentDone = context.WithCancel(parentCtx)
			parentDone()

			completeCtx, cancel = scheduledTurnCompletionContext(parentCtx)
		})

		AfterEach(func() {
			cancel()
		})

		It("should preserve context values", func() {
			Expect(completeCtx.Value(scheduledTurnContextKey("trace-id"))).To(Equal("trace-123"))
		})

		It("should ignore parent cancellation", func() {
			Expect(completeCtx.Err()).NotTo(HaveOccurred())
		})

		It("should have a bounded deadline", func() {
			deadline, ok := completeCtx.Deadline()
			Expect(ok).To(BeTrue())
			Expect(time.Until(deadline)).To(BeNumerically(">", 9*time.Second))
			Expect(time.Until(deadline)).To(BeNumerically("<=", 10*time.Second))
		})
	})
})

var _ = Describe("buildScheduledTurnAgentCmd", func() {
	When("useSystemd is true and request_id is longer than scheduledTurnRequestIDInUnit", func() {
		var (
			daemon    *poolDaemon
			cmd       interface{ String() string }
			args      []string
			page      string
			requestID string
		)

		BeforeEach(func() {
			page = "my-page"
			requestID = "abcdef0123456789-uuid"
			daemon = &poolDaemon{
				useSystemd: true,
				agentPath:  "/fake/path",
			}
			c := daemon.buildScheduledTurnAgentCmd(context.Background(), page, requestID)
			cmd = c
			args = c.Args
		})

		It("should not be nil", func() {
			Expect(cmd).NotTo(BeNil())
		})

		It("should invoke systemd-run as the program", func() {
			Expect(args[0]).To(Equal("systemd-run"))
		})

		It("should include --user flag", func() {
			Expect(args).To(ContainElement("--user"))
		})

		It("should include --scope flag", func() {
			Expect(args).To(ContainElement("--scope"))
		})

		It("should include a --unit= flag whose value starts with wiki-scheduled-", func() {
			found := false
			for _, a := range args {
				if strings.HasPrefix(a, "--unit=") {
					found = true
					Expect(strings.TrimPrefix(a, "--unit=")).To(HavePrefix(scheduledTurnUnitPrefix))
				}
			}
			Expect(found).To(BeTrue(), "expected a --unit= argument")
		})

		It("should embed the sanitized page in the unit name", func() {
			for _, a := range args {
				if strings.HasPrefix(a, "--unit=") {
					Expect(a).To(ContainSubstring(sanitizeUnitName(page)))
					return
				}
			}
			Fail("no --unit= argument present")
		})

		It("should embed only the first scheduledTurnRequestIDInUnit characters of the request_id", func() {
			truncated := requestID[:scheduledTurnRequestIDInUnit]
			for _, a := range args {
				if strings.HasPrefix(a, "--unit=") {
					unit := strings.TrimPrefix(a, "--unit=")
					Expect(unit).To(HaveSuffix("-" + truncated))
					// Make sure the full request_id is NOT in the unit name.
					Expect(unit).NotTo(ContainSubstring(requestID))
					return
				}
			}
			Fail("no --unit= argument present")
		})

		It("should include a --working-directory= argument (cwd pinning)", func() {
			found := false
			for _, a := range args {
				if strings.HasPrefix(a, "--working-directory=") {
					found = true
				}
			}
			Expect(found).To(BeTrue(), "expected a --working-directory= argument")
		})

		It("should end with the agent path", func() {
			Expect(args[len(args)-1]).To(Equal("/fake/path"))
		})
	})

	When("useSystemd is false", func() {
		var (
			daemon *poolDaemon
			args   []string
		)

		BeforeEach(func() {
			daemon = &poolDaemon{
				useSystemd: false,
				agentPath:  "/fake/path",
			}
			c := daemon.buildScheduledTurnAgentCmd(context.Background(), "page", "requestid")
			args = c.Args
		})

		It("should not include systemd-run", func() {
			for _, a := range args {
				Expect(a).NotTo(Equal("systemd-run"))
			}
		})

		It("should invoke the agent path directly", func() {
			Expect(args[0]).To(Equal("/fake/path"))
		})

		It("should have exactly one argument (the agent path)", func() {
			Expect(args).To(HaveLen(1))
		})
	})

	When("useSystemd is true and request_id is shorter than scheduledTurnRequestIDInUnit", func() {
		var (
			daemon   *poolDaemon
			args     []string
			shortReq string
		)

		BeforeEach(func() {
			shortReq = "abc"
			daemon = &poolDaemon{
				useSystemd: true,
				agentPath:  "/fake/path",
			}
			c := daemon.buildScheduledTurnAgentCmd(context.Background(), "page", shortReq)
			args = c.Args
		})

		It("should not panic when slicing the short request_id", func() {
			// If we got here, the constructor did not panic.
			Expect(args).NotTo(BeEmpty())
		})

		It("should embed the full short request_id in the unit name", func() {
			for _, a := range args {
				if strings.HasPrefix(a, "--unit=") {
					Expect(a).To(HaveSuffix("-" + shortReq))
					return
				}
			}
			Fail("no --unit= argument present")
		})
	})
})

var _ = Describe("scheduledTurnClient unsupported acp.Client methods", func() {
	var client *scheduledTurnClient

	BeforeEach(func() {
		client = newScheduledTurnClient("test-page", 3, nil, func() {})
	})

	Describe("ReadTextFile", func() {
		var (
			resp acp.ReadTextFileResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = client.ReadTextFile(context.Background(), acp.ReadTextFileRequest{})
		})

		It("should return a zero-value response", func() {
			Expect(resp).To(Equal(acp.ReadTextFileResponse{}))
		})

		It("should return a non-nil error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should return an error mentioning file system access is unavailable", func() {
			Expect(err).To(MatchError(ContainSubstring("file system access not available")))
		})
	})

	Describe("WriteTextFile", func() {
		var (
			resp acp.WriteTextFileResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = client.WriteTextFile(context.Background(), acp.WriteTextFileRequest{})
		})

		It("should return a zero-value response", func() {
			Expect(resp).To(Equal(acp.WriteTextFileResponse{}))
		})

		It("should return a non-nil error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should return an error mentioning file system access is unavailable", func() {
			Expect(err).To(MatchError(ContainSubstring("file system access not available")))
		})
	})

	Describe("CreateTerminal", func() {
		var (
			resp acp.CreateTerminalResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = client.CreateTerminal(context.Background(), acp.CreateTerminalRequest{})
		})

		It("should return a zero-value response", func() {
			Expect(resp).To(Equal(acp.CreateTerminalResponse{}))
		})

		It("should return a non-nil error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should return an error mentioning terminal access is unavailable", func() {
			Expect(err).To(MatchError(ContainSubstring("terminal access not available")))
		})
	})

	Describe("TerminalOutput", func() {
		var (
			resp acp.TerminalOutputResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = client.TerminalOutput(context.Background(), acp.TerminalOutputRequest{})
		})

		It("should return a zero-value response", func() {
			Expect(resp).To(Equal(acp.TerminalOutputResponse{}))
		})

		It("should return a non-nil error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should return an error mentioning terminal access is unavailable", func() {
			Expect(err).To(MatchError(ContainSubstring("terminal access not available")))
		})
	})

	Describe("ReleaseTerminal", func() {
		var (
			resp acp.ReleaseTerminalResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = client.ReleaseTerminal(context.Background(), acp.ReleaseTerminalRequest{})
		})

		It("should return a zero-value response", func() {
			Expect(resp).To(Equal(acp.ReleaseTerminalResponse{}))
		})

		It("should return a non-nil error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should return an error mentioning terminal access is unavailable", func() {
			Expect(err).To(MatchError(ContainSubstring("terminal access not available")))
		})
	})

	Describe("WaitForTerminalExit", func() {
		var (
			resp acp.WaitForTerminalExitResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = client.WaitForTerminalExit(context.Background(), acp.WaitForTerminalExitRequest{})
		})

		It("should return a zero-value response", func() {
			Expect(resp).To(Equal(acp.WaitForTerminalExitResponse{}))
		})

		It("should return a non-nil error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should return an error mentioning terminal access is unavailable", func() {
			Expect(err).To(MatchError(ContainSubstring("terminal access not available")))
		})
	})

	Describe("KillTerminal", func() {
		var (
			resp acp.KillTerminalResponse
			err  error
		)

		BeforeEach(func() {
			resp, err = client.KillTerminal(context.Background(), acp.KillTerminalRequest{})
		})

		It("should return a zero-value response", func() {
			Expect(resp).To(Equal(acp.KillTerminalResponse{}))
		})

		It("should return a non-nil error", func() {
			Expect(err).To(HaveOccurred())
		})

		It("should return an error mentioning terminal access is unavailable", func() {
			Expect(err).To(MatchError(ContainSubstring("terminal access not available")))
		})
	})
})

var _ = Describe("poolDaemon drainBackgroundTasks", func() {
	Describe("when the agent connection closes before the drain window expires", func() {
		var (
			status apiv1.ScheduleStatus
			msg    string
		)

		BeforeEach(func() {
			daemon := &poolDaemon{
				backgroundTaskDrainTimeout: 5 * time.Second,
			}
			doneCh := make(chan struct{})
			close(doneCh)
			status, msg = daemon.drainBackgroundTasks(context.Background(), doneCh)
		})

		It("should return SCHEDULE_STATUS_OK", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_OK))
		})

		It("should return an empty error message", func() {
			Expect(msg).To(BeEmpty())
		})
	})

	Describe("when the drain window expires before the agent exits", func() {
		var (
			status apiv1.ScheduleStatus
			msg    string
		)

		BeforeEach(func() {
			daemon := &poolDaemon{
				backgroundTaskDrainTimeout: 10 * time.Millisecond,
			}
			neverDone := make(chan struct{}) // never closed
			status, msg = daemon.drainBackgroundTasks(context.Background(), neverDone)
		})

		It("should return SCHEDULE_STATUS_WARN", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_WARN))
		})

		It("should mention background tasks in the error message", func() {
			Expect(msg).To(ContainSubstring("background"))
		})

		It("should mention the drain window duration in the error message", func() {
			Expect(msg).To(ContainSubstring("10ms"))
		})
	})

	Describe("when the parent context is cancelled before the drain window expires", func() {
		var (
			status apiv1.ScheduleStatus
			msg    string
		)

		BeforeEach(func() {
			daemon := &poolDaemon{
				backgroundTaskDrainTimeout: 5 * time.Second,
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel() // pre-cancel to simulate shutdown
			neverDone := make(chan struct{})
			status, msg = daemon.drainBackgroundTasks(ctx, neverDone)
		})

		It("should return SCHEDULE_STATUS_ERROR", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))
		})

		It("should mention shutting down in the error message", func() {
			Expect(msg).To(ContainSubstring("shutting down"))
		})
	})
})

var _ = Describe("poolDaemon scheduled turn shutdown drain", func() {
	When("the scheduled-turn stream sends one request and closes", func() {
		var (
			result    error
			completed *apiv1.CompleteScheduledTurnRequest
		)

		BeforeEach(func() {
			handler := &scheduledTurnStreamer{
				requests: []*apiv1.ScheduledTurnRequest{
					{
						RequestId: "streamed-request",
						Page:      "heartbeat",
						Prompt:    "heartbeat",
					},
				},
			}
			mux := http.NewServeMux()
			srv := connect.NewServer()
			apiv1connect.RegisterScheduledTurnServiceHandler(srv, handler)
			connecthttp.Mount(mux, srv)
			server := httptest.NewServer(mux)
			DeferCleanup(server.Close)

			daemon := &poolDaemon{
				wikiURL: server.URL,
				scheduledTurnRunner: func(context.Context, *apiv1.ScheduledTurnRequest) (apiv1.ScheduleStatus, string, int32, int32) {
					return apiv1.ScheduleStatus_SCHEDULE_STATUS_OK, "", 0, 0
				},
			}

			result = daemon.subscribeScheduledTurns(context.Background())
			daemon.waitForScheduledTurns()
			completed = handler.completed
		})

		It("should return a stream-closed error", func() {
			Expect(result).To(MatchError(ContainSubstring("stream closed by server")))
		})

		It("should complete the streamed request", func() {
			Expect(completed.GetRequestId()).To(Equal("streamed-request"))
		})
	})

	When("a scheduled turn is in flight while the subscription context is cancelled", func() {
		var (
			daemon       *poolDaemon
			ctx          context.Context
			cancel       context.CancelFunc
			completer    *recordingScheduledTurnCompleter
			started      chan struct{}
			release      chan struct{}
			releaseOnce  sync.Once
			drained      chan struct{}
			requestID    string
			terminalText string
		)

		BeforeEach(func() {
			ctx, cancel = context.WithCancel(context.Background())
			completer = &recordingScheduledTurnCompleter{}
			started = make(chan struct{})
			release = make(chan struct{})
			releaseOnce = sync.Once{}
			drained = make(chan struct{})
			requestID = "req-1058"
			terminalText = ""

			daemon = &poolDaemon{
				scheduledTurnRunner: func(ctx context.Context, _ *apiv1.ScheduledTurnRequest) (apiv1.ScheduleStatus, string, int32, int32) {
					close(started)
					<-release
					if ctx.Err() != nil {
						terminalText = ctx.Err().Error()
						return apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR, "context was cancelled", 0, 0
					}
					terminalText = "completed"
					return apiv1.ScheduleStatus_SCHEDULE_STATUS_OK, "", 0, 0
				},
			}

			daemon.startScheduledTurn(ctx, completer, &apiv1.ScheduledTurnRequest{
				RequestId: requestID,
				Page:      "heartbeat",
				Prompt:    "heartbeat",
			})
			Eventually(started).Should(BeClosed())

			cancel()
			go func() {
				daemon.waitForScheduledTurns()
				close(drained)
			}()
		})

		AfterEach(func() {
			releaseOnce.Do(func() {
				close(release)
			})
			Eventually(drained).Should(BeClosed())
		})

		It("should keep waiting for the scheduled turn instead of dropping it", func() {
			Consistently(drained).ShouldNot(BeClosed())
		})

		When("the in-flight scheduled turn finishes after shutdown starts", func() {
			BeforeEach(func() {
				releaseOnce.Do(func() {
					close(release)
				})
				Eventually(drained).Should(BeClosed())
			})

			It("should complete with OK instead of a cancellation error", func() {
				Expect(completer.completed.GetTerminalStatus()).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_OK))
			})

			It("should preserve the original request id", func() {
				Expect(completer.completed.GetRequestId()).To(Equal(requestID))
			})

			It("should run without a cancelled context", func() {
				Expect(terminalText).To(Equal("completed"))
			})
		})
	})
})

// fakeScheduledConn is a test double for acpEphemeralConn that lets tests
// control the Prompt return values and expose a Done channel they close
// themselves.
type fakeScheduledConn struct {
	promptResp acp.PromptResponse
	promptErr  error
	doneCh     chan struct{}
}

func newFakeScheduledConn() *fakeScheduledConn {
	return &fakeScheduledConn{doneCh: make(chan struct{})}
}

func (f *fakeScheduledConn) Prompt(_ context.Context, _ acp.PromptRequest) (acp.PromptResponse, error) {
	return f.promptResp, f.promptErr
}

func (f *fakeScheduledConn) Done() <-chan struct{} { return f.doneCh }

// fakeScheduledConnSpawn returns a scheduledTurnSpawnFn that uses the provided
// fakeScheduledConn and calls cleanupFn once — and only once — when cleanup() is
// invoked. It returns the total number of times cleanup() was externally called
// via the *int32 pointer.
func fakeScheduledConnSpawn(conn *fakeScheduledConn, innerCalls *int32) func(ctx context.Context, page, requestID string, maxTurns int32, allowedTools []string, cancelTurn context.CancelFunc) (*scheduledEphemeralConnection, func(), error) {
	var once sync.Once
	return func(_ context.Context, page, _ string, maxTurns int32, allowedTools []string, cancelTurn context.CancelFunc) (*scheduledEphemeralConnection, func(), error) {
		client := newScheduledTurnClient(page, maxTurns, allowedTools, cancelTurn)
		sec := &scheduledEphemeralConnection{
			connection: conn,
			sessionID:  "fake-session",
			client:     client,
		}
		cleanup := func() {
			once.Do(func() {
				atomic.AddInt32(innerCalls, 1)
			})
		}
		return sec, cleanup, nil
	}
}

var _ = Describe("poolDaemon drainBackgroundTasks with zero timeout", func() {
	Describe("when backgroundTaskDrainTimeout is zero and the done channel is already closed", func() {
		var (
			status apiv1.ScheduleStatus
			msg    string
		)

		BeforeEach(func() {
			// zero value → falls back to defaultBackgroundTaskDrainTimeout
			daemon := &poolDaemon{}
			doneCh := make(chan struct{})
			close(doneCh)
			status, msg = daemon.drainBackgroundTasks(context.Background(), doneCh)
		})

		It("should return SCHEDULE_STATUS_OK", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_OK))
		})

		It("should return an empty error message", func() {
			Expect(msg).To(BeEmpty())
		})
	})
})

var _ = Describe("poolDaemon executeScheduledTurn", func() {
	Describe("when the ephemeral spawn fails", func() {
		var (
			status apiv1.ScheduleStatus
			msg    string
		)

		BeforeEach(func() {
			daemon := &poolDaemon{
				scheduledTurnSpawnFn: func(_ context.Context, _, _ string, _ int32, _ []string, _ context.CancelFunc) (*scheduledEphemeralConnection, func(), error) {
					return nil, nil, errors.New("agent binary not found")
				},
			}
			status, msg, _, _ = daemon.executeScheduledTurn(context.Background(), &apiv1.ScheduledTurnRequest{
				RequestId: "req-spawn-fail",
				Page:      "test-page",
				Prompt:    "do something",
			})
		})

		It("should return SCHEDULE_STATUS_ERROR", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))
		})

		It("should include 'spawn failed' in the error message", func() {
			Expect(msg).To(ContainSubstring("spawn failed"))
		})
	})

	Describe("when spawn and prompt succeed and the done channel closes before the drain window", func() {
		var (
			status        apiv1.ScheduleStatus
			msg           string
			innerCalls    int32
			drainerCalled bool
		)

		BeforeEach(func() {
			innerCalls = 0
			drainerCalled = false
			fakeConn := newFakeScheduledConn()
			close(fakeConn.doneCh) // agent exits immediately

			daemon := &poolDaemon{
				scheduledTurnSpawnFn: fakeScheduledConnSpawn(fakeConn, &innerCalls),
				backgroundTaskDrainer: func(ctx context.Context, done <-chan struct{}) (apiv1.ScheduleStatus, string) {
					drainerCalled = true
					// done channel should already be closed
					select {
					case <-done:
						return apiv1.ScheduleStatus_SCHEDULE_STATUS_OK, ""
					default:
						return apiv1.ScheduleStatus_SCHEDULE_STATUS_WARN, "done not closed"
					}
				},
			}
			status, msg, _, _ = daemon.executeScheduledTurn(context.Background(), &apiv1.ScheduledTurnRequest{
				RequestId: "req-drain-ok",
				Page:      "test-page",
				Prompt:    "background work",
			})
		})

		It("should return SCHEDULE_STATUS_OK", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_OK))
		})

		It("should return an empty error message", func() {
			Expect(msg).To(BeEmpty())
		})

		It("should call the injected backgroundTaskDrainer", func() {
			Expect(drainerCalled).To(BeTrue())
		})

		It("should call cleanup inner logic exactly once despite two outer calls", func() {
			// executeScheduledTurn calls cleanup() explicitly then via defer —
			// the sync.Once inside fakeScheduledConnSpawn ensures the inner
			// operation only runs once.
			Expect(atomic.LoadInt32(&innerCalls)).To(Equal(int32(1)))
		})
	})

	Describe("when spawn and prompt succeed and the parent context is cancelled before drain", func() {
		var (
			status apiv1.ScheduleStatus
			msg    string
		)

		BeforeEach(func() {
			var innerCalls int32
			fakeConn := newFakeScheduledConn()
			// doneCh stays open so the drain sees only the cancelled ctx

			ctx, cancel := context.WithCancel(context.Background())
			cancel() // pre-cancel so drain immediately detects shutdown

			daemon := &poolDaemon{
				scheduledTurnSpawnFn: fakeScheduledConnSpawn(fakeConn, &innerCalls),
				backgroundTaskDrainer: func(ctx context.Context, done <-chan struct{}) (apiv1.ScheduleStatus, string) {
					if ctx.Err() != nil {
						return apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR, "shutting down before background tasks completed"
					}
					return apiv1.ScheduleStatus_SCHEDULE_STATUS_OK, ""
				},
			}
			status, msg, _, _ = daemon.executeScheduledTurn(ctx, &apiv1.ScheduledTurnRequest{
				RequestId: "req-drain-error",
				Page:      "test-page",
				Prompt:    "background work",
			})
		})

		It("should return SCHEDULE_STATUS_ERROR", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))
		})

		It("should mention shutting down in the error message", func() {
			Expect(msg).To(ContainSubstring("shutting down"))
		})
	})

	Describe("when prompt returns an error with a live parent context", func() {
		var (
			status apiv1.ScheduleStatus
			msg    string
		)

		BeforeEach(func() {
			var innerCalls int32
			fakeConn := newFakeScheduledConn()
			fakeConn.promptErr = errors.New("connection reset by peer")

			daemon := &poolDaemon{
				scheduledTurnSpawnFn: fakeScheduledConnSpawn(fakeConn, &innerCalls),
			}
			status, msg, _, _ = daemon.executeScheduledTurn(context.Background(), &apiv1.ScheduledTurnRequest{
				RequestId: "req-prompt-err",
				Page:      "test-page",
				Prompt:    "do something",
			})
		})

		It("should return SCHEDULE_STATUS_ERROR", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))
		})

		It("should include 'prompt failed' in the error message", func() {
			Expect(msg).To(ContainSubstring("prompt failed"))
		})

		It("should include the underlying error in the message", func() {
			Expect(msg).To(ContainSubstring("connection reset by peer"))
		})
	})

	Describe("when prompt returns an error and parent context is already cancelled", func() {
		var (
			status apiv1.ScheduleStatus
			msg    string
		)

		BeforeEach(func() {
			var innerCalls int32
			fakeConn := newFakeScheduledConn()
			fakeConn.promptErr = errors.New("context canceled")

			ctx, cancel := context.WithCancel(context.Background())
			cancel() // pre-cancel to simulate pool shutdown

			daemon := &poolDaemon{
				scheduledTurnSpawnFn: fakeScheduledConnSpawn(fakeConn, &innerCalls),
			}
			status, msg, _, _ = daemon.executeScheduledTurn(ctx, &apiv1.ScheduledTurnRequest{
				RequestId: "req-prompt-shutdown",
				Page:      "test-page",
				Prompt:    "do something",
			})
		})

		It("should return SCHEDULE_STATUS_ERROR", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))
		})

		It("should report that the turn was interrupted by shutdown", func() {
			Expect(msg).To(ContainSubstring("shutting down before turn completed"))
		})
	})

	Describe("when the client hits max turns during the prompt", func() {
		var (
			status     apiv1.ScheduleStatus
			msg        string
			chunkCount int32
			msgCount   int32
		)

		BeforeEach(func() {
			fakeConn := newFakeScheduledConn()

			daemon := &poolDaemon{
				scheduledTurnSpawnFn: func(_ context.Context, page, _ string, maxTurns int32, allowedTools []string, cancelTurn context.CancelFunc) (*scheduledEphemeralConnection, func(), error) {
					client := newScheduledTurnClient(page, 1, allowedTools, cancelTurn)
					// Trigger HitLimit via the fallback path: one ToolCall (no messageId
					// seen) with maxTurns=1 is sufficient to trip the limit.
					_ = client.SessionUpdate(context.Background(), acp.SessionNotification{
						SessionId: "s",
						Update:    acp.StartToolCall("tc-limit", "Read"),
					})
					sec := &scheduledEphemeralConnection{
						connection: fakeConn,
						sessionID:  "fake-session",
						client:     client,
					}
					return sec, func() {}, nil
				},
			}
			status, msg, chunkCount, msgCount = daemon.executeScheduledTurn(context.Background(), &apiv1.ScheduledTurnRequest{
				RequestId: "req-max-turns",
				Page:      "test-page",
				MaxTurns:  1,
				Prompt:    "do something",
			})
		})

		It("should return SCHEDULE_STATUS_MAX_TURNS", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_MAX_TURNS))
		})

		It("should mention max_turns in the message", func() {
			Expect(msg).To(ContainSubstring("max_turns"))
		})

		It("should return zero chunk_count (no AgentMessageChunks were sent)", func() {
			Expect(chunkCount).To(Equal(int32(0)))
		})

		It("should return zero message_count (no messageId was seen)", func() {
			Expect(msgCount).To(Equal(int32(0)))
		})
	})

	Describe("when the agent turn ends with an error stop reason", func() {
		var (
			status apiv1.ScheduleStatus
			msg    string
		)

		BeforeEach(func() {
			fakeConn := newFakeScheduledConn()
			fakeConn.promptResp = acp.PromptResponse{StopReason: "error"}
			close(fakeConn.doneCh)

			var innerCalls int32
			daemon := &poolDaemon{
				scheduledTurnSpawnFn: fakeScheduledConnSpawn(fakeConn, &innerCalls),
			}
			status, msg, _, _ = daemon.executeScheduledTurn(context.Background(), &apiv1.ScheduledTurnRequest{
				RequestId: "req-error-stop",
				Page:      "test-page",
				Prompt:    "do something",
			})
		})

		It("should return SCHEDULE_STATUS_ERROR", func() {
			Expect(status).To(Equal(apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR))
		})

		It("should include the stop reason in the message", func() {
			Expect(msg).To(ContainSubstring(`"error"`))
		})
	})
})

type recordingScheduledTurnCompleter struct {
	completed *apiv1.CompleteScheduledTurnRequest
}

func (*recordingScheduledTurnCompleter) SubscribeScheduledTurns(context.Context, *apiv1.SubscribeScheduledTurnsRequest) (apiv1connect.ScheduledTurnServiceSubscribeScheduledTurnsClientStream, error) {
	return apiv1connect.ScheduledTurnServiceSubscribeScheduledTurnsClientStream{}, nil
}

func (c *recordingScheduledTurnCompleter) CompleteScheduledTurn(_ context.Context, req *apiv1.CompleteScheduledTurnRequest) (*apiv1.CompleteScheduledTurnResponse, error) {
	c.completed = req
	return &apiv1.CompleteScheduledTurnResponse{}, nil
}

type scheduledTurnStreamer struct {
	apiv1connect.UnimplementedScheduledTurnServiceHandler
	requests  []*apiv1.ScheduledTurnRequest
	completed *apiv1.CompleteScheduledTurnRequest
}

func (h *scheduledTurnStreamer) SubscribeScheduledTurns(_ context.Context, _ *apiv1.SubscribeScheduledTurnsRequest, stream apiv1connect.ScheduledTurnServiceSubscribeScheduledTurnsServerStream) error {
	for _, req := range h.requests {
		if err := stream.Send(req); err != nil {
			return err
		}
	}
	return nil
}

func (h *scheduledTurnStreamer) CompleteScheduledTurn(_ context.Context, req *apiv1.CompleteScheduledTurnRequest) (*apiv1.CompleteScheduledTurnResponse, error) {
	h.completed = req
	return &apiv1.CompleteScheduledTurnResponse{}, nil
}

var _ = Describe("spawnEphemeralAgent when the binary exits before the ACP handshake", func() {
	Describe("when useSystemd is false and the binary exits immediately", func() {
		var (
			spawnErr    error
			trueCmdPath string
		)

		BeforeEach(func() {
			// Write a script that exits with status 0 immediately (the
			// environment-neutrality point: /bin/true is absent on some
			// NixOS systems, but /bin/sh exists on Linux). The ACP
			// Initialize call will see EOF on stdout and return an error,
			// causing spawnEphemeralAgent to call cleanup() — which
			// exercises the sync.Once-wrapped cleanupOnce.Do block.
			dir := GinkgoT().TempDir()
			trueCmdPath = filepath.Join(dir, "exit-now")
			script := "#!/bin/sh\nexit 0\n"
			Expect(os.WriteFile(trueCmdPath, []byte(script), 0o755)).NotTo(HaveOccurred())

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()

			client := newScheduledTurnClient("test-page", 3, nil, func() {})
			daemon := &poolDaemon{
				agentPath:  trueCmdPath,
				useSystemd: false,
			}
			_, spawnErr = daemon.spawnEphemeralAgent(ctx, client, "test-unit-", "cleanuponce-test")
		})

		It("should return an error", func() {
			Expect(spawnErr).To(HaveOccurred())
		})

		It("should mention ACP handshake in the error", func() {
			Expect(spawnErr).To(MatchError(ContainSubstring("ACP handshake")))
		})
	})
})
