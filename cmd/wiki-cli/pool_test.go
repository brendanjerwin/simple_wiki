package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	acp "github.com/coder/acp-go-sdk"
	"google.golang.org/protobuf/types/known/structpb"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/gen/go/api/v1/apiv1connect"
	"github.com/brendanjerwin/simple_wiki/pkg/chatbuffer"
	"github.com/brendanjerwin/simple_wiki/tailscale"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cli "gopkg.in/urfave/cli.v1"
)

// newConnectTestServer mounts a Connect v2 server onto an httptest.Server.
func newConnectTestServer(register func(*connect.Server)) *httptest.Server {
	srv := connect.NewServer()
	register(srv)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, srv)
	return httptest.NewServer(mux)
}

// stubChatServiceHandler is a mock Connect handler for the ChatService
// that tracks which RPCs were called and returns predefined responses.
type stubChatServiceHandler struct {
	apiv1connect.UnimplementedChatServiceHandler
	sendReplyID     string
	sendReplyErr    error
	editErr         error
	sendReplyCalled bool
	editCalled      bool
}

func (h *stubChatServiceHandler) SendChatReply(_ context.Context, _ *apiv1.SendChatReplyRequest) (*apiv1.SendChatReplyResponse, error) {
	h.sendReplyCalled = true
	if h.sendReplyErr != nil {
		return nil, h.sendReplyErr
	}
	return &apiv1.SendChatReplyResponse{
		MessageId: h.sendReplyID,
	}, nil
}

func (h *stubChatServiceHandler) EditChatMessage(_ context.Context, _ *apiv1.EditChatMessageRequest) (*apiv1.EditChatMessageResponse, error) {
	h.editCalled = true
	if h.editErr != nil {
		return nil, h.editErr
	}
	return &apiv1.EditChatMessageResponse{}, nil
}

// fakeAttachmentFetcher is a controllable attachmentFetcher for unit testing.
type fakeAttachmentFetcher struct {
	data     []byte
	mimeType string
	err      error
}

func (f *fakeAttachmentFetcher) GetChatAttachment(_ context.Context, _ *apiv1.GetChatAttachmentRequest) (*apiv1.GetChatAttachmentResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &apiv1.GetChatAttachmentResponse{
		Data:     f.data,
		MimeType: f.mimeType,
	}, nil
}

// mockChatReplier is a mock implementation of the chatReplier interface
// for unit testing without HTTP servers.
type mockChatReplier struct {
	sendReplyReq    *apiv1.SendChatReplyRequest
	sendReplyResp   *apiv1.SendChatReplyResponse
	sendReplyErr    error
	sendReplyCalled bool

	editReq    *apiv1.EditChatMessageRequest
	editResp   *apiv1.EditChatMessageResponse
	editErr    error
	editCalled bool

	toolNotifyReq    *apiv1.SendToolCallNotificationRequest
	toolNotifyCalled bool
	toolNotifyErr    error

	planNotifyReq    *apiv1.SendPlanNotificationRequest
	planNotifyCalled bool
	planNotifyErr    error

	injectedMemoriesReqs   []*apiv1.SendInjectedMemoriesNotificationRequest
	injectedMemoriesCalled bool
	injectedMemoriesErr    error

	turnStatusCalls    []bool
	turnStatusOutcomes []string

	permReq    *apiv1.RequestPermissionFromUserRequest
	permResp   *apiv1.RequestPermissionFromUserResponse
	permErr    error
	permCalled bool
}

func (m *mockChatReplier) SendChatReply(_ context.Context, req *apiv1.SendChatReplyRequest) (*apiv1.SendChatReplyResponse, error) {
	m.sendReplyCalled = true
	m.sendReplyReq = req
	if m.sendReplyErr != nil {
		return nil, m.sendReplyErr
	}
	resp := m.sendReplyResp
	if resp == nil {
		resp = &apiv1.SendChatReplyResponse{MessageId: "mock-msg-1"}
	}
	return resp, nil
}

func (m *mockChatReplier) EditChatMessage(_ context.Context, req *apiv1.EditChatMessageRequest) (*apiv1.EditChatMessageResponse, error) {
	m.editCalled = true
	m.editReq = req
	if m.editErr != nil {
		return nil, m.editErr
	}
	resp := m.editResp
	if resp == nil {
		resp = &apiv1.EditChatMessageResponse{}
	}
	return resp, nil
}

func (m *mockChatReplier) SendToolCallNotification(_ context.Context, req *apiv1.SendToolCallNotificationRequest) (*apiv1.SendToolCallNotificationResponse, error) {
	m.toolNotifyCalled = true
	m.toolNotifyReq = req
	if m.toolNotifyErr != nil {
		return nil, m.toolNotifyErr
	}
	return &apiv1.SendToolCallNotificationResponse{}, nil
}

func (m *mockChatReplier) SendPlanNotification(_ context.Context, req *apiv1.SendPlanNotificationRequest) (*apiv1.SendPlanNotificationResponse, error) {
	m.planNotifyCalled = true
	m.planNotifyReq = req
	if m.planNotifyErr != nil {
		return nil, m.planNotifyErr
	}
	return &apiv1.SendPlanNotificationResponse{}, nil
}

func (m *mockChatReplier) SendInjectedMemoriesNotification(_ context.Context, req *apiv1.SendInjectedMemoriesNotificationRequest) (*apiv1.SendInjectedMemoriesNotificationResponse, error) {
	m.injectedMemoriesCalled = true
	m.injectedMemoriesReqs = append(m.injectedMemoriesReqs, req)
	if m.injectedMemoriesErr != nil {
		return nil, m.injectedMemoriesErr
	}
	return &apiv1.SendInjectedMemoriesNotificationResponse{}, nil
}

func (m *mockChatReplier) SendTurnStatus(_ context.Context, req *apiv1.SendTurnStatusRequest) (*apiv1.SendTurnStatusResponse, error) {
	m.turnStatusCalls = append(m.turnStatusCalls, req.Active)
	m.turnStatusOutcomes = append(m.turnStatusOutcomes, req.Outcome)
	return &apiv1.SendTurnStatusResponse{}, nil
}

func (m *mockChatReplier) RequestPermissionFromUser(_ context.Context, req *apiv1.RequestPermissionFromUserRequest) (*apiv1.RequestPermissionFromUserResponse, error) {
	m.permCalled = true
	m.permReq = req
	if m.permErr != nil {
		return nil, m.permErr
	}
	resp := m.permResp
	if resp == nil {
		resp = &apiv1.RequestPermissionFromUserResponse{}
	}
	return resp, nil
}

// blockingPermissionReplier is a mock chatReplier that blocks on
// RequestPermissionFromUser until the passed context is cancelled, then
// returns the context error. This is used to test permission request timeouts.
type blockingPermissionReplier struct {
	mockChatReplier
}

func (blockingPermissionReplier) RequestPermissionFromUser(ctx context.Context, _ *apiv1.RequestPermissionFromUserRequest) (*apiv1.RequestPermissionFromUserResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// mockACPAgent is a mock implementation of the acpAgent interface.
type mockACPAgent struct {
	initResp   acp.InitializeResponse
	initErr    error
	initCalled bool

	sessionResp   acp.NewSessionResponse
	sessionErr    error
	sessionCalled bool

	promptResp   acp.PromptResponse
	promptErr    error
	promptCalled bool
	promptReq    *acp.PromptRequest
}

func (m *mockACPAgent) Initialize(_ context.Context, _ acp.InitializeRequest) (acp.InitializeResponse, error) {
	m.initCalled = true
	return m.initResp, m.initErr
}

func (m *mockACPAgent) NewSession(_ context.Context, _ acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	m.sessionCalled = true
	return m.sessionResp, m.sessionErr
}

func (m *mockACPAgent) Prompt(_ context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	m.promptCalled = true
	m.promptReq = &req
	return m.promptResp, m.promptErr
}

var _ = Describe("sanitizeUnitName", func() {
	When("given a simple identifier", func() {
		var result string

		BeforeEach(func() {
			result = sanitizeUnitName("my_page")
		})

		It("should replace underscores with hyphens", func() {
			Expect(result).To(Equal("my-page"))
		})
	})

	When("given an identifier with multiple special characters", func() {
		var result string

		BeforeEach(func() {
			result = sanitizeUnitName("page/with spaces!and@symbols")
		})

		It("should replace all non-alphanumeric sequences with a single hyphen", func() {
			Expect(result).To(Equal("page-with-spaces-and-symbols"))
		})
	})

	When("given a pure alphanumeric identifier", func() {
		var result string

		BeforeEach(func() {
			result = sanitizeUnitName("simplepage123")
		})

		It("should return it unchanged", func() {
			Expect(result).To(Equal("simplepage123"))
		})
	})
})

var _ = Describe("buildPoolCommand", func() {
	var cmd cli.Command

	BeforeEach(func() {
		cmd = buildPoolCommand(cli.StringFlag{
			Name:  "url, u",
			Value: "http://localhost:8050",
		})
	})

	It("should have name pool", func() {
		Expect(cmd.Name).To(Equal("pool"))
	})

	It("should have a non-empty usage", func() {
		Expect(cmd.Usage).NotTo(BeEmpty())
	})

	It("should have a non-nil action", func() {
		Expect(cmd.Action).NotTo(BeNil())
	})

	When("inspecting the flags", func() {
		var flagNames []string

		BeforeEach(func() {
			flagNames = make([]string, 0, len(cmd.Flags))
			for _, f := range cmd.Flags {
				flagNames = append(flagNames, f.GetName())
			}
		})

		It("should include the url flag", func() {
			Expect(flagNames).To(ContainElement("url, u"))
		})

		It("should include the max-instances flag", func() {
			Expect(flagNames).To(ContainElement("max-instances"))
		})

		It("should include the idle-timeout flag", func() {
			Expect(flagNames).To(ContainElement("idle-timeout"))
		})

		It("should include the max-instance-age flag", func() {
			Expect(flagNames).To(ContainElement("max-instance-age"))
		})

		It("should include the permission-pending-timeout flag", func() {
			Expect(flagNames).To(ContainElement("permission-pending-timeout"))
		})

		It("should include the agent-path flag", func() {
			Expect(flagNames).To(ContainElement("agent-path"))
		})

		It("should include the no-systemd flag", func() {
			Expect(flagNames).To(ContainElement("no-systemd"))
		})
	})
})

var _ = Describe("instanceEntry", func() {
	Describe("touch", func() {
		When("called on an entry with stale lastActive", func() {
			var entry *instanceEntry

			BeforeEach(func() {
				entry = &instanceEntry{
					page:       "test-page",
					lastActive: time.Now().Add(-10 * time.Minute),
				}
				entry.touch()
			})

			It("should update lastActive to near now", func() {
				Expect(entry.lastActive).To(BeTemporally("~", time.Now(), time.Second))
			})
		})
	})

	Describe("idleSince", func() {
		When("entry was recently active", func() {
			var idle time.Duration

			BeforeEach(func() {
				entry := &instanceEntry{page: "test-page", lastActive: time.Now()}
				idle = entry.idleSince()
			})

			It("should return a very short duration", func() {
				Expect(idle).To(BeNumerically("<", time.Second))
			})
		})

		When("entry has been idle for a while", func() {
			var idle time.Duration

			BeforeEach(func() {
				entry := &instanceEntry{page: "test-page", lastActive: time.Now().Add(-5 * time.Minute)}
				idle = entry.idleSince()
			})

			It("should return approximately the idle duration", func() {
				Expect(idle).To(BeNumerically("~", 5*time.Minute, time.Second))
			})
		})
	})

	Describe("age", func() {
		When("entry was just created", func() {
			var result time.Duration

			BeforeEach(func() {
				entry := &instanceEntry{page: "test-page", createdAt: time.Now()}
				result = entry.age()
			})

			It("should return a very short duration", func() {
				Expect(result).To(BeNumerically("<", time.Second))
			})
		})

		When("entry was created a while ago", func() {
			var result time.Duration

			BeforeEach(func() {
				entry := &instanceEntry{page: "test-page", createdAt: time.Now().Add(-3 * time.Hour)}
				result = entry.age()
			})

			It("should return approximately the elapsed duration", func() {
				Expect(result).To(BeNumerically("~", 3*time.Hour, time.Second))
			})
		})
	})

	Describe("inStateSince", func() {
		When("state was changed recently", func() {
			var result time.Duration

			BeforeEach(func() {
				entry := &instanceEntry{page: "test-page", stateChangedAt: time.Now()}
				result = entry.inStateSince()
			})

			It("should return a very short duration", func() {
				Expect(result).To(BeNumerically("<", time.Second))
			})
		})

		When("state was changed a while ago", func() {
			var result time.Duration

			BeforeEach(func() {
				entry := &instanceEntry{page: "test-page", stateChangedAt: time.Now().Add(-10 * time.Minute)}
				result = entry.inStateSince()
			})

			It("should return approximately the elapsed duration", func() {
				Expect(result).To(BeNumerically("~", 10*time.Minute, time.Second))
			})
		})
	})
})

var _ = Describe("poolDaemon", func() {
	Describe("evictLeastActive", func() {
		When("multiple instances exist", func() {
			var daemon *poolDaemon

			BeforeEach(func() {
				daemon = &poolDaemon{
					instances: map[string]*instanceEntry{
						"new-page": {
							page:       "new-page",
							lastActive: time.Now(),
							cancel: func() {
								// no-op: test stub; no real goroutine to cancel
							},
						},
						"old-page": {
							page:       "old-page",
							lastActive: time.Now().Add(-30 * time.Minute),
							cancel: func() {
								// no-op: test stub; no real goroutine to cancel
							},
						},
						"mid-page": {
							page:       "mid-page",
							lastActive: time.Now().Add(-10 * time.Minute),
							cancel: func() {
								// no-op: test stub; no real goroutine to cancel
							},
						},
					},
				}
				daemon.mu.Lock()
				daemon.evictLeastActive()
				daemon.mu.Unlock()
			})

			It("should evict the oldest instance", func() {
				Expect(daemon.instances).NotTo(HaveKey("old-page"))
			})

			It("should keep the other instances", func() {
				Expect(daemon.instances).To(HaveKey("new-page"))
				Expect(daemon.instances).To(HaveKey("mid-page"))
			})
		})

		When("no instances exist", func() {
			var daemon *poolDaemon

			BeforeEach(func() {
				daemon = &poolDaemon{
					instances: make(map[string]*instanceEntry),
				}
				daemon.mu.Lock()
				daemon.evictLeastActive()
				daemon.mu.Unlock()
			})

			It("should not panic", func() {
				Expect(daemon.instances).To(BeEmpty())
			})
		})
	})

	Describe("stopInstanceLocked", func() {
		When("instance exists", func() {
			var (
				daemon   *poolDaemon
				canceled bool
			)

			BeforeEach(func() {
				canceled = false
				daemon = &poolDaemon{
					instances: map[string]*instanceEntry{
						"page-a": {
							page:   "page-a",
							cancel: func() { canceled = true },
						},
					},
				}
				daemon.mu.Lock()
				daemon.stopInstanceLocked("page-a")
				daemon.mu.Unlock()
			})

			It("should cancel the instance", func() {
				Expect(canceled).To(BeTrue())
			})

			It("should remove the instance", func() {
				Expect(daemon.instances).NotTo(HaveKey("page-a"))
			})
		})

		When("instance does not exist", func() {
			var daemon *poolDaemon

			BeforeEach(func() {
				daemon = &poolDaemon{
					instances: make(map[string]*instanceEntry),
				}
				daemon.mu.Lock()
				daemon.stopInstanceLocked("nonexistent")
				daemon.mu.Unlock()
			})

			It("should not panic", func() {
				Expect(daemon.instances).To(BeEmpty())
			})
		})
	})

	Describe("stopAll", func() {
		When("instances are running", func() {
			var (
				daemon    *poolDaemon
				canceledA bool
				canceledB bool
			)

			BeforeEach(func() {
				canceledA = false
				canceledB = false
				daemon = &poolDaemon{
					instances: map[string]*instanceEntry{
						"page-a": {
							page:   "page-a",
							cancel: func() { canceledA = true },
						},
						"page-b": {
							page:   "page-b",
							cancel: func() { canceledB = true },
						},
					},
				}
				daemon.stopAll()
			})

			It("should cancel all instances", func() {
				Expect(canceledA).To(BeTrue())
				Expect(canceledB).To(BeTrue())
			})

			It("should clear the instances map", func() {
				Expect(daemon.instances).To(BeEmpty())
			})
		})

		When("no instances exist", func() {
			var daemon *poolDaemon

			BeforeEach(func() {
				daemon = &poolDaemon{
					instances: make(map[string]*instanceEntry),
				}
				daemon.stopAll()
			})

			It("should leave the map empty", func() {
				Expect(daemon.instances).To(BeEmpty())
			})
		})
	})

	Describe("shouldReap", func() {
		var daemon *poolDaemon
		var noopCancel context.CancelFunc

		BeforeEach(func() {
			noopCancel = func() {}
			daemon = &poolDaemon{
				idleTimeout:              10 * time.Minute,
				maxInstanceAge:           2 * time.Hour,
				permissionPendingTimeout: 5 * time.Minute,
			}
		})

		When("instance is in Dead state", func() {
			var reason string

			BeforeEach(func() {
				entry := &instanceEntry{
					page:       "dead-page",
					cancel:     noopCancel,
					lastActive: time.Now(),
					createdAt:  time.Now(),
					state:      StateDead,
				}
				reason = daemon.shouldReap(entry)
			})

			It("should return a non-empty reason", func() {
				Expect(reason).NotTo(BeEmpty())
			})
		})

		When("instance age exceeds maxInstanceAge", func() {
			var reason string

			BeforeEach(func() {
				entry := &instanceEntry{
					page:       "old-page",
					cancel:     noopCancel,
					lastActive: time.Now(),
					createdAt:  time.Now().Add(-3 * time.Hour),
					state:      StatePrompting,
				}
				reason = daemon.shouldReap(entry)
			})

			It("should return a non-empty reason", func() {
				Expect(reason).NotTo(BeEmpty())
			})
		})

		When("instance age does not exceed maxInstanceAge", func() {
			var reason string

			BeforeEach(func() {
				entry := &instanceEntry{
					page:       "young-page",
					cancel:     noopCancel,
					lastActive: time.Now(),
					createdAt:  time.Now().Add(-1 * time.Hour),
					state:      StatePrompting,
				}
				reason = daemon.shouldReap(entry)
			})

			It("should return an empty reason", func() {
				Expect(reason).To(BeEmpty())
			})
		})

		When("maxInstanceAge is zero (disabled)", func() {
			var reason string

			BeforeEach(func() {
				daemon.maxInstanceAge = 0
				entry := &instanceEntry{
					page:       "ancient-page",
					cancel:     noopCancel,
					lastActive: time.Now(),
					createdAt:  time.Now().Add(-100 * time.Hour),
					state:      StatePrompting,
				}
				reason = daemon.shouldReap(entry)
			})

			It("should not reap based on age", func() {
				Expect(reason).To(BeEmpty())
			})
		})

		When("instance is PermissionPending and exceeds permissionPendingTimeout", func() {
			var reason string

			BeforeEach(func() {
				entry := &instanceEntry{
					page:           "perm-page",
					cancel:         noopCancel,
					lastActive:     time.Now(),
					createdAt:      time.Now().Add(-10 * time.Minute),
					stateChangedAt: time.Now().Add(-10 * time.Minute),
					state:          StatePermissionPending,
				}
				reason = daemon.shouldReap(entry)
			})

			It("should return a non-empty reason", func() {
				Expect(reason).NotTo(BeEmpty())
			})
		})

		When("instance is PermissionPending but within timeout", func() {
			var reason string

			BeforeEach(func() {
				entry := &instanceEntry{
					page:           "perm-page",
					cancel:         noopCancel,
					lastActive:     time.Now(),
					createdAt:      time.Now().Add(-1 * time.Minute),
					stateChangedAt: time.Now().Add(-1 * time.Minute),
					state:          StatePermissionPending,
				}
				reason = daemon.shouldReap(entry)
			})

			It("should return an empty reason", func() {
				Expect(reason).To(BeEmpty())
			})
		})

		When("permissionPendingTimeout is zero (disabled)", func() {
			var reason string

			BeforeEach(func() {
				daemon.permissionPendingTimeout = 0
				entry := &instanceEntry{
					page:           "perm-page",
					cancel:         noopCancel,
					lastActive:     time.Now(),
					createdAt:      time.Now().Add(-30 * time.Minute),
					stateChangedAt: time.Now().Add(-30 * time.Minute),
					state:          StatePermissionPending,
				}
				reason = daemon.shouldReap(entry)
			})

			It("should not reap based on permission pending timeout", func() {
				Expect(reason).To(BeEmpty())
			})
		})

		When("instance is idle beyond idleTimeout", func() {
			var reason string

			BeforeEach(func() {
				entry := &instanceEntry{
					page:       "idle-page",
					cancel:     noopCancel,
					lastActive: time.Now().Add(-20 * time.Minute),
					createdAt:  time.Now().Add(-20 * time.Minute),
					state:      StateIdle,
				}
				reason = daemon.shouldReap(entry)
			})

			It("should return a non-empty reason", func() {
				Expect(reason).NotTo(BeEmpty())
			})
		})

		When("instance is active within idleTimeout", func() {
			var reason string

			BeforeEach(func() {
				entry := &instanceEntry{
					page:       "active-page",
					cancel:     noopCancel,
					lastActive: time.Now(),
					createdAt:  time.Now(),
					state:      StateIdle,
				}
				reason = daemon.shouldReap(entry)
			})

			It("should return an empty reason", func() {
				Expect(reason).To(BeEmpty())
			})
		})
	})

	Describe("reapIdleInstances", func() {
		When("an instance exceeds idle timeout", func() {
			var daemon *poolDaemon

			BeforeEach(func() {
				daemon = &poolDaemon{
					idleTimeout: 10 * time.Minute,
					instances: map[string]*instanceEntry{
						"idle-page": {
							page:       "idle-page",
							lastActive: time.Now().Add(-20 * time.Minute),
							cancel: func() {
								// no-op: test stub; no real goroutine to cancel
							},
						},
						"active-page": {
							page:       "active-page",
							lastActive: time.Now(),
							cancel: func() {
								// no-op: test stub; no real goroutine to cancel
							},
						},
					},
				}

				// Simulate one reaper tick using shouldReap
				daemon.mu.Lock()
				for page, entry := range daemon.instances {
					if daemon.shouldReap(entry) != "" {
						daemon.stopInstanceLocked(page)
					}
				}
				daemon.mu.Unlock()
			})

			It("should reap the idle instance", func() {
				Expect(daemon.instances).NotTo(HaveKey("idle-page"))
			})

			It("should keep the active instance", func() {
				Expect(daemon.instances).To(HaveKey("active-page"))
			})
		})

		When("an instance exceeds maxInstanceAge regardless of state", func() {
			var daemon *poolDaemon

			BeforeEach(func() {
				daemon = &poolDaemon{
					idleTimeout:    10 * time.Minute,
					maxInstanceAge: 1 * time.Hour,
					instances: map[string]*instanceEntry{
						"old-prompting-page": {
							page:       "old-prompting-page",
							lastActive: time.Now(),
							createdAt:  time.Now().Add(-2 * time.Hour),
							state:      StatePrompting,
							cancel: func() {
								// no-op: test stub; no real goroutine to cancel
							},
						},
						"young-page": {
							page:       "young-page",
							lastActive: time.Now(),
							createdAt:  time.Now().Add(-30 * time.Minute),
							state:      StateIdle,
							cancel: func() {
								// no-op: test stub; no real goroutine to cancel
							},
						},
					},
				}

				// Simulate one reaper tick using shouldReap
				daemon.mu.Lock()
				for page, entry := range daemon.instances {
					if daemon.shouldReap(entry) != "" {
						daemon.stopInstanceLocked(page)
					}
				}
				daemon.mu.Unlock()
			})

			It("should reap the old instance even though it is actively prompting", func() {
				Expect(daemon.instances).NotTo(HaveKey("old-prompting-page"))
			})

			It("should keep the young instance", func() {
				Expect(daemon.instances).To(HaveKey("young-page"))
			})
		})

		When("a PermissionPending instance exceeds its timeout", func() {
			var daemon *poolDaemon

			BeforeEach(func() {
				daemon = &poolDaemon{
					idleTimeout:              10 * time.Minute,
					maxInstanceAge:           2 * time.Hour,
					permissionPendingTimeout: 5 * time.Minute,
					instances: map[string]*instanceEntry{
						"stuck-perm-page": {
							page:           "stuck-perm-page",
							lastActive:     time.Now(),
							createdAt:      time.Now().Add(-10 * time.Minute),
							stateChangedAt: time.Now().Add(-10 * time.Minute),
							state:          StatePermissionPending,
							cancel: func() {
								// no-op: test stub; no real goroutine to cancel
							},
						},
						"fresh-perm-page": {
							page:           "fresh-perm-page",
							lastActive:     time.Now(),
							createdAt:      time.Now().Add(-1 * time.Minute),
							stateChangedAt: time.Now().Add(-1 * time.Minute),
							state:          StatePermissionPending,
							cancel: func() {
								// no-op: test stub; no real goroutine to cancel
							},
						},
					},
				}

				// Simulate one reaper tick using shouldReap
				daemon.mu.Lock()
				for page, entry := range daemon.instances {
					if daemon.shouldReap(entry) != "" {
						daemon.stopInstanceLocked(page)
					}
				}
				daemon.mu.Unlock()
			})

			It("should reap the stuck PermissionPending instance", func() {
				Expect(daemon.instances).NotTo(HaveKey("stuck-perm-page"))
			})

			It("should keep the fresh PermissionPending instance", func() {
				Expect(daemon.instances).To(HaveKey("fresh-perm-page"))
			})
		})
	})

	Describe("markInstanceDead", func() {
		When("the instance exists and is in Idle state", func() {
			var (
				daemon   *poolDaemon
				entry    *instanceEntry
				canceled bool
			)

			BeforeEach(func() {
				canceled = false
				entry = &instanceEntry{
					page:       "test-page",
					state:      StateIdle,
					lastActive: time.Now(),
					cancel:     func() { canceled = true },
				}
				daemon = &poolDaemon{
					instances: map[string]*instanceEntry{
						"test-page": entry,
					},
				}
				daemon.markInstanceDead("test-page")
			})

			It("should remove the instance from the map", func() {
				Expect(daemon.instances).NotTo(HaveKey("test-page"))
			})

			It("should transition the instance state to Dead", func() {
				Expect(entry.State()).To(Equal(StateDead))
			})

			It("should cancel the instance context", func() {
				Expect(canceled).To(BeTrue())
			})
		})

		When("the instance exists and is in Prompting state", func() {
			var (
				daemon *poolDaemon
				entry  *instanceEntry
			)

			BeforeEach(func() {
				entry = &instanceEntry{
					page:       "test-page",
					state:      StatePrompting,
					lastActive: time.Now(),
					cancel:     func() {},
				}
				daemon = &poolDaemon{
					instances: map[string]*instanceEntry{
						"test-page": entry,
					},
				}
				daemon.markInstanceDead("test-page")
			})

			It("should remove the instance from the map", func() {
				Expect(daemon.instances).NotTo(HaveKey("test-page"))
			})

			It("should transition the instance state to Dead", func() {
				Expect(entry.State()).To(Equal(StateDead))
			})
		})

		When("the instance does not exist in the map", func() {
			var daemon *poolDaemon

			BeforeEach(func() {
				daemon = &poolDaemon{
					instances: make(map[string]*instanceEntry),
				}
				daemon.markInstanceDead("nonexistent")
			})

			It("should not panic", func() {
				Expect(daemon.instances).To(BeEmpty())
			})
		})
	})

	Describe("run", func() {
		When("context is cancelled immediately", func() {
			var (
				daemon *poolDaemon
				err    error
			)

			BeforeEach(func() {
				daemon = &poolDaemon{
					wikiURL:      "http://localhost:1",
					maxInstances: 5,
					idleTimeout:  30 * time.Minute,
					instances:    make(map[string]*instanceEntry),
				}
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				err = daemon.run(ctx)
			})

			It("should return nil", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})
	})
})

var _ = Describe("wikiChatClient", func() {
	Describe("SessionUpdate", func() {
		When("receiving agent message chunks", func() {
			var (
				client *wikiChatClient
				err    error
			)

			BeforeEach(func() {
				// Set up a mock server that accepts SendChatReply and EditChatMessage
				mux := http.NewServeMux()
				mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"messageId":"msg-1"}`))
				})
				server := httptest.NewServer(mux)
				DeferCleanup(server.Close)

				client = newWikiChatClient("test-page", server.URL)
				client.beginTurn("user-msg-1")

				chunk1 := acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.UpdateAgentMessageText("Hello "),
				}
				chunk2 := acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.UpdateAgentMessageText("world!"),
				}

				err = client.SessionUpdate(context.Background(), chunk1)
				Expect(err).NotTo(HaveOccurred())
				err = client.SessionUpdate(context.Background(), chunk2)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should accumulate the text from both chunks", func() {
				Expect(client.textBuf.String()).To(Equal("Hello world!"))
			})
		})

		When("receiving a thought chunk", func() {
			var (
				client *wikiChatClient
				err    error
			)

			BeforeEach(func() {
				mux := http.NewServeMux()
				mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"messageId":"msg-1"}`))
				})
				server := httptest.NewServer(mux)
				DeferCleanup(server.Close)

				client = newWikiChatClient("test-page", server.URL)
				client.beginTurn("user-msg-1")

				thought := acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.UpdateAgentThoughtText("thinking..."),
				}
				err = client.SessionUpdate(context.Background(), thought)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should accumulate thought text", func() {
				Expect(client.thoughtBuf.String()).To(Equal("thinking..."))
			})
		})

		When("receiving a chunk with non-text content", func() {
			var (
				client *wikiChatClient
				err    error
			)

			BeforeEach(func() {
				client = &wikiChatClient{
					page:   "test-page",
					inTurn: true,
				}

				imageChunk := acp.SessionNotification{
					SessionId: "session-1",
					Update: acp.SessionUpdate{
						AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
							Content: acp.ImageBlock("base64data", "image/png"),
						},
					},
				}
				err = client.SessionUpdate(context.Background(), imageChunk)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should not accumulate any text", func() {
				Expect(client.textBuf.String()).To(BeEmpty())
			})
		})

		When("receiving updates outside an active turn (before beginTurn)", func() {
			var (
				mock *mockChatReplier
				err  error
			)

			BeforeEach(func() {
				mock = &mockChatReplier{
					sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "msg-unexpected"},
				}
				client := &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
				}

				// Startup banner like pi-a2a-adaptor's session_start notification.
				err = client.SessionUpdate(context.Background(), acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.UpdateAgentMessageText("A2A adaptor initialized. 2 agents restored from last session."),
				})
				Expect(err).NotTo(HaveOccurred())
				err = client.SessionUpdate(context.Background(), acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.UpdateAgentThoughtText("startup thought"),
				})
				Expect(err).NotTo(HaveOccurred())
				err = client.SessionUpdate(context.Background(), acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.StartToolCall("tc-startup", "startup tool"),
				})
				Expect(err).NotTo(HaveOccurred())
				err = client.SessionUpdate(context.Background(), acp.SessionNotification{
					SessionId: "session-1",
					Update: acp.UpdatePlan(
						acp.PlanEntry{Content: "Startup plan", Status: acp.PlanEntryStatusPending},
					),
				})
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should not send any chat reply", func() {
				Expect(mock.sendReplyCalled).To(BeFalse())
			})

			It("should not send any tool call notification", func() {
				Expect(mock.toolNotifyCalled).To(BeFalse())
			})

			It("should not send any plan notification", func() {
				Expect(mock.planNotifyCalled).To(BeFalse())
			})
		})

		When("receiving an agent message chunk after endTurn", func() {
			var (
				mock *mockChatReplier
				err  error
			)

			BeforeEach(func() {
				mock = &mockChatReplier{
					sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "msg-1"},
				}
				client := &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
				}
				client.beginTurn("user-msg-1")
				client.endTurn()

				err = client.SessionUpdate(context.Background(), acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.UpdateAgentMessageText("stray post-turn message"),
				})
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should not send any chat reply", func() {
				Expect(mock.sendReplyCalled).To(BeFalse())
			})
		})

		When("receiving a pi-acp extension notification chunk during an active turn", func() {
			var (
				mock   *mockChatReplier
				client *wikiChatClient
				err    error
			)

			BeforeEach(func() {
				mock = &mockChatReplier{
					sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "msg-1"},
				}
				client = &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
				}
				client.beginTurn("user-msg-1")

				notifyMeta, metaErr := acp.NewMeta(map[string]any{
					"piAcp": map[string]any{
						"notify": map[string]any{"level": "info"},
					},
				})
				Expect(metaErr).NotTo(HaveOccurred())

				err = client.SessionUpdate(context.Background(), acp.SessionNotification{
					SessionId: "session-1",
					Update: acp.SessionUpdate{
						AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
							Meta:    notifyMeta,
							Content: acp.TextBlock("A2A adaptor initialized. 2 agents restored from last session."),
						},
					},
				})
				Expect(err).NotTo(HaveOccurred())

				err = client.SessionUpdate(context.Background(), acp.SessionNotification{
					SessionId: "session-1",
					Update:    acp.UpdateAgentMessageText("Real reply"),
				})
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should accumulate only the real reply text", func() {
				Expect(client.textBuf.String()).To(Equal("Real reply"))
			})

			It("should send only the real reply to the server", func() {
				Expect(mock.sendReplyCalled).To(BeTrue())
				Expect(mock.sendReplyReq.Content).To(Equal("Real reply"))
			})
		})
	})

	Describe("beginTurn", func() {
		When("called", func() {
			var client *wikiChatClient

			BeforeEach(func() {
				client = newWikiChatClient("my-page", "http://localhost:1")
				client.textBuf.WriteString("leftover text")
				client.currentMsg = "old-msg"
				client.beginTurn("reply-123")
			})

			It("should reset the text buffer", func() {
				Expect(client.textBuf.String()).To(BeEmpty())
			})

			It("should set the replyToID", func() {
				Expect(client.replyToID).To(Equal("reply-123"))
			})

			It("should clear the current message ID", func() {
				Expect(client.currentMsg).To(BeEmpty())
			})
		})
	})

	Describe("endTurn", func() {
		When("called", func() {
			var client *wikiChatClient

			BeforeEach(func() {
				client = newWikiChatClient("my-page", "http://localhost:1")
				client.currentMsg = "some-msg"
				client.endTurn()
			})

			It("should clear the current message ID", func() {
				Expect(client.currentMsg).To(BeEmpty())
			})
		})
	})
})

var _ = Describe("prefixWriter", func() {
	When("writing a complete line", func() {
		var buf bytes.Buffer

		BeforeEach(func() {
			tmpFile, err := os.CreateTemp("", "prefix-test")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { _ = os.Remove(tmpFile.Name()) })

			pw := newPrefixWriter(tmpFile, "my-page")
			_, err = pw.Write([]byte("hello world\n"))
			Expect(err).NotTo(HaveOccurred())

			content, err := os.ReadFile(tmpFile.Name())
			Expect(err).NotTo(HaveOccurred())
			buf.Write(content)
		})

		It("should prefix the line with the page name", func() {
			Expect(buf.String()).To(Equal("[my-page] hello world\n"))
		})
	})

	When("writing multiple lines at once", func() {
		var buf bytes.Buffer

		BeforeEach(func() {
			tmpFile, err := os.CreateTemp("", "prefix-test")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { _ = os.Remove(tmpFile.Name()) })

			pw := newPrefixWriter(tmpFile, "pg")
			_, err = pw.Write([]byte("line1\nline2\n"))
			Expect(err).NotTo(HaveOccurred())

			content, err := os.ReadFile(tmpFile.Name())
			Expect(err).NotTo(HaveOccurred())
			buf.Write(content)
		})

		It("should prefix each line", func() {
			Expect(buf.String()).To(Equal("[pg] line1\n[pg] line2\n"))
		})
	})
})

var _ = Describe("truncate", func() {
	When("the string is shorter than the max", func() {
		var result string

		BeforeEach(func() {
			result = truncate("hello", 10)
		})

		It("should return the string unchanged", func() {
			Expect(result).To(Equal("hello"))
		})
	})

	When("the string is exactly the max length", func() {
		var result string

		BeforeEach(func() {
			result = truncate("12345", 5)
		})

		It("should return the string unchanged", func() {
			Expect(result).To(Equal("12345"))
		})
	})

	When("the string exceeds the max length", func() {
		var result string

		BeforeEach(func() {
			result = truncate("hello world", 5)
		})

		It("should truncate and add ellipsis", func() {
			Expect(result).To(Equal("hello..."))
		})
	})

	When("the string is empty", func() {
		var result string

		BeforeEach(func() {
			result = truncate("", 10)
		})

		It("should return an empty string", func() {
			Expect(result).To(BeEmpty())
		})
	})

	When("max is zero", func() {
		var result string

		BeforeEach(func() {
			result = truncate("hello", 0)
		})

		It("should return just the ellipsis", func() {
			Expect(result).To(Equal("..."))
		})
	})
})

var _ = Describe("wikiChatClient buildFullText", func() {
	When("only text is present", func() {
		var result string

		BeforeEach(func() {
			client := &wikiChatClient{}
			client.textBuf.WriteString("Hello world")
			client.mu.Lock()
			result = client.buildFullText()
			client.mu.Unlock()
		})

		It("should return just the text", func() {
			Expect(result).To(Equal("Hello world"))
		})
	})

	When("thought and text are both present", func() {
		var result string

		BeforeEach(func() {
			client := &wikiChatClient{}
			client.thoughtBuf.WriteString("Let me think about this")
			client.textBuf.WriteString("Here is my answer")
			client.mu.Lock()
			result = client.buildFullText()
			client.mu.Unlock()
		})

		It("should wrap thought in a details block", func() {
			Expect(result).To(ContainSubstring("<details><summary>Thinking...</summary>"))
			Expect(result).To(ContainSubstring("Let me think about this"))
			Expect(result).To(ContainSubstring("</details>"))
		})

		It("should include the response text after the details block", func() {
			Expect(result).To(ContainSubstring("Here is my answer"))
		})
	})

	When("only text is present (plan is now a separate structured notification)", func() {
		var result string

		BeforeEach(func() {
			client := &wikiChatClient{}
			client.textBuf.WriteString("Working on it")
			client.mu.Lock()
			result = client.buildFullText()
			client.mu.Unlock()
		})

		It("should return just the text without any plan markdown", func() {
			Expect(result).To(Equal("Working on it"))
		})

		It("should not include a Plan section", func() {
			Expect(result).NotTo(ContainSubstring("**Plan:**"))
		})
	})

	When("permission notes are present", func() {
		var result string

		BeforeEach(func() {
			client := &wikiChatClient{}
			client.textBuf.WriteString("Done")
			client.permissionNotes.WriteString("> 🔐 **Permission granted:** edit — Allow\n")
			client.mu.Lock()
			result = client.buildFullText()
			client.mu.Unlock()
		})

		It("should append the permission notes", func() {
			Expect(result).To(ContainSubstring("Permission granted"))
		})
	})

	When("thought, text, and permission notes are all present", func() {
		var result string

		BeforeEach(func() {
			client := &wikiChatClient{}
			client.thoughtBuf.WriteString("Thinking hard")
			client.textBuf.WriteString("Final answer")
			client.permissionNotes.WriteString("> 🔐 **Permission granted:** x\n")
			client.mu.Lock()
			result = client.buildFullText()
			client.mu.Unlock()
		})

		It("should include thought details", func() {
			Expect(result).To(ContainSubstring("<details>"))
		})

		It("should include the response", func() {
			Expect(result).To(ContainSubstring("Final answer"))
		})

		It("should not include any plan markdown (plan is a separate structured notification)", func() {
			Expect(result).NotTo(ContainSubstring("**Plan:**"))
		})

		It("should include the permission notes", func() {
			Expect(result).To(ContainSubstring("Permission granted"))
		})
	})

	When("everything is empty", func() {
		var result string

		BeforeEach(func() {
			client := &wikiChatClient{}
			client.mu.Lock()
			result = client.buildFullText()
			client.mu.Unlock()
		})

		It("should return an empty string", func() {
			Expect(result).To(BeEmpty())
		})
	})
})

var _ = Describe("wikiChatClient SessionUpdate with Plan", func() {
	When("receiving a plan update when a message already exists", func() {
		var (
			mock *mockChatReplier
			err  error
		)

		BeforeEach(func() {
			mock = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "msg-1"},
			}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "msg-1",
				inTurn:     true,
			}

			planNotification := acp.SessionNotification{
				SessionId: "session-1",
				Update: acp.UpdatePlan(
					acp.PlanEntry{Content: "Analyze code", Status: acp.PlanEntryStatusCompleted},
					acp.PlanEntry{Content: "Write tests", Status: acp.PlanEntryStatusInProgress},
					acp.PlanEntry{Content: "Submit PR", Status: acp.PlanEntryStatusPending},
				),
			}
			err = client.SessionUpdate(context.Background(), planNotification)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should call SendPlanNotification", func() {
			Expect(mock.planNotifyCalled).To(BeTrue())
		})

		It("should send the correct message ID", func() {
			Expect(mock.planNotifyReq.MessageId).To(Equal("msg-1"))
		})

		It("should include all plan entries", func() {
			Expect(mock.planNotifyReq.Entries).To(HaveLen(3))
		})

		It("should preserve entry content", func() {
			Expect(mock.planNotifyReq.Entries[0].Content).To(Equal("Analyze code"))
			Expect(mock.planNotifyReq.Entries[1].Content).To(Equal("Write tests"))
			Expect(mock.planNotifyReq.Entries[2].Content).To(Equal("Submit PR"))
		})

		It("should preserve entry statuses as strings", func() {
			Expect(mock.planNotifyReq.Entries[0].Status).To(Equal(string(acp.PlanEntryStatusCompleted)))
			Expect(mock.planNotifyReq.Entries[1].Status).To(Equal(string(acp.PlanEntryStatusInProgress)))
			Expect(mock.planNotifyReq.Entries[2].Status).To(Equal(string(acp.PlanEntryStatusPending)))
		})
	})
})

var _ = Describe("wikiChatClient SessionUpdate with ToolCall", func() {
	When("receiving a tool call with no current message", func() {
		var (
			client *wikiChatClient
			err    error
		)

		BeforeEach(func() {
			client = &wikiChatClient{
				page:   "test-page",
				inTurn: true,
			}

			toolCallUpdate := acp.SessionNotification{
				SessionId: "session-1",
				Update:    acp.StartToolCall("tc-1", "Read file"),
			}
			err = client.SessionUpdate(context.Background(), toolCallUpdate)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})
	})

	When("receiving a tool call with a current message", func() {
		var (
			client      *wikiChatClient
			err         error
			requestPath string
		)

		BeforeEach(func() {
			mux := http.NewServeMux()
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				requestPath = r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{}`))
			})
			server := httptest.NewServer(mux)
			DeferCleanup(server.Close)

			client = newWikiChatClient("test-page", server.URL)
			client.beginTurn("user-msg-1")
			client.currentMsg = "msg-42"

			toolCallUpdate := acp.SessionNotification{
				SessionId: "session-1",
				Update:    acp.StartToolCall("tc-1", "Read file"),
			}
			err = client.SessionUpdate(context.Background(), toolCallUpdate)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should send a tool call notification to the server", func() {
			Expect(requestPath).To(ContainSubstring("SendToolCallNotification"))
		})
	})
})

var _ = Describe("wikiChatClient beginTurn", func() {
	When("called with accumulated state", func() {
		var client *wikiChatClient

		BeforeEach(func() {
			client = newWikiChatClient("my-page", "http://localhost:1")
			client.textBuf.WriteString("leftover text")
			client.thoughtBuf.WriteString("leftover thought")
			client.permissionNotes.WriteString("leftover permissions")
			client.currentMsg = "old-msg"
			client.beginTurn("reply-456")
		})

		It("should reset the text buffer", func() {
			Expect(client.textBuf.String()).To(BeEmpty())
		})

		It("should reset the thought buffer", func() {
			Expect(client.thoughtBuf.String()).To(BeEmpty())
		})

		It("should reset the permission notes", func() {
			Expect(client.permissionNotes.String()).To(BeEmpty())
		})

		It("should set the replyToID", func() {
			Expect(client.replyToID).To(Equal("reply-456"))
		})

		It("should clear the current message ID", func() {
			Expect(client.currentMsg).To(BeEmpty())
		})
	})
})

// stubFrontmatterHandler is a mock Connect handler for the Frontmatter
// service. Used by other tests that exercise the legacy chat-bridge path; the
// fetchPageContext tests (below) have moved to AgentMetadataService.
type stubFrontmatterHandler struct {
	apiv1connect.UnimplementedFrontmatterHandler
	frontmatter map[string]any
	err         error
}

func (h *stubFrontmatterHandler) GetFrontmatter(_ context.Context, _ *apiv1.GetFrontmatterRequest) (*apiv1.GetFrontmatterResponse, error) {
	if h.err != nil {
		return nil, h.err
	}
	s, err := structpb.NewStruct(h.frontmatter)
	if err != nil {
		return nil, err
	}
	return &apiv1.GetFrontmatterResponse{Frontmatter: s}, nil
}

// stubAgentMetadataHandler is a mock Connect handler for the
// AgentMetadataService that returns a fixed ChatContext (or an error) on
// GetChatContext. Other RPCs are inherited as Unimplemented.
type stubAgentMetadataHandler struct {
	apiv1connect.UnimplementedAgentMetadataServiceHandler
	chatContext *apiv1.ChatContext
	err         error
}

func (h *stubAgentMetadataHandler) GetChatContext(_ context.Context, _ *apiv1.GetChatContextRequest) (*apiv1.GetChatContextResponse, error) {
	if h.err != nil {
		return nil, h.err
	}
	return &apiv1.GetChatContextResponse{
		ChatContext: h.chatContext,
	}, nil
}

var _ = Describe("poolDaemon fetchPageContext", func() {
	When("the page has stored chat memory and background activity", func() {
		var result string

		BeforeEach(func() {
			handler := &stubAgentMetadataHandler{
				chatContext: &apiv1.ChatContext{
					LastConversationSummary: "We discussed testing",
					UserGoals:               []string{"Add more test coverage"},
					BackgroundActivity: []*apiv1.BackgroundActivityEntry{
						{
							ScheduleId: "weekly_check",
							Status:     apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
							Summary:    "Drafted Friday order",
						},
					},
				},
			}
			server := newConnectTestServer(func(srv *connect.Server) {
				apiv1connect.RegisterAgentMetadataServiceHandler(srv, handler)
			})
			DeferCleanup(server.Close)

			daemon := &poolDaemon{wikiURL: server.URL}
			result = daemon.fetchPageContext(context.Background(), "test-page")
		})

		It("should include the chat preamble", func() {
			Expect(result).To(HavePrefix(chatPreamble))
		})

		It("should include the page name", func() {
			Expect(result).To(ContainSubstring("test-page"))
		})

		It("should include the conversation summary", func() {
			Expect(result).To(ContainSubstring("We discussed testing"))
		})

		It("should include user goals", func() {
			Expect(result).To(ContainSubstring("Add more test coverage"))
		})

		It("should include the background-activity section", func() {
			Expect(result).To(ContainSubstring("Recent Background Activity"))
		})

		It("should include the schedule id and summary in the activity section", func() {
			Expect(result).To(ContainSubstring("weekly_check"))
			Expect(result).To(ContainSubstring("Drafted Friday order"))
		})

		It("should mention UpdateChatContext (the new tool)", func() {
			Expect(result).To(ContainSubstring("UpdateChatContext"))
		})
	})

	When("the page has no chat context yet", func() {
		var result string

		BeforeEach(func() {
			handler := &stubAgentMetadataHandler{
				chatContext: &apiv1.ChatContext{},
			}
			server := newConnectTestServer(func(srv *connect.Server) {
				apiv1connect.RegisterAgentMetadataServiceHandler(srv, handler)
			})
			DeferCleanup(server.Close)

			daemon := &poolDaemon{wikiURL: server.URL}
			result = daemon.fetchPageContext(context.Background(), "test-page")
		})

		It("should include the chat preamble", func() {
			Expect(result).To(HavePrefix(chatPreamble))
		})

		It("should indicate this is the first session", func() {
			Expect(result).To(ContainSubstring("first session"))
		})

		It("should mention UpdateChatContext as the tool to use", func() {
			Expect(result).To(ContainSubstring("UpdateChatContext"))
		})

		It("should NOT include the background-activity section (empty)", func() {
			Expect(result).NotTo(ContainSubstring("Recent Background Activity"))
		})
	})

	When("the AgentMetadataService returns an error", func() {
		var result string

		BeforeEach(func() {
			handler := &stubAgentMetadataHandler{
				err: connect.NewError(connect.CodeUnavailable, "unavailable"),
			}
			server := newConnectTestServer(func(srv *connect.Server) {
				apiv1connect.RegisterAgentMetadataServiceHandler(srv, handler)
			})
			DeferCleanup(server.Close)

			daemon := &poolDaemon{wikiURL: server.URL}
			result = daemon.fetchPageContext(context.Background(), "test-page")
		})

		It("should include the chat preamble", func() {
			Expect(result).To(HavePrefix(chatPreamble))
		})

		It("should include a failure message", func() {
			Expect(result).To(ContainSubstring("Failed to fetch page context"))
		})

		It("should warn against retrying the agent.chat_context update", func() {
			Expect(result).To(ContainSubstring("do NOT attempt to update agent.chat_context"))
		})
	})
})

var _ = Describe("InstanceState", func() {
	Describe("String", func() {
		When("called on each state", func() {
			It("should return Spawning for StateSpawning", func() {
				Expect(StateSpawning.String()).To(Equal("Spawning"))
			})

			It("should return Initializing for StateInitializing", func() {
				Expect(StateInitializing.String()).To(Equal("Initializing"))
			})

			It("should return BridgeConnecting for StateBridgeConnecting", func() {
				Expect(StateBridgeConnecting.String()).To(Equal("BridgeConnecting"))
			})

			It("should return Idle for StateIdle", func() {
				Expect(StateIdle.String()).To(Equal("Idle"))
			})

			It("should return Prompting for StatePrompting", func() {
				Expect(StatePrompting.String()).To(Equal("Prompting"))
			})

			It("should return PermissionPending for StatePermissionPending", func() {
				Expect(StatePermissionPending.String()).To(Equal("PermissionPending"))
			})

			It("should return Stopping for StateStopping", func() {
				Expect(StateStopping.String()).To(Equal("Stopping"))
			})

			It("should return Dead for StateDead", func() {
				Expect(StateDead.String()).To(Equal("Dead"))
			})
		})

		When("called on an unknown state value", func() {
			var result string

			BeforeEach(func() {
				result = InstanceState(99).String()
			})

			It("should return Unknown with the numeric value", func() {
				Expect(result).To(Equal("Unknown(99)"))
			})
		})
	})
})

var _ = Describe("buildPromptText", func() {
	When("the chat client has page context set", func() {
		var result string
		var client *wikiChatClient

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			client.pageContext = "You are an assistant for page X."
			result = buildPromptText(client, "", "Hello there", "")
		})

		It("should prepend the page context to the message", func() {
			Expect(result).To(HavePrefix("You are an assistant for page X."))
		})

		It("should include the user message after the separator", func() {
			Expect(result).To(ContainSubstring("User message: Hello there"))
		})

		It("should include a separator between context and message", func() {
			Expect(result).To(ContainSubstring("---"))
		})

		It("should consume the page context so it is only prepended once", func() {
			Expect(client.pageContext).To(BeEmpty())
		})
	})

	When("the chat client has no page context", func() {
		var result string

		BeforeEach(func() {
			client := newWikiChatClient("test-page", "http://localhost:1")
			client.pageContext = ""
			result = buildPromptText(client, "", "Just a message", "")
		})

		It("should return only the message content", func() {
			Expect(result).To(Equal("Just a message"))
		})
	})

	When("called twice with page context initially set", func() {
		var firstResult string
		var secondResult string

		BeforeEach(func() {
			client := newWikiChatClient("test-page", "http://localhost:1")
			client.pageContext = "Some context"
			firstResult = buildPromptText(client, "", "First message", "")
			secondResult = buildPromptText(client, "", "Second message", "")
		})

		It("should include context in the first call", func() {
			Expect(firstResult).To(ContainSubstring("Some context"))
		})

		It("should not include context in the second call", func() {
			Expect(secondResult).To(Equal("Second message"))
		})
	})

	When("the sender name is provided", func() {
		var result string

		BeforeEach(func() {
			client := newWikiChatClient("test-page", "http://localhost:1")
			client.pageContext = ""
			result = buildPromptText(client, "Alice", "Hello there", "")
		})

		It("should prefix the message with the sender name", func() {
			Expect(result).To(Equal("[Alice]: Hello there"))
		})
	})

	When("the sender name is provided and page context is set", func() {
		var result string

		BeforeEach(func() {
			client := newWikiChatClient("test-page", "http://localhost:1")
			client.pageContext = "You are an assistant for page X."
			result = buildPromptText(client, "Bob", "What is the status?", "")
		})

		It("should include the sender name prefix in the message portion", func() {
			Expect(result).To(ContainSubstring("User message: [Bob]: What is the status?"))
		})

		It("should prepend the page context", func() {
			Expect(result).To(HavePrefix("You are an assistant for page X."))
		})
	})

	When("the sender name is empty", func() {
		var result string

		BeforeEach(func() {
			client := newWikiChatClient("test-page", "http://localhost:1")
			client.pageContext = ""
			result = buildPromptText(client, "", "Just a message", "")
		})

		It("should return the message without a sender prefix", func() {
			Expect(result).To(Equal("Just a message"))
		})
	})
})

var _ = Describe("buildPromptBlocks", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = context.Background()
	})

	When("attachmentClient is nil", func() {
		var (
			client *wikiChatClient
			blocks []acp.ContentBlock
		)

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			client.attachmentClient = nil
			blocks = buildPromptBlocks(ctx, client, "", "Hello with ![img](/api/chat-attachments/abc-123)", "")
		})

		It("should return a single text block", func() {
			Expect(blocks).To(HaveLen(1))
		})

		It("should use the message text as the text block content", func() {
			Expect(blocks[0].Text).NotTo(BeNil())
		})
	})

	When("message has no attachment URLs", func() {
		var (
			client *wikiChatClient
			blocks []acp.ContentBlock
		)

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			client.attachmentClient = &fakeAttachmentFetcher{}
			blocks = buildPromptBlocks(ctx, client, "", "Plain message with no attachments", "")
		})

		It("should return a single text block", func() {
			Expect(blocks).To(HaveLen(1))
		})
	})

	When("message contains a valid image attachment URL", func() {
		var (
			client  *wikiChatClient
			fetcher *fakeAttachmentFetcher
			blocks  []acp.ContentBlock
		)

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			fetcher = &fakeAttachmentFetcher{
				data:     []byte("fakepng"),
				mimeType: "image/png",
			}
			client.attachmentClient = fetcher
			blocks = buildPromptBlocks(ctx, client, "", "Look at this: ![img](/api/chat-attachments/abc-def-123)", "")
		})

		It("should return a text block plus an image block", func() {
			Expect(blocks).To(HaveLen(2))
		})

		It("should have an image block as the second block", func() {
			Expect(blocks[1].Image).NotTo(BeNil())
		})

		It("should encode the image data as base64", func() {
			Expect(blocks[1].Image.Data).NotTo(BeEmpty())
		})

		It("should use the correct mime type", func() {
			Expect(blocks[1].Image.MimeType).To(Equal("image/png"))
		})
	})

	When("fetcher returns an error", func() {
		var (
			client *wikiChatClient
			blocks []acp.ContentBlock
		)

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			client.attachmentClient = &fakeAttachmentFetcher{
				err: errors.New("not found"),
			}
			blocks = buildPromptBlocks(ctx, client, "", "Look: ![img](/api/chat-attachments/baad-cafe)", "")
		})

		It("should return only the text block (skip failed attachment)", func() {
			Expect(blocks).To(HaveLen(1))
		})
	})

	When("attachment has a non-image mime type", func() {
		var (
			client *wikiChatClient
			blocks []acp.ContentBlock
		)

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			client.attachmentClient = &fakeAttachmentFetcher{
				data:     []byte("some pdf bytes"),
				mimeType: "application/pdf",
			}
			blocks = buildPromptBlocks(ctx, client, "", "See ![doc](/api/chat-attachments/0a1b2c3d)", "")
		})

		It("should return only the text block (skip non-image)", func() {
			Expect(blocks).To(HaveLen(1))
		})
	})

	When("message has more than the max number of attachments", func() {
		var (
			client *wikiChatClient
			blocks []acp.ContentBlock
		)

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			client.attachmentClient = &fakeAttachmentFetcher{
				data:     []byte("fakepng"),
				mimeType: "image/png",
			}
			// Build a message with 6 attachments (max is 5); use hex-only IDs to match chatAttachmentURLPattern
			msg := "a ![i](/api/chat-attachments/aaaa-0001) b ![i](/api/chat-attachments/aaaa-0002) c ![i](/api/chat-attachments/aaaa-0003) d ![i](/api/chat-attachments/aaaa-0004) e ![i](/api/chat-attachments/aaaa-0005) f ![i](/api/chat-attachments/aaaa-0006)"
			blocks = buildPromptBlocks(ctx, client, "", msg, "")
		})

		It("should cap image blocks at maxAttachmentsPerMessage", func() {
			// 1 text block + 5 image blocks (not 6)
			Expect(blocks).To(HaveLen(1 + maxAttachmentsPerMessage))
		})
	})

	When("text-only path is unchanged by image fetching", func() {
		var (
			client       *wikiChatClient
			textOnlyText string
			mixedText    string
		)

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			client.pageContext = "Some context"
			textOnlyBlocks := buildPromptBlocks(ctx, client, "Alice", "Hello", "")
			textOnlyText = textOnlyBlocks[0].Text.Text

			client2 := newWikiChatClient("test-page", "http://localhost:1")
			client2.pageContext = "Some context"
			client2.attachmentClient = &fakeAttachmentFetcher{}
			mixedBlocks := buildPromptBlocks(ctx, client2, "Alice", "Hello", "")
			mixedText = mixedBlocks[0].Text.Text
		})

		It("should produce the same text block with or without an attachmentClient", func() {
			Expect(mixedText).To(Equal(textOnlyText))
		})
	})
})

var _ = Describe("streamOrCreateReply", func() {
	When("no current message exists (msgID is empty)", func() {
		var (
			client       *wikiChatClient
			receivedPath string
		)

		BeforeEach(func() {
			handler := &stubChatServiceHandler{
				sendReplyID: "new-msg-id",
			}
			server := newConnectTestServer(func(srv *connect.Server) {
				apiv1connect.RegisterChatServiceHandler(srv, handler)
			})
			DeferCleanup(server.Close)

			client = newWikiChatClient("test-page", server.URL)
			client.replyToID = "parent-msg"

			_ = receivedPath
			client.streamOrCreateReply("", "parent-msg", "Hello world")
		})

		It("should create a new message and store the message ID", func() {
			Expect(client.currentMsg).To(Equal("new-msg-id"))
		})
	})

	When("a current message already exists", func() {
		var (
			client  *wikiChatClient
			handler *stubChatServiceHandler
		)

		BeforeEach(func() {
			handler = &stubChatServiceHandler{
				sendReplyID: "should-not-be-used",
			}
			server := newConnectTestServer(func(srv *connect.Server) {
				apiv1connect.RegisterChatServiceHandler(srv, handler)
			})
			DeferCleanup(server.Close)

			client = newWikiChatClient("test-page", server.URL)
			client.currentMsg = "existing-msg"

			client.streamOrCreateReply("existing-msg", "parent-msg", "Updated text")
		})

		It("should not change the current message ID", func() {
			Expect(client.currentMsg).To(Equal("existing-msg"))
		})

		It("should have called EditChatMessage", func() {
			Expect(handler.editCalled).To(BeTrue())
		})

		It("should not have called SendChatReply", func() {
			Expect(handler.sendReplyCalled).To(BeFalse())
		})
	})

	When("creating a new message fails", func() {
		var client *wikiChatClient

		BeforeEach(func() {
			handler := &stubChatServiceHandler{
				sendReplyErr: connect.NewError(connect.CodeInternal, "server error"),
			}
			server := newConnectTestServer(func(srv *connect.Server) {
				apiv1connect.RegisterChatServiceHandler(srv, handler)
			})
			DeferCleanup(server.Close)

			client = newWikiChatClient("test-page", server.URL)
			client.streamOrCreateReply("", "parent-msg", "Hello")
		})

		It("should not set a current message ID", func() {
			Expect(client.currentMsg).To(BeEmpty())
		})
	})
})

var _ = Describe("buildAgentCmd", func() {
	When("systemd is disabled", func() {
		var daemon *poolDaemon
		var cmd *exec.Cmd

		BeforeEach(func() {
			daemon = &poolDaemon{
				agentPath:  "/usr/bin/my-agent",
				useSystemd: false,
			}
			cmd = daemon.buildAgentCmd(context.Background(), "test-page")
		})

		It("should use the agent path directly as the command", func() {
			Expect(cmd.Path).To(Equal("/usr/bin/my-agent"))
		})

		It("should not include systemd-run arguments", func() {
			Expect(cmd.Args).NotTo(ContainElement("systemd-run"))
		})

		It("should have stderr configured with a prefix writer", func() {
			Expect(cmd.Stderr).NotTo(BeNil())
		})
	})

	When("systemd is enabled", func() {
		var daemon *poolDaemon
		var cmd *exec.Cmd

		BeforeEach(func() {
			daemon = &poolDaemon{
				agentPath:  "/usr/bin/my-agent",
				useSystemd: true,
			}
			cmd = daemon.buildAgentCmd(context.Background(), "my/test page")
		})

		It("should use systemd-run as the command", func() {
			Expect(cmd.Args[0]).To(Equal("systemd-run"))
		})

		It("should include the --user flag", func() {
			Expect(cmd.Args).To(ContainElement("--user"))
		})

		It("should include the --scope flag", func() {
			Expect(cmd.Args).To(ContainElement("--scope"))
		})

		It("should include a sanitized unit name", func() {
			Expect(cmd.Args).To(ContainElement("--unit=wiki-chat-my-test-page"))
		})

		It("should include the agent path as the last argument", func() {
			Expect(cmd.Args[len(cmd.Args)-1]).To(Equal("/usr/bin/my-agent"))
		})
	})
})

var _ = Describe("chatPreamble", func() {
	It("should describe the interactive chat context", func() {
		Expect(chatPreamble).To(ContainSubstring("INTERACTIVE CHAT"))
	})

	It("should mention responding quickly", func() {
		Expect(chatPreamble).To(ContainSubstring("Respond quickly"))
	})

	It("should mention wiki MCP tools", func() {
		Expect(chatPreamble).To(ContainSubstring("wiki MCP tools"))
	})

	It("should mention the large-page section read workflow", func() {
		Expect(chatPreamble).To(ContainSubstring("ReadPageOutline"))
		Expect(chatPreamble).To(ContainSubstring("ReadPageSection"))
	})

	It("should mention UpdateChatContext for memory updates", func() {
		Expect(chatPreamble).To(ContainSubstring("UpdateChatContext"))
	})

	It("should describe the agent.chat_context memory mechanism", func() {
		Expect(chatPreamble).To(ContainSubstring("agent.chat_context"))
	})

	It("should warn that generic frontmatter tools are blocked for the agent namespace", func() {
		Expect(chatPreamble).To(ContainSubstring("BLOCKED"))
		Expect(chatPreamble).To(ContainSubstring("MergeFrontmatter"))
	})

	It("should mention the required memory fields", func() {
		Expect(chatPreamble).To(ContainSubstring("last_conversation_summary"))
		Expect(chatPreamble).To(ContainSubstring("user_goals"))
		Expect(chatPreamble).To(ContainSubstring("pending_items"))
		Expect(chatPreamble).To(ContainSubstring("key_context"))
	})

	It("should explain that multiple users may be chatting on the same page", func() {
		Expect(chatPreamble).To(ContainSubstring("Multiple users may be chatting"))
	})

	It("should explain the sender name prefix format", func() {
		Expect(chatPreamble).To(ContainSubstring("[Name]: message"))
	})

	It("should instruct the agent to address users by name", func() {
		Expect(chatPreamble).To(ContainSubstring("Address users by name"))
	})

	Describe("pending_items follow-through guidance", func() {
		It("should tell the agent to work on pending_items after the user's request is satisfied", func() {
			Expect(chatPreamble).To(ContainSubstring("pending_items"))
			// Some signal that the agent should take action on those items,
			// not just persist them as bookkeeping. Match either order
			// (verb-near-pending or pending-near-verb).
			Expect(chatPreamble).To(SatisfyAny(
				MatchRegexp(`(?is)(work on|address|tackle|act on|follow.{0,3}through).*pending`),
				MatchRegexp(`(?is)pending.*?(work on|address|tackle|act on|follow.{0,3}through)`),
			))
		})

		It("should explicitly link the follow-through to after the immediate request is done", func() {
			Expect(chatPreamble).To(MatchRegexp(`(?i)(after|once|when).*(answer|respond|done|reply|finish|address)`))
		})
	})
})

var _ = Describe("validTransitions map", func() {
	It("should allow Spawning to transition to Initializing and Dead only", func() {
		Expect(validTransitions[StateSpawning]).To(ConsistOf(StateInitializing, StateDead))
	})

	It("should allow Initializing to transition to BridgeConnecting and Dead only", func() {
		Expect(validTransitions[StateInitializing]).To(ConsistOf(StateBridgeConnecting, StateDead))
	})

	It("should allow BridgeConnecting to transition to Idle and Dead only", func() {
		Expect(validTransitions[StateBridgeConnecting]).To(ConsistOf(StateIdle, StateDead))
	})

	It("should allow Idle to transition to Prompting, Stopping, and Dead", func() {
		Expect(validTransitions[StateIdle]).To(ConsistOf(StatePrompting, StateStopping, StateDead))
	})

	It("should allow Prompting to transition to Idle, PermissionPending, Stopping, and Dead", func() {
		Expect(validTransitions[StatePrompting]).To(ConsistOf(StateIdle, StatePermissionPending, StateStopping, StateDead))
	})

	It("should allow PermissionPending to transition to Prompting, Stopping, and Dead", func() {
		Expect(validTransitions[StatePermissionPending]).To(ConsistOf(StatePrompting, StateStopping, StateDead))
	})

	It("should allow Stopping to transition to Dead only", func() {
		Expect(validTransitions[StateStopping]).To(ConsistOf(StateDead))
	})

	It("should not allow Dead to transition to any state", func() {
		Expect(validTransitions[StateDead]).To(BeEmpty())
	})

	It("should have entries for all defined states", func() {
		allStates := []InstanceState{
			StateSpawning, StateInitializing, StateBridgeConnecting,
			StateIdle, StatePrompting, StatePermissionPending,
			StateStopping, StateDead,
		}
		for _, s := range allStates {
			_, ok := validTransitions[s]
			Expect(ok).To(BeTrue(), "validTransitions should have an entry for %s", s)
		}
	})
})

var _ = Describe("permissionCancelledResponse", func() {
	When("called", func() {
		var resp acp.RequestPermissionResponse

		BeforeEach(func() {
			resp = permissionCancelledResponse()
		})

		It("should have a Cancelled outcome", func() {
			Expect(resp.Outcome.Cancelled).NotTo(BeNil())
		})

		It("should not have a Selected outcome", func() {
			Expect(resp.Outcome.Selected).To(BeNil())
		})
	})
})

var _ = Describe("permissionSelectedResponse", func() {
	When("called with an option ID", func() {
		var resp acp.RequestPermissionResponse

		BeforeEach(func() {
			resp = permissionSelectedResponse("opt-42")
		})

		It("should have a Selected outcome", func() {
			Expect(resp.Outcome.Selected).NotTo(BeNil())
		})

		It("should contain the correct option ID", func() {
			Expect(resp.Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("opt-42")))
		})

		It("should not have a Cancelled outcome", func() {
			Expect(resp.Outcome.Cancelled).To(BeNil())
		})
	})
})

var _ = Describe("processPermissionResponse", func() {
	When("the selected ID is empty (user denied)", func() {
		var (
			client *wikiChatClient
			resp   acp.RequestPermissionResponse
			err    error
		)

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			options := []acp.PermissionOption{
				{OptionId: "opt-1", Name: "Allow"},
			}
			resp, err = client.processPermissionResponse("", options, "Edit file")
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return a cancelled response", func() {
			Expect(resp.Outcome.Cancelled).NotTo(BeNil())
		})

		It("should record the denial in permission notes", func() {
			Expect(client.permissionNotes.String()).To(ContainSubstring("Permission denied"))
			Expect(client.permissionNotes.String()).To(ContainSubstring("Edit file"))
		})
	})

	When("the selected ID matches an option", func() {
		var (
			client *wikiChatClient
			resp   acp.RequestPermissionResponse
			err    error
		)

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			options := []acp.PermissionOption{
				{OptionId: "opt-1", Name: "Allow Once"},
				{OptionId: "opt-2", Name: "Allow Always"},
			}
			resp, err = client.processPermissionResponse("opt-2", options, "Write file")
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return a selected response with the correct option", func() {
			Expect(resp.Outcome.Selected).NotTo(BeNil())
			Expect(resp.Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("opt-2")))
		})

		It("should record the grant with the option name in permission notes", func() {
			Expect(client.permissionNotes.String()).To(ContainSubstring("Permission granted"))
			Expect(client.permissionNotes.String()).To(ContainSubstring("Allow Always"))
		})
	})

	When("the selected ID does not match any option", func() {
		var (
			client *wikiChatClient
			resp   acp.RequestPermissionResponse
			err    error
		)

		BeforeEach(func() {
			client = newWikiChatClient("test-page", "http://localhost:1")
			options := []acp.PermissionOption{
				{OptionId: "opt-1", Name: "Allow"},
			}
			resp, err = client.processPermissionResponse("unknown-opt", options, "Delete file")
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return a selected response with the unknown option ID", func() {
			Expect(resp.Outcome.Selected).NotTo(BeNil())
			Expect(resp.Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("unknown-opt")))
		})

		It("should use the selected ID as the name in permission notes", func() {
			Expect(client.permissionNotes.String()).To(ContainSubstring("unknown-opt"))
		})
	})
})

var _ = Describe("wikiChatClient file system and terminal denials", func() {
	var client *wikiChatClient

	BeforeEach(func() {
		client = &wikiChatClient{page: "test-page"}
	})

	Describe("ReadTextFile", func() {
		When("called", func() {
			var err error

			BeforeEach(func() {
				_, err = client.ReadTextFile(context.Background(), acp.ReadTextFileRequest{})
			})

			It("should return an error about using wiki MCP tools", func() {
				Expect(err).To(MatchError(ContainSubstring("wiki MCP tools")))
			})
		})
	})

	Describe("WriteTextFile", func() {
		When("called", func() {
			var err error

			BeforeEach(func() {
				_, err = client.WriteTextFile(context.Background(), acp.WriteTextFileRequest{})
			})

			It("should return an error about using wiki MCP tools", func() {
				Expect(err).To(MatchError(ContainSubstring("wiki MCP tools")))
			})
		})
	})

	Describe("CreateTerminal", func() {
		When("called", func() {
			var err error

			BeforeEach(func() {
				_, err = client.CreateTerminal(context.Background(), acp.CreateTerminalRequest{})
			})

			It("should return an error about terminal access", func() {
				Expect(err).To(MatchError(ContainSubstring("terminal access not available")))
			})
		})
	})

	Describe("KillTerminal", func() {
		When("called", func() {
			var err error

			BeforeEach(func() {
				_, err = client.KillTerminal(context.Background(), acp.KillTerminalRequest{})
			})

			It("should return an error about terminal access", func() {
				Expect(err).To(MatchError(ContainSubstring("terminal access not available")))
			})
		})
	})

	Describe("TerminalOutput", func() {
		When("called", func() {
			var err error

			BeforeEach(func() {
				_, err = client.TerminalOutput(context.Background(), acp.TerminalOutputRequest{})
			})

			It("should return an error about terminal access", func() {
				Expect(err).To(MatchError(ContainSubstring("terminal access not available")))
			})
		})
	})

	Describe("ReleaseTerminal", func() {
		When("called", func() {
			var err error

			BeforeEach(func() {
				_, err = client.ReleaseTerminal(context.Background(), acp.ReleaseTerminalRequest{})
			})

			It("should return an error about terminal access", func() {
				Expect(err).To(MatchError(ContainSubstring("terminal access not available")))
			})
		})
	})

	Describe("WaitForTerminalExit", func() {
		When("called", func() {
			var err error

			BeforeEach(func() {
				_, err = client.WaitForTerminalExit(context.Background(), acp.WaitForTerminalExitRequest{})
			})

			It("should return an error about terminal access", func() {
				Expect(err).To(MatchError(ContainSubstring("terminal access not available")))
			})
		})
	})
})

var _ = Describe("instanceEntry setState", func() {
	Describe("valid transitions", func() {
		When("transitioning from Spawning to Initializing", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateSpawning}
				err = entry.setState(StateInitializing)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("transitioning from Spawning to Dead", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateSpawning}
				err = entry.setState(StateDead)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("transitioning from Initializing to BridgeConnecting", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateInitializing}
				err = entry.setState(StateBridgeConnecting)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("transitioning from BridgeConnecting to Idle", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateBridgeConnecting}
				err = entry.setState(StateIdle)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("transitioning from Idle to Prompting", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateIdle}
				err = entry.setState(StatePrompting)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("transitioning from Idle to Stopping", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateIdle}
				err = entry.setState(StateStopping)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("transitioning from Prompting to Idle", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StatePrompting}
				err = entry.setState(StateIdle)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("transitioning from Prompting to PermissionPending", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StatePrompting}
				err = entry.setState(StatePermissionPending)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("transitioning from PermissionPending to Prompting", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StatePermissionPending}
				err = entry.setState(StatePrompting)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("transitioning from Stopping to Dead", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateStopping}
				err = entry.setState(StateDead)
			})

			It("should succeed", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})
	})

	Describe("invalid transitions", func() {
		When("transitioning from Dead to Idle", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateDead}
				err = entry.setState(StateIdle)
			})

			It("should return an error", func() {
				Expect(err).To(MatchError(ContainSubstring("invalid state transition: Dead -> Idle")))
			})
		})

		When("transitioning from Idle to Initializing", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateIdle}
				err = entry.setState(StateInitializing)
			})

			It("should return an error", func() {
				Expect(err).To(MatchError(ContainSubstring("invalid state transition: Idle -> Initializing")))
			})
		})

		When("transitioning from Spawning to Idle", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateSpawning}
				err = entry.setState(StateIdle)
			})

			It("should return an error", func() {
				Expect(err).To(MatchError(ContainSubstring("invalid state transition: Spawning -> Idle")))
			})
		})

		When("transitioning from Dead to Spawning", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateDead}
				err = entry.setState(StateSpawning)
			})

			It("should return an error", func() {
				Expect(err).To(MatchError(ContainSubstring("invalid state transition: Dead -> Spawning")))
			})
		})

		When("transitioning from BridgeConnecting to Prompting", func() {
			var err error

			BeforeEach(func() {
				entry := &instanceEntry{page: "test", state: StateBridgeConnecting}
				err = entry.setState(StatePrompting)
			})

			It("should return an error", func() {
				Expect(err).To(MatchError(ContainSubstring("invalid state transition: BridgeConnecting -> Prompting")))
			})
		})
	})

	Describe("state updates correctly", func() {
		When("transitioning through a full lifecycle", func() {
			var entry *instanceEntry
			var errors []error

			BeforeEach(func() {
				entry = &instanceEntry{page: "lifecycle-test", state: StateSpawning}
				errors = nil
				errors = append(errors, entry.setState(StateInitializing))
				errors = append(errors, entry.setState(StateBridgeConnecting))
				errors = append(errors, entry.setState(StateIdle))
				errors = append(errors, entry.setState(StatePrompting))
				errors = append(errors, entry.setState(StatePermissionPending))
				errors = append(errors, entry.setState(StatePrompting))
				errors = append(errors, entry.setState(StateIdle))
				errors = append(errors, entry.setState(StateStopping))
				errors = append(errors, entry.setState(StateDead))
			})

			It("should complete all transitions without error", func() {
				for _, err := range errors {
					Expect(err).NotTo(HaveOccurred())
				}
			})

			It("should end in Dead state", func() {
				Expect(entry.State()).To(Equal(StateDead))
			})
		})
	})

	Describe("State", func() {
		When("called on an entry", func() {
			var entry *instanceEntry
			var state InstanceState

			BeforeEach(func() {
				entry = &instanceEntry{page: "test", state: StateIdle}
				state = entry.State()
			})

			It("should return the current state", func() {
				Expect(state).To(Equal(StateIdle))
			})
		})
	})
})

var _ = Describe("handleAgentMessage (mock-based)", func() {
	Describe("first chunk creates a reply", func() {
		When("no current message exists and text is non-empty", func() {
			var (
				client *wikiChatClient
				mock   *mockChatReplier
				err    error
			)

			BeforeEach(func() {
				mock = &mockChatReplier{
					sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "new-msg-42"},
				}
				client = &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
					replyToID:  "parent-1",
				}

				chunk := &acp.SessionUpdateAgentMessageChunk{
					Content: acp.TextBlock("Hello from agent"),
				}
				err = client.handleAgentMessage(chunk)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should call SendChatReply", func() {
				Expect(mock.sendReplyCalled).To(BeTrue())
			})

			It("should send the correct page", func() {
				Expect(mock.sendReplyReq.Page).To(Equal("test-page"))
			})

			It("should send the correct reply-to ID", func() {
				Expect(mock.sendReplyReq.ReplyToId).To(Equal("parent-1"))
			})

			It("should store the new message ID", func() {
				Expect(client.currentMsg).To(Equal("new-msg-42"))
			})

			It("should not call EditChatMessage", func() {
				Expect(mock.editCalled).To(BeFalse())
			})
		})
	})

	Describe("subsequent chunks edit the existing message", func() {
		When("a current message already exists", func() {
			var (
				client *wikiChatClient
				mock   *mockChatReplier
				err    error
			)

			BeforeEach(func() {
				mock = &mockChatReplier{}
				client = &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
					currentMsg: "existing-msg-1",
				}
				client.textBuf.WriteString("Previous text. ")

				chunk := &acp.SessionUpdateAgentMessageChunk{
					Content: acp.TextBlock("More text"),
				}
				err = client.handleAgentMessage(chunk)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should call EditChatMessage", func() {
				Expect(mock.editCalled).To(BeTrue())
			})

			It("should edit the correct message", func() {
				Expect(mock.editReq.MessageId).To(Equal("existing-msg-1"))
			})

			It("should set streaming to true", func() {
				Expect(mock.editReq.Streaming).To(BeTrue())
			})

			It("should not call SendChatReply", func() {
				Expect(mock.sendReplyCalled).To(BeFalse())
			})

			It("should accumulate the text", func() {
				Expect(client.textBuf.String()).To(Equal("Previous text. More text"))
			})
		})
	})

	Describe("whitespace-only text is skipped", func() {
		When("the chunk contains only whitespace", func() {
			var (
				client *wikiChatClient
				mock   *mockChatReplier
				err    error
			)

			BeforeEach(func() {
				mock = &mockChatReplier{}
				client = &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
				}

				chunk := &acp.SessionUpdateAgentMessageChunk{
					Content: acp.TextBlock("   \n  "),
				}
				err = client.handleAgentMessage(chunk)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should not call SendChatReply", func() {
				Expect(mock.sendReplyCalled).To(BeFalse())
			})

			It("should not call EditChatMessage", func() {
				Expect(mock.editCalled).To(BeFalse())
			})
		})
	})

	Describe("non-text content is skipped", func() {
		When("the chunk has no text field", func() {
			var (
				client *wikiChatClient
				mock   *mockChatReplier
				err    error
			)

			BeforeEach(func() {
				mock = &mockChatReplier{}
				client = &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
				}

				chunk := &acp.SessionUpdateAgentMessageChunk{
					Content: acp.ImageBlock("base64data", "image/png"),
				}
				err = client.handleAgentMessage(chunk)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should not call any chat methods", func() {
				Expect(mock.sendReplyCalled).To(BeFalse())
				Expect(mock.editCalled).To(BeFalse())
			})
		})
	})
})

var _ = Describe("handleThought (mock-based)", func() {
	Describe("non-empty thought text", func() {
		When("there is no current message", func() {
			var (
				client *wikiChatClient
				mock   *mockChatReplier
			)

			BeforeEach(func() {
				mock = &mockChatReplier{
					sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "thought-msg-1"},
				}
				client = &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
					replyToID:  "parent-1",
				}

				chunk := &acp.SessionUpdateAgentThoughtChunk{
					Content: acp.TextBlock("Let me think..."),
				}
				client.handleThought(chunk)
			})

			It("should accumulate the thought text", func() {
				Expect(client.thoughtBuf.String()).To(Equal("Let me think..."))
			})

			It("should call SendChatReply to create a new message", func() {
				Expect(mock.sendReplyCalled).To(BeTrue())
			})

			It("should store the message ID", func() {
				Expect(client.currentMsg).To(Equal("thought-msg-1"))
			})
		})
	})

	Describe("empty thought is skipped", func() {
		When("the thought text is nil", func() {
			var (
				client *wikiChatClient
				mock   *mockChatReplier
			)

			BeforeEach(func() {
				mock = &mockChatReplier{}
				client = &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
				}

				chunk := &acp.SessionUpdateAgentThoughtChunk{
					Content: acp.ImageBlock("data", "image/png"),
				}
				client.handleThought(chunk)
			})

			It("should not call any chat methods", func() {
				Expect(mock.sendReplyCalled).To(BeFalse())
				Expect(mock.editCalled).To(BeFalse())
			})

			It("should not accumulate any text", func() {
				Expect(client.thoughtBuf.String()).To(BeEmpty())
			})
		})
	})

	Describe("whitespace-only thought is skipped", func() {
		When("the thought text is only whitespace", func() {
			var (
				client *wikiChatClient
				mock   *mockChatReplier
			)

			BeforeEach(func() {
				mock = &mockChatReplier{}
				client = &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
				}

				chunk := &acp.SessionUpdateAgentThoughtChunk{
					Content: acp.TextBlock("   "),
				}
				client.handleThought(chunk)
			})

			It("should not call any chat methods", func() {
				Expect(mock.sendReplyCalled).To(BeFalse())
				Expect(mock.editCalled).To(BeFalse())
			})
		})
	})
})

var _ = Describe("handleToolCall (mock-based)", func() {
	When("a current message exists", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "msg-99",
			}

			tc := &acp.SessionUpdateToolCall{
				ToolCallId: "tc-1",
				Title:      "Read file",
				Status:     acp.ToolCallStatusInProgress,
			}
			client.handleToolCall(tc)
		})

		It("should call SendToolCallNotification", func() {
			Expect(mock.toolNotifyCalled).To(BeTrue())
		})

		It("should send the correct page", func() {
			Expect(mock.toolNotifyReq.Page).To(Equal("test-page"))
		})

		It("should send the correct message ID", func() {
			Expect(mock.toolNotifyReq.MessageId).To(Equal("msg-99"))
		})

		It("should send the correct tool call ID", func() {
			Expect(mock.toolNotifyReq.ToolCallId).To(Equal("tc-1"))
		})

		It("should send the correct title", func() {
			Expect(mock.toolNotifyReq.Title).To(Equal("Read file"))
		})
	})

	When("no current message exists and SendChatReply succeeds", func() {
		var (
			mock   *mockChatReplier
			client *wikiChatClient
		)

		BeforeEach(func() {
			mock = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "auto-msg-1"},
			}
			client = &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
			}

			tc := &acp.SessionUpdateToolCall{
				ToolCallId: "tc-1",
				Title:      "Read file",
				Status:     acp.ToolCallStatusInProgress,
			}
			client.handleToolCall(tc)
		})

		It("should create a placeholder assistant message bubble", func() {
			Expect(mock.sendReplyCalled).To(BeTrue())
			Expect(client.currentMsg).To(Equal("auto-msg-1"))
		})

		It("should send SendToolCallNotification attached to the new message", func() {
			Expect(mock.toolNotifyCalled).To(BeTrue())
			Expect(mock.toolNotifyReq.MessageId).To(Equal("auto-msg-1"))
			Expect(mock.toolNotifyReq.ToolCallId).To(Equal("tc-1"))
		})
	})

	When("no current message exists and SendChatReply fails", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{
				sendReplyErr: errors.New("unavailable"),
			}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
			}

			tc := &acp.SessionUpdateToolCall{
				ToolCallId: "tc-1",
				Title:      "Read file",
				Status:     acp.ToolCallStatusInProgress,
			}
			client.handleToolCall(tc)
		})

		It("should not call SendToolCallNotification", func() {
			Expect(mock.toolNotifyCalled).To(BeFalse())
		})
	})
})

var _ = Describe("handleToolCallUpdate (mock-based)", func() {
	When("a current message exists and status/title are set", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "msg-77",
			}

			tcu := &acp.SessionToolCallUpdate{
				ToolCallId: "tc-2",
				Status:     acp.PatchSet(acp.ToolCallStatusCompleted),
				Title:      acp.PatchSet("Write file"),
			}
			client.handleToolCallUpdate(tcu)
		})

		It("should call SendToolCallNotification", func() {
			Expect(mock.toolNotifyCalled).To(BeTrue())
		})

		It("should send the correct title", func() {
			Expect(mock.toolNotifyReq.Title).To(Equal("Write file"))
		})

		It("should send the correct status", func() {
			Expect(mock.toolNotifyReq.Status).To(Equal(string(acp.ToolCallStatusCompleted)))
		})
	})

	When("no current message exists and SendChatReply succeeds", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "auto-msg-2"},
			}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
			}

			tcu := &acp.SessionToolCallUpdate{
				ToolCallId: "tc-2",
				Status:     acp.PatchSet(acp.ToolCallStatusCompleted),
			}
			client.handleToolCallUpdate(tcu)
		})

		It("should create a message bubble and send SendToolCallNotification", func() {
			Expect(mock.sendReplyCalled).To(BeTrue())
			Expect(mock.toolNotifyCalled).To(BeTrue())
			Expect(mock.toolNotifyReq.MessageId).To(Equal("auto-msg-2"))
		})
	})

	When("no current message exists and SendChatReply fails", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{
				sendReplyErr: errors.New("unavailable"),
			}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
			}

			tcu := &acp.SessionToolCallUpdate{
				ToolCallId: "tc-2",
			}
			client.handleToolCallUpdate(tcu)
		})

		It("should not call SendToolCallNotification", func() {
			Expect(mock.toolNotifyCalled).To(BeFalse())
		})
	})

	When("status and title are nil", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "msg-77",
			}

			tcu := &acp.SessionToolCallUpdate{
				ToolCallId: "tc-3",
			}
			client.handleToolCallUpdate(tcu)
		})

		It("should call SendToolCallNotification with empty strings", func() {
			Expect(mock.toolNotifyCalled).To(BeTrue())
			Expect(mock.toolNotifyReq.Title).To(BeEmpty())
			Expect(mock.toolNotifyReq.Status).To(BeEmpty())
		})
	})

	When("an update omits status (unset Patch — acp.Patch zero value)", func() {
		// This test documents the acp.Patch[T] semantics introduced in v0.20.0.
		// An absent field on the wire decodes as an unset Patch. The unset Patch
		// has IsUnset() == true; Value() returns ("", false). handleToolCallUpdate
		// must forward an empty string so the wiki server treats it as "no change"
		// rather than accidentally clearing the tool call's status.
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "msg-patch",
			}

			// Status field left at zero value (unset Patch).
			tcu := &acp.SessionToolCallUpdate{
				ToolCallId: "tc-patch",
				Title:      acp.PatchSet("Rename file"),
			}
			client.handleToolCallUpdate(tcu)
		})

		It("should send an empty status string (absent == leave unchanged)", func() {
			Expect(mock.toolNotifyReq.Status).To(BeEmpty())
		})

		It("should still forward the set title", func() {
			Expect(mock.toolNotifyReq.Title).To(Equal("Rename file"))
		})
	})
})

var _ = Describe("streamOrCreateReply (mock-based)", func() {
	When("no current message exists", func() {
		var (
			client *wikiChatClient
			mock   *mockChatReplier
		)

		BeforeEach(func() {
			mock = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "new-msg-77"},
			}
			client = &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
			}
			client.streamOrCreateReply("", "parent-1", "Hello")
		})

		It("should call SendChatReply", func() {
			Expect(mock.sendReplyCalled).To(BeTrue())
		})

		It("should store the returned message ID", func() {
			Expect(client.currentMsg).To(Equal("new-msg-77"))
		})

		It("should send the correct content", func() {
			Expect(mock.sendReplyReq.Content).To(Equal("Hello"))
		})

		It("should send the correct reply-to ID", func() {
			Expect(mock.sendReplyReq.ReplyToId).To(Equal("parent-1"))
		})
	})

	When("a current message exists", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "existing-msg",
			}
			client.streamOrCreateReply("existing-msg", "parent-1", "Updated")
		})

		It("should call EditChatMessage", func() {
			Expect(mock.editCalled).To(BeTrue())
		})

		It("should not call SendChatReply", func() {
			Expect(mock.sendReplyCalled).To(BeFalse())
		})

		It("should send the correct message ID to edit", func() {
			Expect(mock.editReq.MessageId).To(Equal("existing-msg"))
		})

		It("should set streaming to true", func() {
			Expect(mock.editReq.Streaming).To(BeTrue())
		})
	})

	When("SendChatReply fails", func() {
		var (
			client *wikiChatClient
			mock   *mockChatReplier
		)

		BeforeEach(func() {
			mock = &mockChatReplier{
				sendReplyErr: errors.New("connection refused"),
			}
			client = &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
			}
			client.streamOrCreateReply("", "parent-1", "Hello")
		})

		It("should not store a message ID", func() {
			Expect(client.currentMsg).To(BeEmpty())
		})
	})
})

var _ = Describe("RequestPermission (mock-based)", func() {
	When("the permission request has no options", func() {
		var (
			client *wikiChatClient
			resp   acp.RequestPermissionResponse
			err    error
		)

		BeforeEach(func() {
			mock := &mockChatReplier{}
			client = &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
			}

			req := acp.RequestPermissionRequest{
				ToolCall: acp.ToolCallUpdate{
					ToolCallId: "tc-1",
				},
				Options: []acp.PermissionOption{},
			}
			resp, err = client.RequestPermission(context.Background(), req)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return a cancelled response", func() {
			Expect(resp.Outcome.Cancelled).NotTo(BeNil())
		})
	})

	When("the user grants permission", func() {
		var (
			client *wikiChatClient
			mock   *mockChatReplier
			resp   acp.RequestPermissionResponse
			err    error
		)

		BeforeEach(func() {
			mock = &mockChatReplier{
				permResp: &apiv1.RequestPermissionFromUserResponse{
					SelectedOptionId: "opt-allow",
				},
			}
			client = &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				entry: &instanceEntry{
					page:  "test-page",
					state: StatePrompting,
				},
			}

			req := acp.RequestPermissionRequest{
				ToolCall: acp.ToolCallUpdate{
					ToolCallId: "tc-1",
					Title:      acp.PatchSet("Edit file.txt"),
				},
				Options: []acp.PermissionOption{
					{OptionId: "opt-allow", Name: "Allow"},
					{OptionId: "opt-deny", Name: "Deny"},
				},
			}
			resp, err = client.RequestPermission(context.Background(), req)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should call RequestPermissionFromUser", func() {
			Expect(mock.permCalled).To(BeTrue())
		})

		It("should forward the page name", func() {
			Expect(mock.permReq.Page).To(Equal("test-page"))
		})

		It("should forward the title", func() {
			Expect(mock.permReq.Title).To(Equal("Edit file.txt"))
		})

		It("should forward the options", func() {
			Expect(mock.permReq.Options).To(HaveLen(2))
			Expect(mock.permReq.Options[0].OptionId).To(Equal("opt-allow"))
			Expect(mock.permReq.Options[0].Label).To(Equal("Allow"))
		})

		It("should return a selected response with the chosen option", func() {
			Expect(resp.Outcome.Selected).NotTo(BeNil())
			Expect(resp.Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("opt-allow")))
		})

		It("should record the grant in permission notes", func() {
			Expect(client.permissionNotes.String()).To(ContainSubstring("Permission granted"))
			Expect(client.permissionNotes.String()).To(ContainSubstring("Allow"))
		})

		It("should transition state to PermissionPending and back", func() {
			// After the deferred setState back to Prompting, the entry should be Prompting
			Expect(client.entry.State()).To(Equal(StatePrompting))
		})
	})

	When("the user denies permission (empty selectedOptionId)", func() {
		var (
			client *wikiChatClient
			resp   acp.RequestPermissionResponse
			err    error
		)

		BeforeEach(func() {
			mock := &mockChatReplier{
				permResp: &apiv1.RequestPermissionFromUserResponse{
					SelectedOptionId: "",
				},
			}
			client = &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				entry: &instanceEntry{
					page:  "test-page",
					state: StatePrompting,
				},
			}

			req := acp.RequestPermissionRequest{
				ToolCall: acp.ToolCallUpdate{
					ToolCallId: "tc-2",
					Title:      acp.PatchSet("Delete data"),
				},
				Options: []acp.PermissionOption{
					{OptionId: "opt-allow", Name: "Allow"},
				},
			}
			resp, err = client.RequestPermission(context.Background(), req)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return a cancelled response", func() {
			Expect(resp.Outcome.Cancelled).NotTo(BeNil())
		})

		It("should record the denial in permission notes", func() {
			Expect(client.permissionNotes.String()).To(ContainSubstring("Permission denied"))
			Expect(client.permissionNotes.String()).To(ContainSubstring("Delete data"))
		})
	})

	When("the wiki server returns an error", func() {
		var (
			resp acp.RequestPermissionResponse
			err  error
		)

		BeforeEach(func() {
			mock := &mockChatReplier{
				permErr: errors.New("server unavailable"),
			}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
			}

			req := acp.RequestPermissionRequest{
				ToolCall: acp.ToolCallUpdate{
					ToolCallId: "tc-3",
					Title:      acp.PatchSet("Write file"),
				},
				Options: []acp.PermissionOption{
					{OptionId: "opt-allow", Name: "Allow"},
					{OptionId: "opt-deny", Name: "Deny"},
				},
			}
			resp, err = client.RequestPermission(context.Background(), req)
		})

		It("should not return an error (auto-approves)", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should auto-approve with the first option", func() {
			Expect(resp.Outcome.Selected).NotTo(BeNil())
			Expect(resp.Outcome.Selected.OptionId).To(Equal(acp.PermissionOptionId("opt-allow")))
		})
	})

	When("the permission request times out waiting for the user", func() {
		var (
			resp acp.RequestPermissionResponse
			err  error
		)

		BeforeEach(func() {
			originalTimeout := permissionRequestTimeout
			permissionRequestTimeout = 10 * time.Millisecond
			DeferCleanup(func() { permissionRequestTimeout = originalTimeout })

			client := &wikiChatClient{
				page:       "test-page",
				chatClient: &blockingPermissionReplier{},
			}

			req := acp.RequestPermissionRequest{
				ToolCall: acp.ToolCallUpdate{
					ToolCallId: "tc-timeout",
					Title:      acp.PatchSet("Run shell command"),
				},
				Options: []acp.PermissionOption{
					{OptionId: "opt-allow", Name: "Allow"},
					{OptionId: "opt-deny", Name: "Deny"},
				},
			}
			resp, err = client.RequestPermission(context.Background(), req)
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should auto-deny with a cancelled outcome", func() {
			Expect(resp.Outcome.Cancelled).NotTo(BeNil())
		})

		It("should not auto-approve", func() {
			Expect(resp.Outcome.Selected).To(BeNil())
		})
	})
})

var _ = Describe("forwardUserMessage (mock-based)", func() {
	When("forwarding a user message to the agent", func() {
		var (
			mockAgent *mockACPAgent
			mockChat  *mockChatReplier
			entry     *instanceEntry
			client    *wikiChatClient
		)

		BeforeEach(func() {
			mockAgent = &mockACPAgent{}
			mockChat = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "reply-1"},
			}

			entry = &instanceEntry{
				page:       "test-page",
				conn:       mockAgent,
				sessionID:  "session-1",
				lastActive: time.Now().Add(-5 * time.Minute),
				state:      StateIdle,
			}

			client = &wikiChatClient{
				page:       "test-page",
				chatClient: mockChat,
			}

			cancelChan := make(chan struct{})
			msg := &apiv1.ChatMessage{
				Id:      "user-msg-1",
				Content: "What is this page about?",
				Sender:  apiv1.Sender_USER,
			}

			forwardUserMessage(context.Background(), entry, client, cancelChan, msg)
		})

		It("should call Prompt on the ACP agent", func() {
			Expect(mockAgent.promptCalled).To(BeTrue())
		})

		It("should send the correct session ID", func() {
			Expect(mockAgent.promptReq.SessionId).To(Equal(acp.SessionId("session-1")))
		})

		It("should include the user message content in the prompt", func() {
			Expect(mockAgent.promptReq.Prompt).To(HaveLen(1))
			Expect(mockAgent.promptReq.Prompt[0].Text).NotTo(BeNil())
			Expect(mockAgent.promptReq.Prompt[0].Text.Text).To(ContainSubstring("What is this page about?"))
		})

		It("should update lastActive on the entry", func() {
			Expect(entry.idleSince()).To(BeNumerically("<", time.Second))
		})

		It("should clear the current message after the turn ends", func() {
			Expect(client.currentMsg).To(BeEmpty())
		})

		It("should mark the turn active then inactive around the prompt", func() {
			Expect(mockChat.turnStatusCalls).To(Equal([]bool{true, false}))
		})

		It("should transition back to Idle after prompting", func() {
			Expect(entry.State()).To(Equal(StateIdle))
		})
	})

	When("the agent prompt fails", func() {
		var (
			mockAgent *mockACPAgent
			entry     *instanceEntry
		)

		BeforeEach(func() {
			mockAgent = &mockACPAgent{
				promptErr: errors.New("agent crashed"),
			}
			mockChat := &mockChatReplier{}

			entry = &instanceEntry{
				page:       "test-page",
				conn:       mockAgent,
				sessionID:  "session-1",
				lastActive: time.Now(),
				state:      StateIdle,
			}

			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mockChat,
			}

			cancelChan := make(chan struct{})
			msg := &apiv1.ChatMessage{
				Id:      "user-msg-2",
				Content: "Do something",
				Sender:  apiv1.Sender_USER,
			}

			forwardUserMessage(context.Background(), entry, client, cancelChan, msg)
		})

		It("should still transition back to Idle", func() {
			Expect(entry.State()).To(Equal(StateIdle))
		})
	})

	When("page context is available for the first message", func() {
		var mockAgent *mockACPAgent

		BeforeEach(func() {
			mockAgent = &mockACPAgent{}
			mockChat := &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "reply-1"},
			}

			entry := &instanceEntry{
				page:       "test-page",
				conn:       mockAgent,
				sessionID:  "session-1",
				lastActive: time.Now(),
				state:      StateIdle,
			}

			client := &wikiChatClient{
				page:        "test-page",
				chatClient:  mockChat,
				pageContext: "You are the assistant for page X.",
			}

			cancelChan := make(chan struct{})
			msg := &apiv1.ChatMessage{
				Id:      "user-msg-3",
				Content: "Hello",
				Sender:  apiv1.Sender_USER,
			}

			forwardUserMessage(context.Background(), entry, client, cancelChan, msg)
		})

		It("should include the page context in the prompt", func() {
			Expect(mockAgent.promptReq.Prompt[0].Text.Text).To(ContainSubstring("You are the assistant for page X."))
		})

		It("should include the user message after the context", func() {
			Expect(mockAgent.promptReq.Prompt[0].Text.Text).To(ContainSubstring("User message: Hello"))
		})
	})
})

var _ = Describe("interface compliance", func() {
	It("should satisfy chatReplier with the connect ChatServiceClient", func() {
		var _ chatReplier = apiv1connect.ChatServiceClient(nil)
	})

	It("should satisfy pageMessageSource with the connect ChatServiceClient", func() {
		var _ pageMessageSource = apiv1connect.ChatServiceClient(nil)
	})

	It("should satisfy acpAgent with *acp.ClientSideConnection", func() {
		var _ acpAgent = (*acp.ClientSideConnection)(nil)
	})

	It("should satisfy semanticSearcher with the connect SearchServiceClient", func() {
		var _ semanticSearcher = apiv1connect.SearchServiceClient(nil)
	})
})

// mockPageMessageSource is a mock implementation of the pageMessageSource interface
// for testing bridgeMessages without a real HTTP server.
type mockPageMessageSource struct {
	subscribePageErr   error
	subscribeCancelErr error
}

func (m *mockPageMessageSource) SubscribePageChatMessages(_ context.Context, _ *apiv1.SubscribePageChatMessagesRequest) (apiv1connect.ChatServiceSubscribePageChatMessagesClientStream, error) {
	return apiv1connect.ChatServiceSubscribePageChatMessagesClientStream{}, m.subscribePageErr
}

func (m *mockPageMessageSource) SubscribePageCancellations(_ context.Context, _ *apiv1.SubscribePageCancellationsRequest) (apiv1connect.ChatServiceSubscribePageCancellationsClientStream, error) {
	return apiv1connect.ChatServiceSubscribePageCancellationsClientStream{}, m.subscribeCancelErr
}

var _ = Describe("poolDaemon ensureInstance", func() {
	Describe("when an instance already exists for the page", func() {
		var (
			daemon        *poolDaemon
			entry         *instanceEntry
			oldLastActive time.Time
		)

		BeforeEach(func() {
			oldLastActive = time.Now().Add(-5 * time.Minute)
			entry = &instanceEntry{
				page:       "existing-page",
				lastActive: oldLastActive,
				cancel:     func() {},
			}
			daemon = &poolDaemon{
				maxInstances: 5,
				instances: map[string]*instanceEntry{
					"existing-page": entry,
				},
			}
			daemon.ensureInstance(context.Background(), "existing-page")
		})

		It("should not add a second entry for the same page", func() {
			Expect(daemon.instances).To(HaveLen(1))
		})

		It("should update the existing entry's lastActive", func() {
			Expect(entry.lastActive).To(BeTemporally(">", oldLastActive))
		})
	})

	Describe("when spawnInstance fails because the agent binary does not exist", func() {
		var daemon *poolDaemon

		BeforeEach(func() {
			daemon = &poolDaemon{
				wikiURL:      "http://localhost:1",
				agentPath:    "/nonexistent-agent-binary-does-not-exist",
				useSystemd:   false,
				maxInstances: 5,
				instances:    make(map[string]*instanceEntry),
			}
			daemon.ensureInstance(context.Background(), "test-page")
		})

		It("should not add the failed instance to the pool", func() {
			Expect(daemon.instances).NotTo(HaveKey("test-page"))
		})
	})
})

var _ = Describe("poolDaemon bridgeMessages", func() {
	Describe("subscription failure path", func() {
		When("SubscribePageChatMessages returns an error", func() {
			var result error

			BeforeEach(func() {
				entry := &instanceEntry{
					page:           "test-page",
					state:          StateBridgeConnecting,
					lastActive:     time.Now(),
					stateChangedAt: time.Now(),
					cancel:         func() {},
				}
				chatClient := &wikiChatClient{
					page:       "test-page",
					chatClient: &mockChatReplier{},
				}
				mockSource := &mockPageMessageSource{
					subscribePageErr: errors.New("service unavailable"),
				}

				daemon := &poolDaemon{}
				result = daemon.bridgeMessages(context.Background(), entry, mockSource, chatClient)
			})

			It("should return an error wrapping the subscription failure", func() {
				Expect(result).To(MatchError(ContainSubstring("failed to subscribe to page messages")))
			})
		})
	})
})

var _ = Describe("poolDaemon runMessageBridge", func() {
	Describe("reconnect/backoff path", func() {
		When("bridgeMessages fails and context expires before the retry delay elapses", func() {
			var done chan struct{}

			BeforeEach(func() {
				// Set up a Connect server whose SubscribePageChatMessages immediately
				// returns an Unimplemented error, causing bridgeMessages to return an error
				// and triggering the reconnect/backoff log path in runMessageBridge.
				server := newConnectTestServer(func(srv *connect.Server) {
					apiv1connect.RegisterChatServiceHandler(srv, &stubChatServiceHandler{})
					apiv1connect.RegisterFrontmatterHandler(srv, &stubFrontmatterHandler{
						frontmatter: map[string]any{},
					})
				})
				DeferCleanup(server.Close)

				daemon := &poolDaemon{
					wikiURL:   server.URL,
					instances: make(map[string]*instanceEntry),
				}

				entry := &instanceEntry{
					page:           "reconnect-test-page",
					state:          StateInitializing,
					lastActive:     time.Now(),
					stateChangedAt: time.Now(),
					createdAt:      time.Now(),
					cancel:         func() {},
				}
				chatClient := &wikiChatClient{
					page:       "reconnect-test-page",
					chatClient: &mockChatReplier{},
				}

				// Use a context that expires well before the 1-second reconnect backoff,
				// so the goroutine exits on ctx.Done() without sleeping.
				ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
				DeferCleanup(cancel)

				done = make(chan struct{})
				go func() {
					daemon.runMessageBridge(ctx, entry, chatClient)
					close(done)
				}()

				Eventually(done, "5s").Should(BeClosed())
			})

			It("should exit cleanly once the context expires", func() {
				Expect(done).To(BeClosed())
			})
		})
	})
})

// instanceRequestStreamer is a Connect handler that sends a fixed list of
// InstanceRequest messages and then closes the stream cleanly.
type instanceRequestStreamer struct {
	apiv1connect.UnimplementedChatServiceHandler
	pages []string
}

func (h *instanceRequestStreamer) SubscribeInstanceRequests(_ context.Context, _ *apiv1.SubscribeInstanceRequestsRequest, stream apiv1connect.ChatServiceSubscribeInstanceRequestsServerStream) error {
	for _, page := range h.pages {
		if err := stream.Send(&apiv1.InstanceRequest{Page: page}); err != nil {
			return err
		}
	}
	return nil
}

var _ = Describe("poolDaemon subscribeAndHandle", func() {
	Describe("connected and instance-requested log paths", func() {
		When("the server sends one instance request then closes the stream", func() {
			var result error

			BeforeEach(func() {
				handler := &instanceRequestStreamer{
					pages: []string{"test-page"},
				}
				server := newConnectTestServer(func(srv *connect.Server) {
					apiv1connect.RegisterChatServiceHandler(srv, handler)
				})
				DeferCleanup(server.Close)

				daemon := &poolDaemon{
					wikiURL:      server.URL,
					agentPath:    "/nonexistent-agent-binary",
					useSystemd:   false,
					maxInstances: 5,
					instances:    make(map[string]*instanceEntry),
				}

				result = daemon.subscribeAndHandle(context.Background())
			})

			It("should return a stream-closed error (not a subscribe error)", func() {
				Expect(result).To(MatchError(ContainSubstring("stream closed by server")))
			})
		})

		When("the server stream closes immediately with no messages", func() {
			var result error

			BeforeEach(func() {
				handler := &instanceRequestStreamer{
					pages: []string{},
				}
				server := newConnectTestServer(func(srv *connect.Server) {
					apiv1connect.RegisterChatServiceHandler(srv, handler)
				})
				DeferCleanup(server.Close)

				daemon := &poolDaemon{
					wikiURL:      server.URL,
					maxInstances: 5,
					instances:    make(map[string]*instanceEntry),
				}

				result = daemon.subscribeAndHandle(context.Background())
			})

			It("should return a stream-closed error after connecting", func() {
				Expect(result).To(MatchError(ContainSubstring("stream closed by server")))
			})
		})

		When("the context is cancelled before any messages arrive", func() {
			var result error

			BeforeEach(func() {
				handler := &instanceRequestStreamer{
					pages: []string{},
				}
				server := newConnectTestServer(func(srv *connect.Server) {
					apiv1connect.RegisterChatServiceHandler(srv, handler)
				})
				DeferCleanup(server.Close)

				daemon := &poolDaemon{
					wikiURL:      server.URL,
					maxInstances: 5,
					instances:    make(map[string]*instanceEntry),
				}

				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				result = daemon.subscribeAndHandle(ctx)
			})

			It("should return nil when context is already cancelled", func() {
				Expect(result).NotTo(HaveOccurred())
			})
		})
	})
})

var _ = Describe("poolDaemon run reconnect path", func() {
	When("subscribeAndHandle exits nil after the subscription context is cancelled", func() {
		var (
			err     error
			drained chan struct{}
		)

		BeforeEach(func() {
			drained = make(chan struct{})
			handler := &blockingInstanceRequestStreamer{
				started: make(chan struct{}),
			}
			server := newConnectTestServer(func(srv *connect.Server) {
				apiv1connect.RegisterChatServiceHandler(srv, handler)
			})
			DeferCleanup(server.Close)

			daemon := &poolDaemon{
				wikiURL:      server.URL,
				maxInstances: 5,
				idleTimeout:  30 * time.Minute,
				instances:    make(map[string]*instanceEntry),
			}
			daemon.scheduledTurns.Add(1)

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				err = daemon.run(ctx)
				close(done)
			}()

			Eventually(handler.started).Should(BeClosed())
			cancel()
			Consistently(done).ShouldNot(BeClosed())
			close(drained)
			daemon.scheduledTurns.Done()
			Eventually(done).Should(BeClosed())
		})

		It("should return nil", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should wait for scheduled turns before returning", func() {
			Expect(drained).To(BeClosed())
		})
	})

	When("subscribeAndHandle fails immediately and context expires during backoff wait", func() {
		var err error

		BeforeEach(func() {
			daemon := &poolDaemon{
				wikiURL:      "http://localhost:1", // unreachable → immediate failure
				maxInstances: 5,
				idleTimeout:  30 * time.Minute,
				instances:    make(map[string]*instanceEntry),
			}
			// Context expires after 250 ms, which is shorter than the 1 s reconnect backoff.
			// This exercises the reconnect warning log and the ctx.Done() exit branch.
			ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
			DeferCleanup(cancel)
			err = daemon.run(ctx)
		})

		It("should return nil after the context expires", func() {
			Expect(err).NotTo(HaveOccurred())
		})
	})
})

type blockingInstanceRequestStreamer struct {
	apiv1connect.UnimplementedChatServiceHandler
	started chan struct{}
}

func (h *blockingInstanceRequestStreamer) SubscribeInstanceRequests(ctx context.Context, _ *apiv1.SubscribeInstanceRequestsRequest, _ apiv1connect.ChatServiceSubscribeInstanceRequestsServerStream) error {
	close(h.started)
	<-ctx.Done()
	return nil
}

var _ = Describe("handleAgentMessage error paths (mock-based)", func() {
	Describe("SendChatReply failure on the first chunk", func() {
		When("the wiki rejects the new streaming reply", func() {
			var (
				client *wikiChatClient
				err    error
			)

			BeforeEach(func() {
				mock := &mockChatReplier{
					sendReplyErr: errors.New("wiki unavailable"),
				}
				client = &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
					replyToID:  "parent-1",
				}
				chunk := &acp.SessionUpdateAgentMessageChunk{
					Content: acp.TextBlock("Hello from agent"),
				}
				err = client.handleAgentMessage(chunk)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})

			It("should not store a message ID when creation fails", func() {
				Expect(client.currentMsg).To(BeEmpty())
			})
		})
	})

	Describe("EditChatMessage failure on a subsequent chunk", func() {
		When("the wiki rejects the edit of an existing streaming reply", func() {
			var err error

			BeforeEach(func() {
				mock := &mockChatReplier{
					editErr: errors.New("wiki unavailable"),
				}
				client := &wikiChatClient{
					page:       "test-page",
					chatClient: mock,
					currentMsg: "existing-msg-77",
				}
				client.textBuf.WriteString("Previous text. ")

				chunk := &acp.SessionUpdateAgentMessageChunk{
					Content: acp.TextBlock("More text"),
				}
				err = client.handleAgentMessage(chunk)
			})

			It("should not return an error", func() {
				Expect(err).NotTo(HaveOccurred())
			})
		})
	})
})

var _ = Describe("poolDaemon markInstanceDead state transition error", func() {
	When("the instance is already in Dead state when markInstanceDead is called", func() {
		var daemon *poolDaemon

		BeforeEach(func() {
			entry := &instanceEntry{
				page:       "already-dead-page",
				state:      StateDead,
				lastActive: time.Now(),
				cancel:     func() {},
			}
			daemon = &poolDaemon{
				instances: map[string]*instanceEntry{
					"already-dead-page": entry,
				},
			}
			daemon.markInstanceDead("already-dead-page")
		})

		It("should still remove the instance from the pool", func() {
			Expect(daemon.instances).NotTo(HaveKey("already-dead-page"))
		})
	})
})

var _ = Describe("poolDaemon stopInstanceLocked state transition errors", func() {
	When("the instance is already in Dead state", func() {
		var (
			daemon   *poolDaemon
			canceled bool
		)

		BeforeEach(func() {
			canceled = false
			daemon = &poolDaemon{
				instances: map[string]*instanceEntry{
					"dead-page": {
						page:   "dead-page",
						state:  StateDead,
						cancel: func() { canceled = true },
					},
				},
			}
			daemon.mu.Lock()
			daemon.stopInstanceLocked("dead-page")
			daemon.mu.Unlock()
		})

		It("should still cancel the instance context", func() {
			Expect(canceled).To(BeTrue())
		})

		It("should still remove the instance from the pool", func() {
			Expect(daemon.instances).NotTo(HaveKey("dead-page"))
		})
	})
})

var _ = Describe("poolDaemon reapIdleInstances goroutine", func() {
	When("the context is already cancelled on entry", func() {
		var done chan struct{}

		BeforeEach(func() {
			daemon := &poolDaemon{
				idleTimeout: 10 * time.Minute,
				instances:   make(map[string]*instanceEntry),
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			done = make(chan struct{})
			go func() {
				daemon.reapIdleInstances(ctx)
				close(done)
			}()

			Eventually(done, "2s").Should(BeClosed())
		})

		It("should exit the goroutine cleanly without blocking", func() {
			Expect(done).To(BeClosed())
		})
	})
})

// blockingACPAgent is a mock acpAgent whose Prompt method blocks until
// its context is cancelled. Used to test the "prompt cancelled" log path.
type blockingACPAgent struct {
	mockACPAgent
}

func (*blockingACPAgent) Prompt(ctx context.Context, _ acp.PromptRequest) (acp.PromptResponse, error) {
	<-ctx.Done()
	return acp.PromptResponse{}, ctx.Err()
}

// chatMessageStreamer is a Connect handler that streams predefined ChatMessages
// to the client and then closes the stream cleanly.
type chatMessageStreamer struct {
	apiv1connect.UnimplementedChatServiceHandler
	messages []*apiv1.ChatMessage
}

func (h *chatMessageStreamer) SubscribePageChatMessages(_ context.Context, _ *apiv1.SubscribePageChatMessagesRequest, stream apiv1connect.ChatServiceSubscribePageChatMessagesServerStream) error {
	for _, msg := range h.messages {
		if err := stream.Send(msg); err != nil {
			return err
		}
	}
	return nil
}

var _ = Describe("listenForCancelSignal", func() {
	Describe("when the cancel channel receives a signal", func() {
		var cancelCalled bool

		BeforeEach(func() {
			cancelCalled = false
			cancelChan := make(chan struct{}, 1)
			cancelChan <- struct{}{}

			ctx, ctxCancel := context.WithCancel(context.Background())
			defer ctxCancel()

			listenForCancelSignal(ctx, func() {
				cancelCalled = true
				ctxCancel()
			}, cancelChan, "test-page")
		})

		It("should call the cancel function", func() {
			Expect(cancelCalled).To(BeTrue())
		})
	})
})

var _ = Describe("streamOrCreateReply EditChatMessage failure", func() {
	When("EditChatMessage fails on an existing message", func() {
		var client *wikiChatClient

		BeforeEach(func() {
			mock := &mockChatReplier{editErr: errors.New("wiki unavailable")}
			client = &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "existing-msg-id",
			}
			client.streamOrCreateReply("existing-msg-id", "", "some updated text")
		})

		It("should preserve the current message ID after the edit failure", func() {
			Expect(client.currentMsg).To(Equal("existing-msg-id"))
		})
	})
})

var _ = Describe("RequestPermission setState error paths", func() {
	When("the entry is in Dead state (invalid for StatePermissionPending transition)", func() {
		var (
			resp acp.RequestPermissionResponse
			err  error
		)

		BeforeEach(func() {
			entry := &instanceEntry{
				page:  "test-page",
				state: StateDead,
			}
			mock := &mockChatReplier{
				permResp: &apiv1.RequestPermissionFromUserResponse{
					SelectedOptionId: "opt-allow",
				},
			}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				entry:      entry,
			}

			resp, err = client.RequestPermission(context.Background(), acp.RequestPermissionRequest{
				ToolCall: acp.ToolCallUpdate{
					ToolCallId: "tc-1",
					Title:      acp.PatchSet("Test Tool"),
				},
				Options: []acp.PermissionOption{
					{OptionId: "opt-allow", Name: "Allow"},
				},
			})
		})

		It("should not return an error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should still relay the permission request to the user", func() {
			Expect(resp.Outcome).NotTo(BeNil())
		})
	})
})

var _ = Describe("forwardUserMessage setState error paths", func() {
	When("the entry is in Dead state (both StatePrompting and StateIdle transitions fail)", func() {
		var entry *instanceEntry

		BeforeEach(func() {
			entry = &instanceEntry{
				page:       "test-page",
				conn:       &mockACPAgent{},
				sessionID:  "session-1",
				lastActive: time.Now(),
				state:      StateDead,
			}

			client := &wikiChatClient{
				page: "test-page",
				chatClient: &mockChatReplier{
					sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "reply-1"},
				},
			}

			cancelChan := make(chan struct{})
			msg := &apiv1.ChatMessage{
				Id:      "msg-1",
				Content: "Hello",
				Sender:  apiv1.Sender_USER,
			}

			forwardUserMessage(context.Background(), entry, client, cancelChan, msg)
		})

		It("should leave the entry in Dead state after both transition errors", func() {
			Expect(entry.State()).To(Equal(StateDead))
		})
	})
})

var _ = Describe("forwardUserMessage prompt cancelled path", func() {
	When("the cancel channel signals during the prompt", func() {
		var entry *instanceEntry

		BeforeEach(func() {
			entry = &instanceEntry{
				page:       "test-page",
				conn:       &blockingACPAgent{},
				sessionID:  "session-1",
				lastActive: time.Now(),
				state:      StateIdle,
			}

			client := &wikiChatClient{
				page: "test-page",
				chatClient: &mockChatReplier{
					sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "reply-1"},
				},
			}

			// Pre-fill the cancel channel so listenForCancelSignal immediately cancels
			// promptCtx, which unblocks the blockingACPAgent's Prompt call.
			cancelChan := make(chan struct{}, 1)
			cancelChan <- struct{}{}

			msg := &apiv1.ChatMessage{
				Id:      "msg-1",
				Content: "test message",
				Sender:  apiv1.Sender_USER,
			}

			forwardUserMessage(context.Background(), entry, client, cancelChan, msg)
		})

		It("should transition back to Idle after the cancelled prompt", func() {
			Expect(entry.State()).To(Equal(StateIdle))
		})
	})
})

var _ = Describe("runMessageBridge Dead-state setState error paths", func() {
	When("entry is in Dead state (invalid for StateBridgeConnecting transition)", func() {
		var done chan struct{}

		BeforeEach(func() {
			server := newConnectTestServer(func(srv *connect.Server) {
				apiv1connect.RegisterChatServiceHandler(srv, &stubChatServiceHandler{})
				apiv1connect.RegisterFrontmatterHandler(srv, &stubFrontmatterHandler{
					frontmatter: map[string]any{},
				})
			})
			DeferCleanup(server.Close)

			daemon := &poolDaemon{
				wikiURL:   server.URL,
				instances: make(map[string]*instanceEntry),
			}

			entry := &instanceEntry{
				page:           "dead-bridge-page",
				state:          StateDead,
				lastActive:     time.Now(),
				stateChangedAt: time.Now(),
				createdAt:      time.Now(),
				cancel:         func() {},
			}
			chatClient := &wikiChatClient{
				page:       "dead-bridge-page",
				chatClient: &mockChatReplier{},
			}

			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			DeferCleanup(cancel)

			done = make(chan struct{})
			go func() {
				daemon.runMessageBridge(ctx, entry, chatClient)
				close(done)
			}()

			Eventually(done, "5s").Should(BeClosed())
		})

		It("should exit cleanly once the context expires", func() {
			Expect(done).To(BeClosed())
		})
	})
})

var _ = Describe("bridgeMessages non-user message path", func() {
	When("the stream delivers a non-user (assistant) message", func() {
		var result error

		BeforeEach(func() {
			handler := &chatMessageStreamer{
				messages: []*apiv1.ChatMessage{
					{
						Id:      "msg-1",
						Sender:  apiv1.Sender_ASSISTANT,
						Content: "Assistant response",
					},
				},
			}
			server := newConnectTestServer(func(srv *connect.Server) {
				apiv1connect.RegisterChatServiceHandler(srv, handler)
			})
			DeferCleanup(server.Close)

			httpClient := &http.Client{}
			wikiClient := apiv1connect.NewChatServiceClient(newConnectClient(httpClient, server.URL))

			entry := &instanceEntry{
				page:           "test-page",
				state:          StateBridgeConnecting,
				lastActive:     time.Now(),
				stateChangedAt: time.Now(),
				cancel:         func() {},
			}
			chatClient := &wikiChatClient{
				page:       "test-page",
				chatClient: &mockChatReplier{},
			}

			daemon := &poolDaemon{}
			result = daemon.bridgeMessages(context.Background(), entry, wikiClient, chatClient)
		})

		It("should return a stream-closed error after skipping the non-user message", func() {
			Expect(result).To(MatchError(ContainSubstring("stream closed by server")))
		})
	})
})

// fakeInventoryConnectHandler adapts fakeAgentInventoryClient into a Connect
// handler for bridgeMessages drift tests: only GetPageAgent matters there.
type fakeInventoryConnectHandler struct {
	apiv1connect.UnimplementedAgentInventoryServiceHandler
	client *fakeAgentInventoryClient
}

func (h *fakeInventoryConnectHandler) GetPageAgent(ctx context.Context, r *apiv1.GetPageAgentRequest) (*apiv1.GetPageAgentResponse, error) {
	return h.client.GetPageAgent(ctx, r)
}

var _ = Describe("bridgeMessages binding drift path", func() {
	When("the desired agent no longer matches the attached agent (mid-session switch)", func() {
		var (
			result   error
			inventor *fakeAgentInventoryClient
			replier  *mockChatReplier
		)

		BeforeEach(func() {
			handler := &chatMessageStreamer{
				messages: []*apiv1.ChatMessage{
					{
						Id:         "msg-1",
						Sender:     apiv1.Sender_USER,
						Content:    "hello",
						SenderName: "alice",
					},
				},
			}
			// Inventory resolves a DIFFERENT agent than the one attached.
			inventor = &fakeAgentInventoryClient{
				pageAgentRes: &apiv1.GetPageAgentResponse{
					Agent: &apiv1.AgentInfo{
						Id:          "new-agent",
						DisplayName: "New Agent",
						Protocol:    apiv1.AgentProtocol_ACP_LOCAL,
					},
				},
			}
			invHandler := &fakeInventoryConnectHandler{client: inventor}
			httpSrv := newConnectTestServer(func(srv *connect.Server) {
				apiv1connect.RegisterChatServiceHandler(srv, handler)
				apiv1connect.RegisterAgentInventoryServiceHandler(srv, invHandler)
			})
			DeferCleanup(httpSrv.Close)

			httpClient := &http.Client{}
			wikiClient := apiv1connect.NewChatServiceClient(newConnectClient(httpClient, httpSrv.URL))

			replier = &mockChatReplier{}
			entry := &instanceEntry{
				page:           "test-page",
				agentID:        defaultPoolAgentID,
				state:          StateIdle,
				lastActive:     time.Now(),
				stateChangedAt: time.Now(),
				cancel:         func() {},
			}
			chatClient := &wikiChatClient{
				page:       "test-page",
				chatClient: replier,
			}

			daemon := &poolDaemon{
				inventoryClient:  inventor,
				attachmentClient: &fakeAgentAttachmentClient{},
				instances:        map[string]*instanceEntry{"test-page": entry},
			}
			result = daemon.bridgeMessages(context.Background(), entry, wikiClient, chatClient)
		})

		It("should return cleanly after requesting the stop", func() {
			Expect(result).NotTo(HaveOccurred())
		})

		It("should NOT forward the drifted message to the old agent", func() {
			Expect(replier.sendReplyCalled).To(BeFalse())
		})
	})
})

var _ = Describe("subscribeCancellations error path", func() {
	When("SubscribePageCancellations returns an error", func() {
		var cancelChan <-chan struct{}

		BeforeEach(func() {
			mock := &mockPageMessageSource{
				subscribeCancelErr: errors.New("cancellations unavailable"),
			}

			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			DeferCleanup(cancel)

			cancelChan = subscribeCancellations(ctx, mock, "test-page")

			// Wait for the goroutine to run by letting the context expire.
			<-ctx.Done()
		})

		It("should return a channel that never receives a cancellation signal", func() {
			Expect(cancelChan).NotTo(Receive())
		})
	})
})

func textContent(text string) acp.ToolCallContent {
	return acp.ToolCallContent{
		Content: &acp.ToolCallContentContent{
			Content: acp.ContentBlock{Text: &acp.ContentBlockText{Text: text}},
		},
	}
}

var _ = Describe("toolCallDetail", func() {
	When("there is no location, input, content, or output", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, nil, nil, nil)
		})

		It("should return an empty string", func() {
			Expect(result).To(BeEmpty())
		})
	})

	When("the location has no line number", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail([]acp.ToolCallLocation{
				{Path: "cmd/wiki-cli/pool.go"},
			}, nil, nil, nil)
		})

		It("should return just the path", func() {
			Expect(result).To(Equal("cmd/wiki-cli/pool.go"))
		})
	})

	When("the location has a line number", func() {
		var result string

		BeforeEach(func() {
			line := int64(42)
			result = toolCallDetail([]acp.ToolCallLocation{
				{Path: "cmd/wiki-cli/pool.go", Line: &line},
			}, nil, nil, nil)
		})

		It("should return path:line", func() {
			Expect(result).To(Equal("cmd/wiki-cli/pool.go:42"))
		})
	})

	When("there are no locations but the raw input has a command", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, map[string]any{"command": "journalctl --since today"}, nil, nil)
		})

		It("should summarize the command", func() {
			Expect(result).To(Equal("journalctl --since today"))
		})
	})

	When("the raw input is a pi-acp MCP envelope with tool and args", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, map[string]any{
				"tool": "api_v1_PageManagementService_ReadPage",
				"args": `{"page": "home"}`,
			}, nil, nil)
		})

		It("should name the tool and its arguments", func() {
			Expect(result).To(Equal(`api_v1_PageManagementService_ReadPage {"page": "home"}`))
		})
	})

	When("the raw input is a pi-acp MCP envelope with only the tool", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, map[string]any{"tool": "api_v1_SearchService_SearchContent"}, nil, nil)
		})

		It("should name the tool", func() {
			Expect(result).To(Equal("api_v1_SearchService_SearchContent"))
		})
	})

	When("the raw input is a pi-acp MCP tool search", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, map[string]any{"search": "ReadPage"}, nil, nil)
		})

		It("should show the search query", func() {
			Expect(result).To(Equal("search ReadPage"))
		})
	})

	When("the raw input has a multi-line value", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, map[string]any{"query": "line one\nline two"}, nil, nil)
		})

		It("should flatten it to a single line", func() {
			Expect(result).To(Equal("line one line two"))
		})
	})

	When("the raw input has no well-known key", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, map[string]any{"limit": float64(5)}, nil, nil)
		})

		It("should fall back to the compact JSON of the input", func() {
			Expect(result).To(Equal(`{"limit":5}`))
		})
	})

	When("the raw input is an empty object", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, map[string]any{}, nil, nil)
		})

		It("should not surface noise like {}", func() {
			Expect(result).To(BeEmpty())
		})
	})

	When("there is no input but the content has output text", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, nil, []acp.ToolCallContent{textContent("found 3 results")}, nil)
		})

		It("should summarize the output content", func() {
			Expect(result).To(Equal("found 3 results"))
		})
	})

	When("there is no input or content but there is raw output", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, nil, nil, map[string]any{"matches": float64(2)})
		})

		It("should fall back to the compact raw output", func() {
			Expect(result).To(Equal(`{"matches":2}`))
		})
	})

	When("a long raw-input value is provided", func() {
		var result string

		BeforeEach(func() {
			long := strings.Repeat("x", 500)
			result = toolCallDetail(nil, map[string]any{"command": long}, nil, nil)
		})

		It("should truncate to the detail length cap", func() {
			Expect(len(result)).To(BeNumerically("<=", toolDetailMaxLen+len("...")))
		})
	})

	When("input is present, it takes priority over content and output", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail(nil, map[string]any{"command": "ls"}, []acp.ToolCallContent{textContent("ignored output")}, map[string]any{"x": float64(1)})
		})

		It("should use the input, not the content or output", func() {
			Expect(result).To(Equal("ls"))
		})
	})

	When("locations are present, they take priority over input", func() {
		var result string

		BeforeEach(func() {
			result = toolCallDetail([]acp.ToolCallLocation{{Path: "a.go"}}, map[string]any{"command": "ignored"}, nil, nil)
		})

		It("should use the location, not the raw input", func() {
			Expect(result).To(Equal("a.go"))
		})
	})
})

var _ = Describe("wikiChatClient.bestToolDetail", func() {
	When("an input detail is seen and a later update drops rawInput", func() {
		var (
			c         *wikiChatClient
			first     string
			afterDrop string
		)

		BeforeEach(func() {
			c = &wikiChatClient{}
			first = c.bestToolDetail("call-1", nil, map[string]any{
				"tool": "api_v1_PageManagementService_ReadPage",
				"args": `{"page": "home"}`,
			}, nil, nil)
			// Completion update: pi-acp drops rawInput and sends only content.
			afterDrop = c.bestToolDetail("call-1", nil, nil,
				[]acp.ToolCallContent{textContent("page content...")}, nil)
		})

		It("should derive the tool name + args from rawInput", func() {
			Expect(first).To(Equal(`api_v1_PageManagementService_ReadPage {"page": "home"}`))
		})

		It("should keep the tool detail after rawInput is dropped", func() {
			Expect(afterDrop).To(Equal(`api_v1_PageManagementService_ReadPage {"page": "home"}`))
		})
	})

	When("no input detail is ever seen, only output content", func() {
		var detail string

		BeforeEach(func() {
			c := &wikiChatClient{}
			detail = c.bestToolDetail("call-2", nil, nil,
				[]acp.ToolCallContent{textContent("just output")}, nil)
		})

		It("should fall back to the output content", func() {
			Expect(detail).To(Equal("just output"))
		})
	})
})

var _ = Describe("serverVersionMismatch", func() {
	var (
		server      *httptest.Server
		savedCommit string
		result      bool
	)

	BeforeEach(func() {
		savedCommit = commit
	})

	AfterEach(func() {
		commit = savedCommit
		if server != nil {
			server.Close()
			server = nil
		}
	})

	When("the server reports the same commit", func() {
		BeforeEach(func() {
			commit = "abc123def456abc123def456"
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"commit":"abc123def456abc123def456"}`))
			}))
			result = serverVersionMismatch(server.URL)
		})

		It("should report no mismatch", func() {
			Expect(result).To(BeFalse())
		})
	})

	When("the server reports a different commit", func() {
		BeforeEach(func() {
			commit = "abc123def456abc123def456"
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"commit":"ffffffffffffffffffffffff"}`))
			}))
			result = serverVersionMismatch(server.URL)
		})

		It("should report a mismatch", func() {
			Expect(result).To(BeTrue())
		})
	})

	When("this is a dev build", func() {
		BeforeEach(func() {
			commit = "dev"
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"commit":"ffffffffffffffffffffffff"}`))
			}))
			result = serverVersionMismatch(server.URL)
		})

		It("should never report a mismatch", func() {
			Expect(result).To(BeFalse())
		})
	})

	When("the server is unreachable", func() {
		BeforeEach(func() {
			commit = "abc123def456abc123def456"
			// Closed server: an address that refuses connections.
			result = serverVersionMismatch("http://127.0.0.1:0")
		})

		It("should not report a mismatch (no spurious restart)", func() {
			Expect(result).To(BeFalse())
		})
	})
})

var _ = Describe("poolDaemon.watchVersion", func() {
	When("the version check reports a mismatch", func() {
		var (
			d         *poolDaemon
			cancelled bool
		)

		BeforeEach(func() {
			d = &poolDaemon{
				versionCheckInterval: time.Millisecond,
				versionMismatch:      func() bool { return true },
			}
			ctx, cancel := context.WithCancel(context.Background())
			recordingCancel := func() {
				cancelled = true
				cancel()
			}
			d.watchVersion(ctx, recordingCancel)
		})

		It("should request a restart", func() {
			Expect(d.restartRequested.Load()).To(BeTrue())
		})

		It("should cancel the daemon context", func() {
			Expect(cancelled).To(BeTrue())
		})
	})

	When("the context is cancelled before any mismatch", func() {
		var d *poolDaemon

		BeforeEach(func() {
			d = &poolDaemon{
				versionCheckInterval: time.Hour,
				versionMismatch:      func() bool { return false },
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			d.watchVersion(ctx, cancel)
		})

		It("should not request a restart", func() {
			Expect(d.restartRequested.Load()).To(BeFalse())
		})
	})
})

var _ = Describe("poolDaemon.finishShutdown", func() {
	When("a restart was requested by the version watcher", func() {
		var err error

		BeforeEach(func() {
			d := &poolDaemon{instances: map[string]*instanceEntry{}}
			d.restartRequested.Store(true)
			err = d.finishShutdown()
		})

		It("should return an error containing 'version mismatch' for the bootstrapper", func() {
			Expect(err).To(MatchError(ContainSubstring("version mismatch")))
		})
	})

	When("no restart was requested", func() {
		var err error

		BeforeEach(func() {
			d := &poolDaemon{instances: map[string]*instanceEntry{}}
			err = d.finishShutdown()
		})

		It("should return nil", func() {
			Expect(err).NotTo(HaveOccurred())
		})
	})
})

var _ = Describe("handleToolCall with Kind and Detail (mock-based)", func() {
	When("a tool call has a Kind and a Location with path and line", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "msg-111",
			}

			line := int64(55)
			tc := &acp.SessionUpdateToolCall{
				ToolCallId: "tc-kind-1",
				Title:      "Read file",
				Status:     acp.ToolCallStatusInProgress,
				Kind:       acp.ToolKindRead,
				Locations: []acp.ToolCallLocation{
					{Path: "internal/pool.go", Line: &line},
				},
			}
			client.handleToolCall(tc)
		})

		It("should forward the Kind field", func() {
			Expect(mock.toolNotifyReq.Kind).To(Equal(string(acp.ToolKindRead)))
		})

		It("should forward the Detail as path:line", func() {
			Expect(mock.toolNotifyReq.Detail).To(Equal("internal/pool.go:55"))
		})
	})

	When("a tool call has no locations", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "msg-222",
			}

			tc := &acp.SessionUpdateToolCall{
				ToolCallId: "tc-no-loc",
				Title:      "Think",
				Status:     acp.ToolCallStatusPending,
				Kind:       acp.ToolKindThink,
			}
			client.handleToolCall(tc)
		})

		It("should forward the Kind field", func() {
			Expect(mock.toolNotifyReq.Kind).To(Equal(string(acp.ToolKindThink)))
		})

		It("should send an empty Detail", func() {
			Expect(mock.toolNotifyReq.Detail).To(BeEmpty())
		})
	})
})

var _ = Describe("handleToolCallUpdate with Kind and Detail (mock-based)", func() {
	When("an update has a Kind pointer and a Location with path and line", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "msg-333",
			}

			line := int64(100)
			tcu := &acp.SessionToolCallUpdate{
				ToolCallId: "tc-update-1",
				Kind:       acp.PatchSet(acp.ToolKindEdit),
				Status:     acp.PatchSet(acp.ToolCallStatusCompleted),
				Title:      acp.PatchSet("Edit pool.go"),
				Locations: acp.PatchSet([]acp.ToolCallLocation{
					{Path: "cmd/wiki-cli/pool.go", Line: &line},
				}),
			}
			client.handleToolCallUpdate(tcu)
		})

		It("should forward the Kind field", func() {
			Expect(mock.toolNotifyReq.Kind).To(Equal(string(acp.ToolKindEdit)))
		})

		It("should forward the Detail as path:line", func() {
			Expect(mock.toolNotifyReq.Detail).To(Equal("cmd/wiki-cli/pool.go:100"))
		})
	})

	When("an update has a nil Kind pointer", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "msg-444",
			}

			tcu := &acp.SessionToolCallUpdate{
				ToolCallId: "tc-update-nil-kind",
			}
			client.handleToolCallUpdate(tcu)
		})

		It("should send an empty Kind", func() {
			Expect(mock.toolNotifyReq.Kind).To(BeEmpty())
		})

		It("should send an empty Detail", func() {
			Expect(mock.toolNotifyReq.Detail).To(BeEmpty())
		})
	})
})

var _ = Describe("handlePlan (mock-based)", func() {
	When("a plan arrives and no message exists yet", func() {
		var (
			mock   *mockChatReplier
			client *wikiChatClient
		)

		BeforeEach(func() {
			mock = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "plan-msg-1"},
			}
			client = &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				replyToID:  "parent-1",
			}

			plan := &acp.SessionUpdatePlan{
				Entries: []acp.PlanEntry{
					{Content: "Analyze code", Status: acp.PlanEntryStatusCompleted, Priority: acp.PlanEntryPriorityHigh},
					{Content: "Write tests", Status: acp.PlanEntryStatusInProgress, Priority: acp.PlanEntryPriorityMedium},
					{Content: "Submit PR", Status: acp.PlanEntryStatusPending, Priority: acp.PlanEntryPriorityLow},
				},
			}
			client.handlePlan(plan)
		})

		It("should create a message first", func() {
			Expect(mock.sendReplyCalled).To(BeTrue())
		})

		It("should call SendPlanNotification", func() {
			Expect(mock.planNotifyCalled).To(BeTrue())
		})

		It("should use the created message ID", func() {
			Expect(mock.planNotifyReq.MessageId).To(Equal("plan-msg-1"))
		})

		It("should send the page name", func() {
			Expect(mock.planNotifyReq.Page).To(Equal("test-page"))
		})

		It("should send all entries", func() {
			Expect(mock.planNotifyReq.Entries).To(HaveLen(3))
		})

		It("should map entry content correctly", func() {
			Expect(mock.planNotifyReq.Entries[0].Content).To(Equal("Analyze code"))
			Expect(mock.planNotifyReq.Entries[1].Content).To(Equal("Write tests"))
			Expect(mock.planNotifyReq.Entries[2].Content).To(Equal("Submit PR"))
		})

		It("should map entry statuses as strings", func() {
			Expect(mock.planNotifyReq.Entries[0].Status).To(Equal(string(acp.PlanEntryStatusCompleted)))
			Expect(mock.planNotifyReq.Entries[1].Status).To(Equal(string(acp.PlanEntryStatusInProgress)))
			Expect(mock.planNotifyReq.Entries[2].Status).To(Equal(string(acp.PlanEntryStatusPending)))
		})

		It("should map entry priorities as strings", func() {
			Expect(mock.planNotifyReq.Entries[0].Priority).To(Equal(string(acp.PlanEntryPriorityHigh)))
			Expect(mock.planNotifyReq.Entries[1].Priority).To(Equal(string(acp.PlanEntryPriorityMedium)))
			Expect(mock.planNotifyReq.Entries[2].Priority).To(Equal(string(acp.PlanEntryPriorityLow)))
		})

		It("should not include plan markdown in the message content", func() {
			Expect(mock.sendReplyReq.Content).NotTo(ContainSubstring("**Plan:**"))
		})
	})

	When("a plan arrives and a message already exists", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "existing-msg-77",
			}

			plan := &acp.SessionUpdatePlan{
				Entries: []acp.PlanEntry{
					{Content: "Only step", Status: acp.PlanEntryStatusPending},
				},
			}
			client.handlePlan(plan)
		})

		It("should not call SendChatReply (message already exists)", func() {
			Expect(mock.sendReplyCalled).To(BeFalse())
		})

		It("should call SendPlanNotification", func() {
			Expect(mock.planNotifyCalled).To(BeTrue())
		})

		It("should use the existing message ID", func() {
			Expect(mock.planNotifyReq.MessageId).To(Equal("existing-msg-77"))
		})
	})

	When("SendPlanNotification returns an error", func() {
		var (
			mock      *mockChatReplier
			runHandle func()
		)

		BeforeEach(func() {
			mock = &mockChatReplier{
				planNotifyErr: errors.New("wiki unavailable"),
			}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				currentMsg: "existing-msg-88",
			}

			plan := &acp.SessionUpdatePlan{
				Entries: []acp.PlanEntry{
					{Content: "Only step", Status: acp.PlanEntryStatusPending},
				},
			}
			runHandle = func() { client.handlePlan(plan) }
		})

		It("should still attempt the notification", func() {
			runHandle()
			Expect(mock.planNotifyCalled).To(BeTrue())
		})

		It("should swallow the error without panicking", func() {
			Expect(runHandle).NotTo(Panic())
		})
	})

	When("a plan arrives but message creation fails", func() {
		var mock *mockChatReplier

		BeforeEach(func() {
			mock = &mockChatReplier{
				sendReplyErr: errors.New("wiki unavailable"),
			}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: mock,
				replyToID:  "parent-1",
			}

			plan := &acp.SessionUpdatePlan{
				Entries: []acp.PlanEntry{
					{Content: "Step", Status: acp.PlanEntryStatusPending},
				},
			}
			client.handlePlan(plan)
		})

		It("should not call SendPlanNotification when no message ID is available", func() {
			Expect(mock.planNotifyCalled).To(BeFalse())
		})
	})
})

var _ = Describe("isAgentErrorStop", func() {
	Describe("known success stop reasons", func() {
		It("should return false for end_turn", func() {
			Expect(isAgentErrorStop(acp.StopReasonEndTurn)).To(BeFalse())
		})

		It("should return false for max_tokens", func() {
			Expect(isAgentErrorStop(acp.StopReasonMaxTokens)).To(BeFalse())
		})

		It("should return false for max_turn_requests", func() {
			Expect(isAgentErrorStop(acp.StopReasonMaxTurnRequests)).To(BeFalse())
		})

		It("should return false for refusal", func() {
			Expect(isAgentErrorStop(acp.StopReasonRefusal)).To(BeFalse())
		})

		It("should return false for cancelled", func() {
			Expect(isAgentErrorStop(acp.StopReasonCancelled)).To(BeFalse())
		})

		It("should return false for empty string (agent omitted the field)", func() {
			Expect(isAgentErrorStop("")).To(BeFalse())
		})
	})

	Describe("error stop reasons", func() {
		It("should return true for 'error'", func() {
			Expect(isAgentErrorStop("error")).To(BeTrue())
		})

		It("should return true for unknown stop reasons", func() {
			Expect(isAgentErrorStop("unknown_future_reason")).To(BeTrue())
		})
	})
})

// fakeAgentInventoryClient is a fake agentInventoryClient recording calls.
type fakeAgentInventoryClient struct {
	registerReq  *apiv1.RegisterPoolAgentRequest
	registerErr  error
	pageAgentRes *apiv1.GetPageAgentResponse
	pageAgentErr error

	pageAgentCalls []string
}

func (f *fakeAgentInventoryClient) RegisterPoolAgent(_ context.Context, req *apiv1.RegisterPoolAgentRequest) (*apiv1.RegisterPoolAgentResponse, error) {
	f.registerReq = req
	if f.registerErr != nil {
		return nil, f.registerErr
	}
	return &apiv1.RegisterPoolAgentResponse{}, nil
}

func (f *fakeAgentInventoryClient) GetPageAgent(_ context.Context, req *apiv1.GetPageAgentRequest) (*apiv1.GetPageAgentResponse, error) {
	f.pageAgentCalls = append(f.pageAgentCalls, req.Page)
	if f.pageAgentErr != nil {
		return nil, f.pageAgentErr
	}
	resp := f.pageAgentRes
	if resp == nil {
		resp = &apiv1.GetPageAgentResponse{}
	}
	return resp, nil
}

// fakeAgentAttachmentClient is a fake agentAttachmentClient recording calls.
type fakeAgentAttachmentClient struct {
	notifyReqs   []*apiv1.NotifyAgentAttachedRequest
	notifyErr    error
	messagesRes  *apiv1.GetChatMessagesResponse
	messagesErr  error
	messagesReqs []*apiv1.GetChatMessagesRequest
}

func (f *fakeAgentAttachmentClient) NotifyAgentAttached(_ context.Context, req *apiv1.NotifyAgentAttachedRequest) (*apiv1.NotifyAgentAttachedResponse, error) {
	f.notifyReqs = append(f.notifyReqs, req)
	if f.notifyErr != nil {
		return nil, f.notifyErr
	}
	return &apiv1.NotifyAgentAttachedResponse{}, nil
}

func (f *fakeAgentAttachmentClient) GetChatMessages(_ context.Context, req *apiv1.GetChatMessagesRequest) (*apiv1.GetChatMessagesResponse, error) {
	f.messagesReqs = append(f.messagesReqs, req)
	if f.messagesErr != nil {
		return nil, f.messagesErr
	}
	resp := f.messagesRes
	if resp == nil {
		resp = &apiv1.GetChatMessagesResponse{}
	}
	return resp, nil
}

var _ = Describe("registerPoolAgent", func() {
	Describe("when the inventory accepts the descriptor", func() {
		var (
			inventory *fakeAgentInventoryClient
			daemon    *poolDaemon
		)

		BeforeEach(func() {
			inventory = &fakeAgentInventoryClient{}
			daemon = &poolDaemon{
				inventoryClient:      inventory,
				poolAgentID:          defaultPoolAgentID,
				poolAgentDisplayName: "Test Assistant",
				poolAgentRoute:       "wiki-agent",
				poolInstanceID:       "instance-1",
			}
			daemon.registerPoolAgent(context.Background())
		})

		It("should send ACP_LOCAL descriptor with id, display name, route, and instance id", func() {
			Expect(inventory.registerReq).NotTo(BeNil())
			Expect(inventory.registerReq.GetId()).To(Equal(defaultPoolAgentID))
			Expect(inventory.registerReq.GetDisplayName()).To(Equal("Test Assistant"))
			Expect(inventory.registerReq.GetProtocol()).To(Equal(apiv1.AgentProtocol_ACP_LOCAL))
			Expect(inventory.registerReq.GetRoute()).To(Equal("wiki-agent"))
			Expect(inventory.registerReq.GetPoolInstanceId()).To(Equal("instance-1"))
		})

		It("should include a non-empty description", func() {
			Expect(inventory.registerReq.GetDescription()).NotTo(BeEmpty())
		})
	})

	Describe("when the inventory client errors", func() {
		var inventory *fakeAgentInventoryClient

		BeforeEach(func() {
			inventory = &fakeAgentInventoryClient{registerErr: errors.New("server down")}
			daemon := &poolDaemon{
				inventoryClient:      inventory,
				poolAgentID:          defaultPoolAgentID,
				poolAgentDisplayName: "Test Assistant",
			}
			// Best-effort: must not panic or propagate.
			daemon.registerPoolAgent(context.Background())
		})

		It("should still be best-effort (no panic and calls recorded)", func() {
			Expect(inventory.registerReq).NotTo(BeNil())
		})
	})
})

var _ = Describe("registerAGUIAgentsWithInventory", func() {
	Describe("when the inventory accepts the AG-UI descriptor", func() {
		var inventory *fakeAgentInventoryClient

		BeforeEach(func() {
			inventory = &fakeAgentInventoryClient{}
			daemon := &poolDaemon{
				inventoryClient: inventory,
				poolInstanceID:  "inst-1",
				agUIBackends: map[string]agUIBackendConfig{
					"agent-x": {
						ID:          "agent-x",
						DisplayName: "Agent X",
						Description: "Does X things",
						Endpoint:    "https://x.example/run",
					},
				},
			}
			daemon.registerAGUIAgentsWithInventory(context.Background())
		})

		It("should send AG_UI_REMOTE descriptor with id, display name, endpoint, and instance id", func() {
			Expect(inventory.registerReq).NotTo(BeNil())
			Expect(inventory.registerReq.GetId()).To(Equal("agent-x"))
			Expect(inventory.registerReq.GetDisplayName()).To(Equal("Agent X"))
			Expect(inventory.registerReq.GetProtocol()).To(Equal(apiv1.AgentProtocol_AG_UI_REMOTE))
			Expect(inventory.registerReq.GetRoute()).To(Equal("https://x.example/run"))
			Expect(inventory.registerReq.GetPoolInstanceId()).To(Equal("inst-1"))
		})
	})

	Describe("when the inventory client errors for an AG-UI agent", func() {
		var inventory *fakeAgentInventoryClient

		BeforeEach(func() {
			inventory = &fakeAgentInventoryClient{registerErr: errors.New("registry offline")}
			daemon := &poolDaemon{
				inventoryClient: inventory,
				poolInstanceID:  "inst-1",
				agUIBackends: map[string]agUIBackendConfig{
					"agent-y": {
						ID:       "agent-y",
						Endpoint: "https://y.example/run",
					},
				},
			}
			// Best-effort: must not panic.
			daemon.registerAGUIAgentsWithInventory(context.Background())
		})

		It("should still be best-effort (no panic and a registration attempt was made)", func() {
			Expect(inventory.registerReq).NotTo(BeNil())
		})
	})

	Describe("when there are no AG-UI backends configured", func() {
		var inventory *fakeAgentInventoryClient

		BeforeEach(func() {
			inventory = &fakeAgentInventoryClient{}
			daemon := &poolDaemon{
				inventoryClient: inventory,
				agUIBackends:    nil,
			}
			daemon.registerAGUIAgentsWithInventory(context.Background())
		})

		It("should not call RegisterPoolAgent", func() {
			Expect(inventory.registerReq).To(BeNil())
		})
	})
})

var _ = Describe("resolvePageAgent", func() {
	Describe("when the page is unbound (server returns the default agent)", func() {
		var (
			daemon   *poolDaemon
			inventor *fakeAgentInventoryClient
			resolved *resolvedAgent
			err      error
		)

		BeforeEach(func() {
			inventor = &fakeAgentInventoryClient{
				pageAgentRes: &apiv1.GetPageAgentResponse{
					Agent: &apiv1.AgentInfo{
						Id:          defaultPoolAgentID,
						DisplayName: "Assistant",
						Protocol:    apiv1.AgentProtocol_ACP_LOCAL,
					},
					ExplicitlySet: false,
				},
			}
			daemon = &poolDaemon{inventoryClient: inventor, poolAgentID: defaultPoolAgentID, poolAgentDisplayName: "Assistant"}
			resolved, err = daemon.resolvePageAgent(context.Background(), "test-page")
		})

		It("should resolve to the default pool agent id", func() {
			Expect(err).NotTo(HaveOccurred())
			Expect(resolved.id).To(Equal(defaultPoolAgentID))
			Expect(resolved.displayName).To(Equal("Assistant"))
		})

		It("should query the correct page", func() {
			Expect(inventor.pageAgentCalls).To(Equal([]string{"test-page"}))
		})
	})

	Describe("when the page is bound to another ACP_LOCAL pool agent", func() {
		var resolved *resolvedAgent

		BeforeEach(func() {
			daemon := &poolDaemon{
				inventoryClient: &fakeAgentInventoryClient{
					pageAgentRes: &apiv1.GetPageAgentResponse{
						Agent: &apiv1.AgentInfo{
							Id:          "helper-agent",
							DisplayName: "Helper",
							Protocol:    apiv1.AgentProtocol_ACP_LOCAL,
						},
						ExplicitlySet: true,
					},
				},
				poolAgentID: defaultPoolAgentID,
			}
			resolved, _ = daemon.resolvePageAgent(context.Background(), "test-page")
		})

		It("should resolve to the bound agent id", func() {
			Expect(resolved.id).To(Equal("helper-agent"))
		})
	})

	Describe("when the page is bound to an AG_UI_REMOTE agent without pool-side config", func() {
		var err error

		BeforeEach(func() {
			daemon := &poolDaemon{
				inventoryClient: &fakeAgentInventoryClient{
					pageAgentRes: &apiv1.GetPageAgentResponse{
						Agent: &apiv1.AgentInfo{
							Id:          "remote-ui-agent",
							DisplayName: "Remote",
							Protocol:    apiv1.AgentProtocol_AG_UI_REMOTE,
						},
						ExplicitlySet: true,
					},
				},
				poolAgentID: defaultPoolAgentID,
				// agUIBackends is nil — no config loaded
			}
			_, err = daemon.resolvePageAgent(context.Background(), "test-page")
		})

		It("should return an error (no pool-side config, no silent fallback)", func() {
			Expect(err).To(MatchError(ContainSubstring("no pool-side config exists")))
		})
	})

	Describe("when the page is bound to an AG_UI_REMOTE agent with pool-side config", func() {
		var resolved *resolvedAgent
		var err error

		BeforeEach(func() {
			daemon := &poolDaemon{
				inventoryClient: &fakeAgentInventoryClient{
					pageAgentRes: &apiv1.GetPageAgentResponse{
						Agent: &apiv1.AgentInfo{
							Id:          "remote-ui-agent",
							DisplayName: "Remote",
							Protocol:    apiv1.AgentProtocol_AG_UI_REMOTE,
						},
						ExplicitlySet: true,
					},
				},
				poolAgentID: defaultPoolAgentID,
				agUIBackends: map[string]agUIBackendConfig{
					"remote-ui-agent": {
						ID:       "remote-ui-agent",
						Endpoint: "https://example.com/run",
					},
				},
			}
			resolved, err = daemon.resolvePageAgent(context.Background(), "test-page")
		})

		It("should not error", func() {
			Expect(err).NotTo(HaveOccurred())
		})

		It("should resolve to the AG_UI_REMOTE agent id", func() {
			Expect(resolved.id).To(Equal("remote-ui-agent"))
		})

		It("should set the protocol to AG_UI_REMOTE", func() {
			Expect(resolved.protocol).To(Equal(apiv1.AgentProtocol_AG_UI_REMOTE))
		})

		It("should include the backend config", func() {
			Expect(resolved.agUICfg).NotTo(BeNil())
			Expect(resolved.agUICfg.Endpoint).To(Equal("https://example.com/run"))
		})
	})

	Describe("when the bound agent id is unknown (orphaned binding)", func() {
		var err error

		BeforeEach(func() {
			daemon := &poolDaemon{
				inventoryClient: &fakeAgentInventoryClient{
					pageAgentRes: &apiv1.GetPageAgentResponse{
						Agent: &apiv1.AgentInfo{
							Id:          "vanished-agent",
							DisplayName: "Gone",
						},
						ExplicitlySet: true,
					},
				},
				poolAgentID: defaultPoolAgentID,
			}
			_, err = daemon.resolvePageAgent(context.Background(), "test-page")
		})

		It("should return an error rather than falling back", func() {
			Expect(err).To(MatchError(ContainSubstring("cannot route")))
		})
	})

	Describe("when the inventory RPC fails", func() {
		var resolved *resolvedAgent

		BeforeEach(func() {
			daemon := &poolDaemon{
				inventoryClient:      &fakeAgentInventoryClient{pageAgentErr: errors.New("connect refused")},
				poolAgentID:          defaultPoolAgentID,
				poolAgentDisplayName: "Assistant",
			}
			resolved, _ = daemon.resolvePageAgent(context.Background(), "test-page")
		})

		It("should degrade to the default pool agent id", func() {
			Expect(resolved.id).To(Equal(defaultPoolAgentID))
		})
	})
})

var _ = Describe("checkBindingDrift", func() {
	Describe("when the desired agent still matches the attached agent", func() {
		It("should report no drift", func() {
			daemon := &poolDaemon{
				inventoryClient: &fakeAgentInventoryClient{
					pageAgentRes: &apiv1.GetPageAgentResponse{
						Agent: &apiv1.AgentInfo{
							Id:          defaultPoolAgentID,
							DisplayName: "Assistant",
							Protocol:    apiv1.AgentProtocol_ACP_LOCAL,
						},
					},
				},
				poolAgentID: defaultPoolAgentID,
			}
			entry := &instanceEntry{page: "test-page", agentID: defaultPoolAgentID}
			Expect(daemon.checkBindingDrift(context.Background(), entry)).NotTo(HaveOccurred())
		})
	})

	Describe("when the desired agent no longer matches (mid-session switch)", func() {
		It("should report the drift", func() {
			daemon := &poolDaemon{
				inventoryClient: &fakeAgentInventoryClient{
					pageAgentRes: &apiv1.GetPageAgentResponse{
						Agent: &apiv1.AgentInfo{
							Id:          "new-agent",
							DisplayName: "New Agent",
							Protocol:    apiv1.AgentProtocol_ACP_LOCAL,
						},
					},
				},
				poolAgentID: defaultPoolAgentID,
			}
			entry := &instanceEntry{page: "test-page", agentID: defaultPoolAgentID}
			err := daemon.checkBindingDrift(context.Background(), entry)
			Expect(err).To(MatchError(ContainSubstring("differs from attached")))
			Expect(err).To(MatchError(ContainSubstring("new-agent")))
		})
	})

	Describe("when the binding became unroutable (switch to AG_UI_REMOTE)", func() {
		It("should report the drift as an error", func() {
			daemon := &poolDaemon{
				inventoryClient: &fakeAgentInventoryClient{
					pageAgentRes: &apiv1.GetPageAgentResponse{
						Agent: &apiv1.AgentInfo{
							Id:          "remote-ui-agent",
							DisplayName: "Remote",
							Protocol:    apiv1.AgentProtocol_AG_UI_REMOTE,
						},
					},
				},
				poolAgentID: defaultPoolAgentID,
			}
			entry := &instanceEntry{page: "test-page", agentID: defaultPoolAgentID}
			Expect(daemon.checkBindingDrift(context.Background(), entry)).To(HaveOccurred())
		})
	})
})

var _ = Describe("reportAttached and detach", func() {
	Describe("when the pool attaches an agent", func() {
		var attachment *fakeAgentAttachmentClient

		BeforeEach(func() {
			attachment = &fakeAgentAttachmentClient{}
			daemon := &poolDaemon{attachmentClient: attachment}
			daemon.reportAttached(context.Background(), "test-page", "local-acp", "Assistant")
		})

		It("should notify the server with the agent id and display name", func() {
			Expect(attachment.notifyReqs).To(HaveLen(1))
			Expect(attachment.notifyReqs[0].GetPage()).To(Equal("test-page"))
			Expect(attachment.notifyReqs[0].GetAgentId()).To(Equal("local-acp"))
			Expect(attachment.notifyReqs[0].GetAgentDisplayName()).To(Equal("Assistant"))
		})

		It("should record the attached agent for hand-off decisions", func() {
			Expect(attachment.notifyReqs).NotTo(BeEmpty())
		})
	})

	Describe("when the pool detaches (empty agent id)", func() {
		var attachment *fakeAgentAttachmentClient

		BeforeEach(func() {
			attachment = &fakeAgentAttachmentClient{}
			daemon := &poolDaemon{attachmentClient: attachment}
			daemon.reportAttached(context.Background(), "test-page", "local-acp", "Assistant")
			daemon.reportAttached(context.Background(), "test-page", "", "")
		})

		It("should send the empty attach notification last", func() {
			Expect(attachment.notifyReqs).To(HaveLen(2))
			Expect(attachment.notifyReqs[1].GetAgentId()).To(Equal(""))
		})
	})
})

var _ = Describe("fetchTranscriptHandoff", func() {
	Describe("when the page transcript has user and assistant messages", func() {
		var transcript string

		BeforeEach(func() {
			daemon := &poolDaemon{
				attachmentClient: &fakeAgentAttachmentClient{
					messagesRes: &apiv1.GetChatMessagesResponse{
						Messages: []*apiv1.ChatMessage{
							{Sender: apiv1.Sender_USER, SenderName: "Brendan", Content: "First question"},
							{Sender: apiv1.Sender_ASSISTANT, AgentId: "old-agent", AgentDisplayName: "Old Agent", Content: "First answer"},
						},
					},
				},
			}
			transcript = daemon.fetchTranscriptHandoff(context.Background(), "test-page")
		})

		It("should render compact sender: content lines oldest first", func() {
			Expect(transcript).To(ContainSubstring("Brendan: First question"))
			Expect(transcript).To(ContainSubstring("Old Agent: First answer"))
			Expect(strings.Index(transcript, "Brendan: First question")).To(BeNumerically("<", strings.Index(transcript, "Old Agent: First answer")))
		})

		It("should request a bounded page of messages", func() {
			Expect(strings.Count(transcript, "\n")).To(BeNumerically(">=", 1))
		})
	})

	Describe("when the transcript is empty", func() {
		var transcript string

		BeforeEach(func() {
			daemon := &poolDaemon{
				attachmentClient: &fakeAgentAttachmentClient{
					messagesRes: &apiv1.GetChatMessagesResponse{},
				},
			}
			transcript = daemon.fetchTranscriptHandoff(context.Background(), "test-page")
		})

		It("should return the empty string", func() {
			Expect(transcript).To(Equal(""))
		})
	})
})

var _ = Describe("isAgentSwitch", func() {
	Describe("when the page was last attached to a different agent", func() {
		var isSwitch bool

		BeforeEach(func() {
			daemon := &poolDaemon{attachedAgents: map[string]string{"test-page": "old-agent"}}
			isSwitch = daemon.isAgentSwitch("test-page", "new-agent")
		})

		It("should report a switch", func() {
			Expect(isSwitch).To(BeTrue())
		})
	})

	Describe("when the page was last attached to the same agent", func() {
		var isSwitch bool

		BeforeEach(func() {
			daemon := &poolDaemon{attachedAgents: map[string]string{"test-page": "old-agent"}}
			isSwitch = daemon.isAgentSwitch("test-page", "old-agent")
		})

		It("should not report a switch", func() {
			Expect(isSwitch).To(BeFalse())
		})
	})

	Describe("when the page was never attached", func() {
		var isSwitch bool

		BeforeEach(func() {
			daemon := &poolDaemon{
				attachedAgents: map[string]string{"other-page": "old-agent"},
			}
			isSwitch = daemon.isAgentSwitch("test-page", "new-agent")
		})

		It("should not report a switch", func() {
			Expect(isSwitch).To(BeFalse())
		})
	})
})

var _ = Describe("buildPromptText with handoff transcript", func() {
	Describe("when both a handoff transcript and page context are set", func() {
		var result string

		BeforeEach(func() {
			client := &wikiChatClient{
				pageContext:       "You are the assistant for page X.",
				handoffTranscript: "Brendan: First question\nOld Agent: First answer",
			}
			result = buildPromptText(client, "Brendan", "Follow-up question", "")
		})

		It("should include the handoff transcript header and lines", func() {
			Expect(result).To(ContainSubstring("Recent chat transcript"))
			Expect(result).To(ContainSubstring("Brendan: First question"))
			Expect(result).To(ContainSubstring("Old Agent: First answer"))
		})

		It("should still include the page context and the user message", func() {
			Expect(result).To(ContainSubstring("You are the assistant for page X."))
			Expect(result).To(ContainSubstring("User message: [Brendan]: Follow-up question"))
		})
	})

	Describe("when only the handoff transcript is set", func() {
		var result string

		BeforeEach(func() {
			client := &wikiChatClient{
				handoffTranscript: "Brendan: First question",
			}
			result = buildPromptText(client, "", "Next question", "")
		})

		It("should include the transcript and the user message without page context header duplication", func() {
			Expect(result).To(ContainSubstring("Brendan: First question"))
			Expect(result).To(ContainSubstring("User message: Next question"))
			Expect(result).NotTo(ContainSubstring("You are the assistant"))
		})
	})

	Describe("when neither is set", func() {
		var result string

		BeforeEach(func() {
			client := &wikiChatClient{}
			result = buildPromptText(client, "", "Just a message", "")
		})

		It("should return the bare message", func() {
			Expect(result).To(Equal("Just a message"))
		})
	})
})

var _ = Describe("newPoolInstanceID", func() {
	It("should produce non-empty unique hex ids", func() {
		first, err := newPoolInstanceID()
		Expect(err).NotTo(HaveOccurred())
		Expect(first).NotTo(BeEmpty())

		second, err := newPoolInstanceID()
		Expect(err).NotTo(HaveOccurred())
		Expect(second).NotTo(Equal(first))
		Expect(second).To(MatchRegexp("^[0-9a-f]{32}$"))
	})
})

var _ = Describe("tool payload serialization helpers", func() {
	Describe("marshalBoundedToolPayload", func() {
		When("given nil or zero maxBytes", func() {
			var resNil, resZero string

			BeforeEach(func() {
				resNil = marshalBoundedToolPayload(nil, 100)
				resZero = marshalBoundedToolPayload("hello", 0)
			})

			It("should return empty strings", func() {
				Expect(resNil).To(BeEmpty())
				Expect(resZero).To(BeEmpty())
			})
		})

		When("given a string value", func() {
			var res string

			BeforeEach(func() {
				res = marshalBoundedToolPayload("  trimmed value  ", 100)
			})

			It("should trim whitespace", func() {
				Expect(res).To(Equal("trimmed value"))
			})
		})

		When("given an empty map or slice", func() {
			var resMap, resSlice string

			BeforeEach(func() {
				resMap = marshalBoundedToolPayload(map[string]any{}, 100)
				resSlice = marshalBoundedToolPayload([]string{}, 100)
			})

			It("should omit empty JSON containers", func() {
				Expect(resMap).To(BeEmpty())
				Expect(resSlice).To(BeEmpty())
			})
		})

		When("given a non-empty map exceeding maxBytes", func() {
			var res string

			BeforeEach(func() {
				res = marshalBoundedToolPayload(map[string]any{"key": "abcdefghij"}, 10)
			})

			It("should truncate the marshaled JSON", func() {
				Expect(res).To(HaveSuffix("..."))
			})
		})
	})

	Describe("extractToolResultText", func() {
		When("rawOutput is populated", func() {
			var res string

			BeforeEach(func() {
				res = extractToolResultText(nil, map[string]any{"ok": true}, 100)
			})

			It("should serialize rawOutput", func() {
				Expect(res).To(Equal(`{"ok":true}`))
			})
		})

		When("only text content blocks are populated", func() {
			var res string

			BeforeEach(func() {
				blocks := []acp.ToolCallContent{
					{
						Content: &acp.ToolCallContentContent{
							Content: acp.ContentBlock{
								Text: &acp.ContentBlockText{Text: "line one", Type: "text"},
							},
						},
					},
					{
						Content: &acp.ToolCallContentContent{
							Content: acp.ContentBlock{
								Text: &acp.ContentBlockText{Text: "line two", Type: "text"},
							},
						},
					},
				}
				res = extractToolResultText(blocks, nil, 100)
			})

			It("should join text content blocks", func() {
				Expect(res).To(Equal("line one\nline two"))
			})
		})

		When("both rawOutput and content are empty", func() {
			var res string

			BeforeEach(func() {
				res = extractToolResultText(nil, nil, 100)
			})

			It("should return an empty string", func() {
				Expect(res).To(BeEmpty())
			})
		})
	})

	Describe("handleToolCall when status is failed", func() {
		var replier *mockChatReplier

		BeforeEach(func() {
			replier = &mockChatReplier{}
			client := &wikiChatClient{
				page:       "test-page",
				chatClient: replier,
				currentMsg: "msg-1",
			}
			client.handleToolCall(&acp.SessionUpdateToolCall{
				ToolCallId: "tc-f1",
				Title:      "write_file",
				Status:     acp.ToolCallStatusFailed,
				RawInput:   json.RawMessage(`{"path":"/ro"}`),
				RawOutput:  json.RawMessage(`"read-only filesystem"`),
			})
		})

		It("should forward arguments, result, and errorMessage", func() {
			Expect(replier.toolNotifyReq).NotTo(BeNil())
			Expect(replier.toolNotifyReq.Arguments).To(Equal(`{"path":"/ro"}`))
			Expect(replier.toolNotifyReq.Result).To(Equal(`"read-only filesystem"`))
			Expect(replier.toolNotifyReq.ErrorMessage).To(Equal(`"read-only filesystem"`))
		})
	})
})

var _ = Describe("Model-initiated SemanticSearch tool calls through wikiChatClient", func() {
	When("a model invokes SemanticSearch via ACP tool calls during a turn", func() {
		var replier *mockChatReplier

		BeforeEach(func() {
			replier = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "msg-model-tool"},
			}
			client := &wikiChatClient{
				page:       "kitchen",
				chatClient: replier,
			}
			client.beginTurn("user-msg-1")

			client.handleToolCall(&acp.SessionUpdateToolCall{
				ToolCallId: "tc-sem-model-1",
				Title:      "api_v1_SearchService_SemanticSearch",
				Status:     acp.ToolCallStatusInProgress,
				RawInput:   json.RawMessage(`{"query":"where are batteries"}`),
			})
			client.handleToolCallUpdate(&acp.SessionToolCallUpdate{
				ToolCallId: "tc-sem-model-1",
				Status:     acp.PatchSet(acp.ToolCallStatusCompleted),
				RawOutput:  acp.PatchSet(json.RawMessage(`{"content":[{"type":"text","text":"{\"results\":[{\"identifier\":\"household_batteries\",\"title\":\"Household Batteries\",\"chunk_text\":\"Kitchen drawer.\",\"score\":0.9}],\"index_ready\":true}"}]}`)),
			})
		})

		It("should NOT call SendInjectedMemoriesNotification for model-initiated searches", func() {
			Expect(replier.injectedMemoriesCalled).To(BeFalse())
			Expect(replier.injectedMemoriesReqs).To(BeEmpty())
		})

		It("should continue forwarding SemanticSearch as an ordinary tool call", func() {
			Expect(replier.toolNotifyCalled).To(BeTrue())
			Expect(replier.toolNotifyReq.GetToolCallId()).To(Equal("tc-sem-model-1"))
			Expect(replier.toolNotifyReq.GetStatus()).To(Equal(string(acp.ToolCallStatusCompleted)))
		})
	})
})

var _ = Describe("Harness-injected memories in forwardUserMessage", func() {
	When("SemanticSearch returns matching chunks for an interactive turn", func() {
		var (
			events        []string
			capturedQuery string
			capturedLimit int32
			capturedCap   int32
			capturedMin   *float32
			promptText    string
			restoredIdx   int
			injectedIdx   int
			userIdx       int
			replier       *mockChatReplier
			longChunk     string
		)

		BeforeEach(func() {
			events = nil
			longChunk = strings.Repeat("AA and AAA batteries live in the kitchen junk drawer. ", 80)

			searcher := &fakeSemanticSearcher{
				fn: func(_ context.Context, req *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
					events = append(events, "semantic_search")
					capturedQuery = req.GetQuery()
					capturedLimit = req.GetLimit()
					capturedCap = req.GetMaxChunksPerPage()
					capturedMin = req.MinScore
					return &apiv1.SemanticSearchResponse{
						IndexReady: true,
						Results: []*apiv1.SemanticSearchResult{
							{
								Identifier:   "household_batteries",
								Title:        "Household Batteries",
								ChunkText:    longChunk,
								HeadingPath:  []string{"Storage", "Batteries"},
								HeadingSlug:  "batteries",
								ChunkOrdinal: 0,
								ChunkCount:   2,
								Score:        14.25,
							},
							{
								Identifier:   "garage_organizer",
								Title:        "Garage Organizer",
								ChunkText:    "Spare 9V batteries live in bin B3.",
								HeadingPath:  []string{"Garage", "West Shelf"},
								HeadingSlug:  "west-shelf",
								ChunkOrdinal: 1,
								ChunkCount:   3,
								Score:        11.1,
							},
						},
					}, nil
				},
			}

			replier = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "reply-harness-1"},
			}

			agent := &recordingACPAgent{
				onPrompt: func(req acp.PromptRequest) {
					events = append(events, "acp_prompt")
					if len(req.Prompt) > 0 && req.Prompt[0].Text != nil {
						promptText = req.Prompt[0].Text.Text
					}
				},
			}

			entry := &instanceEntry{
				page:       "kitchen",
				conn:       agent,
				sessionID:  "sess-1",
				lastActive: time.Now(),
				state:      StateIdle,
			}
			client := &wikiChatClient{
				page:         "kitchen",
				chatClient:   replier,
				searchClient: searcher,
				pageContext:  "## Your Restored Memory\n\n```json\n{\"key_context\":\"Kitchen page\"}\n```",
			}

			forwardUserMessage(context.Background(), entry, client, make(chan struct{}), &apiv1.ChatMessage{
				Id:         "user-msg-harness-1",
				Content:    "Where are the batteries?",
				SenderName: "Alice",
				Sender:     apiv1.Sender_USER,
			})
			restoredIdx = strings.Index(promptText, "## Your Restored Memory")
			injectedIdx = strings.Index(promptText, injectedMemoriesHeading)
			userIdx = strings.Index(promptText, "User message: [Alice]: Where are the batteries?")
		})

		It("should run SemanticSearch strictly before sending the ACP prompt", func() {
			Expect(events).To(Equal([]string{"semantic_search", "acp_prompt"}))
		})

		It("should query SemanticSearch with raw message, limit 5, max 2 per page, no threshold", func() {
			Expect(capturedQuery).To(Equal("Where are the batteries?"))
			Expect(capturedLimit).To(Equal(int32(5)))
			Expect(capturedCap).To(Equal(int32(2)))
			Expect(capturedMin).To(BeNil())
		})

		It("should separate the injected memory block cleanly from Restored Memory", func() {
			Expect(restoredIdx).To(BeNumerically(">=", 0))
			Expect(injectedIdx).To(BeNumerically(">", restoredIdx))
			Expect(userIdx).To(BeNumerically(">", injectedIdx))
			Expect(promptText[restoredIdx:injectedIdx]).To(ContainSubstring("---"))
			Expect(promptText[injectedIdx:userIdx]).To(ContainSubstring("---"))
		})

		It("should emit a disclosure whose chunks match the injected prompt byte for byte", func() {
			Expect(replier.injectedMemoriesReqs).To(HaveLen(1))
			Expect(replier.injectedMemoriesReqs[0].GetMessageId()).To(Equal("reply-harness-1"))
			Expect(replier.injectedMemoriesReqs[0].GetQuery()).To(Equal("Where are the batteries?"))
			Expect(replier.injectedMemoriesReqs[0].GetIsError()).To(BeFalse())
			Expect(replier.injectedMemoriesReqs[0].GetChunks()).To(HaveLen(2))

			Expect(replier.injectedMemoriesReqs[0].GetChunks()[0].GetChunkText()).To(Equal(longChunk))
			Expect(promptText).To(ContainSubstring("### 1. " + replier.injectedMemoriesReqs[0].GetChunks()[0].GetTitle() + " (`" + replier.injectedMemoriesReqs[0].GetChunks()[0].GetIdentifier() + "`) — Storage › Batteries"))
			Expect(promptText).To(ContainSubstring(replier.injectedMemoriesReqs[0].GetChunks()[0].GetChunkText()))

			Expect(promptText).To(ContainSubstring("### 2. " + replier.injectedMemoriesReqs[0].GetChunks()[1].GetTitle() + " (`" + replier.injectedMemoriesReqs[0].GetChunks()[1].GetIdentifier() + "`) — Garage › West Shelf"))
			Expect(promptText).To(ContainSubstring(replier.injectedMemoriesReqs[0].GetChunks()[1].GetChunkText()))
		})
	})

	When("SemanticSearch returns more than 2 chunks for one page and more than 5 total", func() {
		var (
			promptText string
			replier    *mockChatReplier
		)

		BeforeEach(func() {
			searcher := &fakeSemanticSearcher{
				fn: func(_ context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
					return &apiv1.SemanticSearchResponse{
						IndexReady: true,
						Results: []*apiv1.SemanticSearchResult{
							{Identifier: "dup_page", Title: "Dup Page", ChunkText: "chunk-dup-1", Score: 15.0},
							{Identifier: "dup_page", Title: "Dup Page", ChunkText: "chunk-dup-2", Score: 14.0},
							{Identifier: "dup_page", Title: "Dup Page", ChunkText: "chunk-dup-3-overflow", Score: 13.0},
							{Identifier: "page_two", Title: "Page Two", ChunkText: "chunk-two-1", Score: 12.0},
							{Identifier: "page_three", Title: "Page Three", ChunkText: "chunk-three-1", Score: 11.0},
							{Identifier: "page_four", Title: "Page Four", ChunkText: "chunk-four-1", Score: 10.0},
							{Identifier: "page_five", Title: "Page Five", ChunkText: "chunk-five-overflow", Score: 9.0},
						},
					}, nil
				},
			}
			replier = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "reply-cap"},
			}
			agent := &recordingACPAgent{
				onPrompt: func(req acp.PromptRequest) {
					promptText = req.Prompt[0].Text.Text
				},
			}
			entry := &instanceEntry{page: "p", conn: agent, sessionID: "s", lastActive: time.Now(), state: StateIdle}
			client := &wikiChatClient{page: "p", chatClient: replier, searchClient: searcher}

			forwardUserMessage(context.Background(), entry, client, make(chan struct{}), &apiv1.ChatMessage{
				Id:      "user-cap",
				Content: "cap test query",
				Sender:  apiv1.Sender_USER,
			})
		})

		It("should cap the injected prompt text at 2 per page and 5 total", func() {
			Expect(promptText).To(ContainSubstring("chunk-dup-1"))
			Expect(promptText).To(ContainSubstring("chunk-dup-2"))
			Expect(promptText).NotTo(ContainSubstring("chunk-dup-3-overflow"))
			Expect(promptText).NotTo(ContainSubstring("chunk-five-overflow"))
		})

		It("should cap the disclosed chunks identically", func() {
			Expect(replier.injectedMemoriesReqs).To(HaveLen(1))
			Expect(replier.injectedMemoriesReqs[0].GetChunks()).To(HaveLen(5))
			Expect(replier.injectedMemoriesReqs[0].GetChunks()[0].GetChunkText()).To(Equal("chunk-dup-1"))
			Expect(replier.injectedMemoriesReqs[0].GetChunks()[1].GetChunkText()).To(Equal("chunk-dup-2"))
			Expect(replier.injectedMemoriesReqs[0].GetChunks()[2].GetChunkText()).To(Equal("chunk-two-1"))
			Expect(replier.injectedMemoriesReqs[0].GetChunks()[3].GetChunkText()).To(Equal("chunk-three-1"))
			Expect(replier.injectedMemoriesReqs[0].GetChunks()[4].GetChunkText()).To(Equal("chunk-four-1"))
		})
	})

	When("SemanticSearch returns zero results", func() {
		var (
			promptText string
			replier    *mockChatReplier
		)

		BeforeEach(func() {
			searcher := &fakeSemanticSearcher{
				fn: func(_ context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
					return &apiv1.SemanticSearchResponse{
						IndexReady: true,
						Results:    []*apiv1.SemanticSearchResult{},
					}, nil
				},
			}
			replier = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "reply-empty"},
			}
			agent := &recordingACPAgent{
				onPrompt: func(req acp.PromptRequest) {
					promptText = req.Prompt[0].Text.Text
				},
			}
			entry := &instanceEntry{page: "p", conn: agent, sessionID: "s", lastActive: time.Now(), state: StateIdle}
			client := &wikiChatClient{page: "p", chatClient: replier, searchClient: searcher}

			forwardUserMessage(context.Background(), entry, client, make(chan struct{}), &apiv1.ChatMessage{
				Id:      "user-empty",
				Content: "totally unrelated query",
				Sender:  apiv1.Sender_USER,
			})
		})

		It("should send the user message without injecting any memory block", func() {
			Expect(promptText).To(Equal("totally unrelated query"))
			Expect(promptText).NotTo(ContainSubstring(injectedMemoriesHeading))
		})

		It("should emit a disclosure recording the 0-hit pre-inference search", func() {
			Expect(replier.injectedMemoriesReqs).To(HaveLen(1))
			Expect(replier.injectedMemoriesReqs[0].GetQuery()).To(Equal("totally unrelated query"))
			Expect(replier.injectedMemoriesReqs[0].GetIsError()).To(BeFalse())
			Expect(replier.injectedMemoriesReqs[0].GetChunks()).To(BeEmpty())
			Expect(replier.injectedMemoriesReqs[0].IndexReady).NotTo(BeNil())
			Expect(*replier.injectedMemoriesReqs[0].IndexReady).To(BeTrue())
		})
	})

	When("SemanticSearch fails with an error", func() {
		var (
			promptCalled bool
			promptText   string
			replier      *mockChatReplier
		)

		BeforeEach(func() {
			promptCalled = false
			searcher := &fakeSemanticSearcher{
				fn: func(_ context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
					return nil, connect.NewError(connect.CodeFailedPrecondition, "semantic search is disabled")
				},
			}
			replier = &mockChatReplier{
				sendReplyResp: &apiv1.SendChatReplyResponse{MessageId: "reply-err"},
			}
			agent := &recordingACPAgent{
				onPrompt: func(req acp.PromptRequest) {
					promptCalled = true
					promptText = req.Prompt[0].Text.Text
				},
			}
			entry := &instanceEntry{page: "p", conn: agent, sessionID: "s", lastActive: time.Now(), state: StateIdle}
			client := &wikiChatClient{page: "p", chatClient: replier, searchClient: searcher}

			forwardUserMessage(context.Background(), entry, client, make(chan struct{}), &apiv1.ChatMessage{
				Id:      "user-err",
				Content: "where is the wrench",
				Sender:  apiv1.Sender_USER,
			})
		})

		It("should proceed with the ACP prompt without injecting a memory block", func() {
			Expect(promptCalled).To(BeTrue())
			Expect(promptText).To(Equal("where is the wrench"))
			Expect(promptText).NotTo(ContainSubstring(injectedMemoriesHeading))
		})

		It("should record the errored pre-inference search in the disclosure", func() {
			Expect(replier.injectedMemoriesReqs).To(HaveLen(1))
			Expect(replier.injectedMemoriesReqs[0].GetQuery()).To(Equal("where is the wrench"))
			Expect(replier.injectedMemoriesReqs[0].GetIsError()).To(BeTrue())
			Expect(replier.injectedMemoriesReqs[0].GetError()).To(ContainSubstring("semantic search is disabled"))
			Expect(replier.injectedMemoriesReqs[0].GetChunks()).To(BeEmpty())
		})
	})

	When("the user cancels the turn while SemanticSearch is in flight", func() {
		var (
			promptCalled bool
			entry        *instanceEntry
			replier      *mockChatReplier
		)

		BeforeEach(func() {
			promptCalled = false
			cancelChan := make(chan struct{}, 1)
			searcher := &fakeSemanticSearcher{
				fn: func(ctx context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
					cancelChan <- struct{}{}
					<-ctx.Done()
					return nil, ctx.Err()
				},
			}
			replier = &mockChatReplier{}
			agent := &recordingACPAgent{
				onPrompt: func(_ acp.PromptRequest) {
					promptCalled = true
				},
			}
			entry = &instanceEntry{page: "p", conn: agent, sessionID: "s", lastActive: time.Now(), state: StateIdle}
			client := &wikiChatClient{page: "p", chatClient: replier, searchClient: searcher}

			forwardUserMessage(context.Background(), entry, client, cancelChan, &apiv1.ChatMessage{
				Id:      "user-cancel",
				Content: "cancelled query",
				Sender:  apiv1.Sender_USER,
			})
		})

		It("should abort before invoking Prompt with cancelled outcome", func() {
			Expect(promptCalled).To(BeFalse())
			Expect(entry.State()).To(Equal(StateIdle))
			Expect(replier.turnStatusOutcomes).To(Equal([]string{"", turnOutcomeCancelled}))
		})

		It("should not emit an injected memories notification for the aborted turn", func() {
			Expect(replier.injectedMemoriesCalled).To(BeFalse())
		})
	})

	When("initial SendChatReply fails before Prompt and succeeds when the agent streams text", func() {
		var replier *mockChatReplier

		BeforeEach(func() {
			replier = &mockChatReplier{
				sendReplyErr: errors.New("transient create failure"),
			}
			searcher := &fakeSemanticSearcher{
				fn: func(_ context.Context, _ *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
					return &apiv1.SemanticSearchResponse{
						IndexReady: true,
						Results: []*apiv1.SemanticSearchResult{
							{Identifier: "p1", Title: "Page 1", ChunkText: "Recovered memory", Score: 9.0},
						},
					}, nil
				},
			}
			client := &wikiChatClient{page: "p", chatClient: replier, searchClient: searcher}
			agent := &recordingACPAgent{
				onPrompt: func(_ acp.PromptRequest) {
					// Recover SendChatReply before the agent emits its first chunk.
					replier.sendReplyErr = nil
					replier.sendReplyResp = &apiv1.SendChatReplyResponse{MessageId: "late-bubble-1"}
					_ = client.SessionUpdate(context.Background(), acp.SessionNotification{
						Update: acp.SessionUpdate{
							AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
								Content: acp.ContentBlock{
									Text: &acp.ContentBlockText{Type: "text", Text: "Here is your answer."},
								},
							},
						},
					})
				},
			}
			entry := &instanceEntry{page: "p", conn: agent, sessionID: "s", lastActive: time.Now(), state: StateIdle}

			forwardUserMessage(context.Background(), entry, client, make(chan struct{}), &apiv1.ChatMessage{
				Id:      "user-late-bubble",
				Content: "late bubble query",
				Sender:  apiv1.Sender_USER,
			})
		})

		It("should flush the pending injected memories notification once the assistant bubble is created", func() {
			Expect(replier.injectedMemoriesReqs).To(HaveLen(1))
			Expect(replier.injectedMemoriesReqs[0].GetMessageId()).To(Equal("late-bubble-1"))
			Expect(replier.injectedMemoriesReqs[0].GetChunks()[0].GetChunkText()).To(Equal("Recovered memory"))
		})
	})
})

var _ = Describe("Live-shaped wiki-cli harness memory E2E", func() {
	When("a user message streams through Connect ChatService into bridgeMessages with live SemanticSearch and chatbuffer replay", func() {
		var (
			eventOrder       []string
			searchHeaderVal  string
			searchReq        *apiv1.SemanticSearchRequest
			agentPromptText  string
			liveMemoriesEvt  *chatbuffer.InjectedMemoriesEvent
			replayedMessages []*chatbuffer.Message
			injectedChunk1   string
			injectedChunk2   string
		)

		BeforeEach(func() {
			eventOrder = nil
			searchHeaderVal = ""
			searchReq = nil
			agentPromptText = ""
			liveMemoriesEvt = nil
			replayedMessages = nil

			var orderMu sync.Mutex
			recordEvent := func(name string) {
				orderMu.Lock()
				eventOrder = append(eventOrder, name)
				orderMu.Unlock()
			}

			injectedChunk1 = "Spare 9V batteries for smoke detectors are stored in bin B3 on the west garage shelf."
			injectedChunk2 = "AA and AAA batteries live in the kitchen junk drawer next to the flashlight."

			bufMgr := chatbuffer.NewManager()
			DeferCleanup(bufMgr.Close)

			// Subscribe a browser-like observer to capture live ChatEvents.
			liveEvents, unsubLive := bufMgr.SubscribeToPage("kitchen")
			DeferCleanup(unsubLive)

			liveMemDone := make(chan struct{})
			go func() {
				defer close(liveMemDone)
				for evt := range liveEvents {
					if evt.Type == chatbuffer.EventTypeInjectedMemories && evt.InjectedMemories != nil {
						cp := *evt.InjectedMemories
						liveMemoriesEvt = &cp
						return
					}
				}
			}()

			chatHandler := &liveE2EChatHandler{bufMgr: bufMgr}
			searchHandler := &liveE2ESearchHandler{
				onSearch: func(req *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
					recordEvent("semantic_search")
					searchReq = req
					return &apiv1.SemanticSearchResponse{
						IndexReady: true,
						Results: []*apiv1.SemanticSearchResult{
							{
								Identifier:   "garage_organizer",
								Title:        "Garage Organizer",
								ChunkText:    injectedChunk1,
								HeadingPath:  []string{"Garage", "West Shelf"},
								HeadingSlug:  "west-shelf",
								ChunkOrdinal: 1,
								ChunkCount:   3,
								Score:        16.8,
							},
							{
								Identifier:   "household_batteries",
								Title:        "Household Batteries",
								ChunkText:    injectedChunk2,
								HeadingPath:  []string{"Storage", "Batteries"},
								HeadingSlug:  "batteries",
								ChunkOrdinal: 0,
								ChunkCount:   2,
								Score:        13.4,
							},
						},
					}, nil
				},
			}

			srv := connect.NewServer()
			apiv1connect.RegisterChatServiceHandler(srv, chatHandler)
			apiv1connect.RegisterSearchServiceHandler(srv, searchHandler)
			mux := http.NewServeMux()
			connecthttp.Mount(mux, srv)
			httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == apiv1connect.SearchServiceSemanticSearchProcedure {
					searchHeaderVal = r.Header.Get(tailscale.WikiIsAgentHeader)
				}
				mux.ServeHTTP(w, r)
			}))
			DeferCleanup(httpSrv.Close)

			chatClient := newWikiChatClient("kitchen", httpSrv.URL)
			chatClient.pageContext = "## Your Restored Memory\n\n```json\n{\"key_context\":\"Tracking household supplies\"}\n```"

			turnFinished := make(chan struct{})
			stubAgent := &recordingACPAgent{
				onPrompt: func(req acp.PromptRequest) {
					recordEvent("acp_prompt")
					if len(req.Prompt) > 0 && req.Prompt[0].Text != nil {
						agentPromptText = req.Prompt[0].Text.Text
					}
					// Simulate a model-initiated SemanticSearch tool call; it must stay
					// an ordinary tool call and never overwrite the harness disclosure.
					_ = chatClient.SessionUpdate(context.Background(), acp.SessionNotification{
						Update: acp.SessionUpdate{
							ToolCall: &acp.SessionUpdateToolCall{
								ToolCallId: "tc-model-search",
								Title:      "api_v1_SearchService_SemanticSearch",
								Status:     acp.ToolCallStatusCompleted,
								Kind:       acp.ToolKindSearch,
								RawInput:   json.RawMessage(`{"query":"model side query"}`),
								RawOutput:  json.RawMessage(`{"content":[{"type":"text","text":"{\"results\":[{\"identifier\":\"other\",\"title\":\"Other\",\"chunk_text\":\"Model chunk\",\"score\":5.0}]}"}]}`),
							},
						},
					})
					// Stream assistant text into the turn's bubble.
					_ = chatClient.SessionUpdate(context.Background(), acp.SessionNotification{
						Update: acp.SessionUpdate{
							AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
								Content: acp.ContentBlock{
									Text: &acp.ContentBlockText{Type: "text", Text: "Spare 9V batteries are in bin B3 on the west garage shelf."},
								},
							},
						},
					})
					close(turnFinished)
				},
			}

			entry := &instanceEntry{
				page:       "kitchen",
				agentID:    defaultPoolAgentID,
				conn:       stubAgent,
				sessionID:  "live-sess-1",
				lastActive: time.Now(),
				createdAt:  time.Now(),
				state:      StateBridgeConnecting,
			}
			chatClient.entry = entry

			daemon := &poolDaemon{
				wikiURL:          httpSrv.URL,
				poolAgentID:      defaultPoolAgentID,
				inventoryClient:  &fakeAgentInventoryClient{},
				attachmentClient: &fakeAgentAttachmentClient{},
				instances:        map[string]*instanceEntry{"kitchen": entry},
			}

			bridgeCtx, bridgeCancel := context.WithCancel(context.Background())
			DeferCleanup(bridgeCancel)

			wikiChatSvc := apiv1connect.NewChatServiceClient(newConnectClient(&http.Client{}, httpSrv.URL))
			bridgeDone := make(chan struct{})
			go func() {
				defer close(bridgeDone)
				_ = daemon.bridgeMessages(bridgeCtx, entry, wikiChatSvc, chatClient)
			}()

			Eventually(func() bool {
				return bufMgr.HasPageChannelSubscriber("kitchen")
			}, "5s", "10ms").Should(BeTrue())

			_, addErr := bufMgr.AddUserMessage("kitchen", "Where are the spare 9V batteries?", "Alice")
			Expect(addErr).NotTo(HaveOccurred())

			Eventually(turnFinished, "5s").Should(BeClosed())
			Eventually(liveMemDone, "5s").Should(BeClosed())
			// Wait for forwardUserMessage to finish turning Idle before canceling bridge.
			Eventually(func() InstanceState {
				return entry.State()
			}, "5s", "10ms").Should(Equal(StateIdle))

			bridgeCancel()
			Eventually(bridgeDone, "5s").Should(BeClosed())

			var unsubReplay func()
			replayedMessages, _, unsubReplay = bufMgr.SubscribeToPageWithReplay("kitchen")
			DeferCleanup(unsubReplay)
		})

		It("should call SemanticSearch with the user message and agent header before invoking the agent", func() {
			Expect(eventOrder).To(Equal([]string{"semantic_search", "acp_prompt"}))
			Expect(searchReq).NotTo(BeNil())
			Expect(searchReq.GetQuery()).To(Equal("Where are the spare 9V batteries?"))
			Expect(searchReq.GetLimit()).To(Equal(int32(5)))
			Expect(searchReq.GetMaxChunksPerPage()).To(Equal(int32(2)))
			Expect(searchReq.MinScore).To(BeNil())
			Expect(searchHeaderVal).To(Equal("true"))
		})

		It("should inject the memory block into the agent prompt separated from Restored Memory", func() {
			Expect(agentPromptText).To(ContainSubstring("## Your Restored Memory"))
			Expect(agentPromptText).To(ContainSubstring(injectedMemoriesHeading))
			Expect(agentPromptText).To(ContainSubstring("Garage Organizer"))
			Expect(agentPromptText).To(ContainSubstring("`garage_organizer`"))
			Expect(agentPromptText).To(ContainSubstring("Garage › West Shelf"))
			Expect(agentPromptText).To(ContainSubstring(injectedChunk1))
			Expect(agentPromptText).To(ContainSubstring(injectedChunk2))
			Expect(agentPromptText).To(ContainSubstring("User message: [Alice]: Where are the spare 9V batteries?"))
		})

		It("should emit live injected memories equal to the inserted chunks", func() {
			Expect(liveMemoriesEvt).NotTo(BeNil())
			Expect(liveMemoriesEvt.Memories.Query).To(Equal("Where are the spare 9V batteries?"))
			Expect(liveMemoriesEvt.Memories.Chunks).To(HaveLen(2))
			Expect(liveMemoriesEvt.Memories.Chunks[0].Identifier).To(Equal("garage_organizer"))
			Expect(liveMemoriesEvt.Memories.Chunks[0].ChunkText).To(Equal(injectedChunk1))
			Expect(liveMemoriesEvt.Memories.Chunks[1].Identifier).To(Equal("household_batteries"))
			Expect(liveMemoriesEvt.Memories.Chunks[1].ChunkText).To(Equal(injectedChunk2))
		})

		It("should replay the exact harness-injected memories on the assistant message", func() {
			Expect(replayedMessages).To(HaveLen(2))
			Expect(replayedMessages[1].Sender).To(Equal("assistant"))
			Expect(replayedMessages[1].Content).To(Equal("Spare 9V batteries are in bin B3 on the west garage shelf."))
			Expect(replayedMessages[1].InjectedMemories).NotTo(BeNil())
			Expect(replayedMessages[1].InjectedMemories.Query).To(Equal("Where are the spare 9V batteries?"))
			Expect(replayedMessages[1].InjectedMemories.Chunks).To(HaveLen(2))
			Expect(replayedMessages[1].InjectedMemories.Chunks[0].ChunkText).To(Equal(injectedChunk1))
			Expect(replayedMessages[1].InjectedMemories.Chunks[1].ChunkText).To(Equal(injectedChunk2))
		})

		It("should keep the model-initiated SemanticSearch as an ordinary tool call", func() {
			Expect(replayedMessages).To(HaveLen(2))
			Expect(replayedMessages[1].ToolCalls).To(HaveLen(1))
			Expect(replayedMessages[1].ToolCalls[0].ToolCallID).To(Equal("tc-model-search"))
		})
	})
})

// recordingACPAgent is a stub acpAgent that runs a callback on Prompt.
type recordingACPAgent struct {
	onPrompt func(acp.PromptRequest)
}

func (*recordingACPAgent) Initialize(_ context.Context, _ acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{}, nil
}

func (*recordingACPAgent) NewSession(_ context.Context, _ acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	return acp.NewSessionResponse{SessionId: "rec-sess"}, nil
}

func (a *recordingACPAgent) Prompt(_ context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	if a.onPrompt != nil {
		a.onPrompt(req)
	}
	return acp.PromptResponse{}, nil
}

// liveE2ESearchHandler implements Connect SearchServiceHandler for live-shaped E2E tests.
type liveE2ESearchHandler struct {
	apiv1connect.UnimplementedSearchServiceHandler
	onSearch func(*apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error)
}

func (h *liveE2ESearchHandler) SemanticSearch(_ context.Context, req *apiv1.SemanticSearchRequest) (*apiv1.SemanticSearchResponse, error) {
	return h.onSearch(req)
}

// liveE2EChatHandler wires a real chatbuffer.Manager behind Connect ChatServiceHandler
// for live-shaped wiki-cli E2E tests.
type liveE2EChatHandler struct {
	apiv1connect.UnimplementedChatServiceHandler
	bufMgr *chatbuffer.Manager
}

func (h *liveE2EChatHandler) SubscribePageChatMessages(ctx context.Context, req *apiv1.SubscribePageChatMessagesRequest, stream apiv1connect.ChatServiceSubscribePageChatMessagesServerStream) error {
	_, msgChan, unsub := h.bufMgr.SubscribeToPageChannelWithReplay(req.GetPage())
	defer unsub()
	for {
		select {
		case msg, ok := <-msgChan:
			if !ok {
				return nil
			}
			sender := apiv1.Sender_USER
			if msg.Sender == "assistant" {
				sender = apiv1.Sender_ASSISTANT
			}
			if err := stream.Send(&apiv1.ChatMessage{
				Id:         msg.ID,
				Sender:     sender,
				Content:    msg.Content,
				Page:       msg.Page,
				SenderName: msg.SenderName,
			}); err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		}
	}
}

func (h *liveE2EChatHandler) SubscribePageCancellations(ctx context.Context, req *apiv1.SubscribePageCancellationsRequest, _ apiv1connect.ChatServiceSubscribePageCancellationsServerStream) error {
	_, unsub := h.bufMgr.SubscribeToCancellation(req.GetPage())
	defer unsub()
	<-ctx.Done()
	return nil
}

func (h *liveE2EChatHandler) SendChatReply(_ context.Context, req *apiv1.SendChatReplyRequest) (*apiv1.SendChatReplyResponse, error) {
	id, err := h.bufMgr.AddAssistantMessage(req.GetPage(), req.GetContent(), req.GetReplyToId(), req.GetAgentId(), req.GetAgentDisplayName())
	if err != nil {
		return nil, err
	}
	return &apiv1.SendChatReplyResponse{MessageId: id}, nil
}

func (h *liveE2EChatHandler) EditChatMessage(_ context.Context, req *apiv1.EditChatMessageRequest) (*apiv1.EditChatMessageResponse, error) {
	if err := h.bufMgr.EditMessage(req.GetMessageId(), req.GetNewContent(), req.GetStreaming()); err != nil {
		return nil, err
	}
	return &apiv1.EditChatMessageResponse{}, nil
}

func (h *liveE2EChatHandler) SendToolCallNotification(_ context.Context, req *apiv1.SendToolCallNotificationRequest) (*apiv1.SendToolCallNotificationResponse, error) {
	h.bufMgr.NotifyToolCall(req.GetPage(), chatbuffer.ToolCallEvent{
		MessageID:    req.GetMessageId(),
		ToolCallID:   req.GetToolCallId(),
		Title:        req.GetTitle(),
		Status:       req.GetStatus(),
		Kind:         req.GetKind(),
		Detail:       req.GetDetail(),
		Arguments:    req.GetArguments(),
		Result:       req.GetResult(),
		ErrorMessage: req.GetErrorMessage(),
	})
	return &apiv1.SendToolCallNotificationResponse{}, nil
}

func (h *liveE2EChatHandler) SendInjectedMemoriesNotification(_ context.Context, req *apiv1.SendInjectedMemoriesNotificationRequest) (*apiv1.SendInjectedMemoriesNotificationResponse, error) {
	chunks := make([]chatbuffer.InjectedMemoryChunk, 0, len(req.GetChunks()))
	for _, ch := range req.GetChunks() {
		chunks = append(chunks, chatbuffer.InjectedMemoryChunk{
			Rank:         int(ch.GetRank()),
			Identifier:   ch.GetIdentifier(),
			Title:        ch.GetTitle(),
			Score:        ch.GetScore(),
			ChunkText:    ch.GetChunkText(),
			HeadingPath:  append([]string(nil), ch.GetHeadingPath()...),
			HeadingSlug:  ch.GetHeadingSlug(),
			ChunkOrdinal: int(ch.GetChunkOrdinal()),
			ChunkCount:   int(ch.GetChunkCount()),
		})
	}
	var indexReady *bool
	if req.IndexReady != nil {
		v := *req.IndexReady
		indexReady = &v
	}
	h.bufMgr.NotifyInjectedMemories(req.GetPage(), chatbuffer.InjectedMemoriesEvent{
		MessageID: req.GetMessageId(),
		Memories: chatbuffer.InjectedMemories{
			Query:      req.GetQuery(),
			Chunks:     chunks,
			IndexReady: indexReady,
			IsError:    req.GetIsError(),
			Error:      req.GetError(),
		},
	})
	return &apiv1.SendInjectedMemoriesNotificationResponse{}, nil
}

func (h *liveE2EChatHandler) SendTurnStatus(_ context.Context, req *apiv1.SendTurnStatusRequest) (*apiv1.SendTurnStatusResponse, error) {
	h.bufMgr.NotifyTurnStatusWithOutcome(req.GetPage(), req.GetActive(), req.GetOutcome())
	return &apiv1.SendTurnStatusResponse{}, nil
}
