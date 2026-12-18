package agui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/pkg/agui"
	"github.com/brendanjerwin/simple_wiki/server"
)

// scheduledTurnPreamble is prepended to every scheduled-agent prompt so the
// agent knows it is executing a one-shot headless task rather than an
// interactive wiki chat and records a concise summary for page chat users.
const scheduledTurnPreamble = `You are a scheduled background agent acting on wiki page %q. This is NOT an interactive chat. ` +
	`Complete the scheduled task below using wiki MCP tools as needed, then stop. Do NOT ask clarifying questions. ` +
	`Before finishing, call api_v1_AgentMetadataService_AppendBackgroundActivitySummary with a concise one-sentence ` +
	`summary of what you did — this is the only way a user chatting on this page later will know what happened.

## Scheduled task

%s`

// ScheduledTurnRunner executes headless cron-driven agent turns directly over
// AG-UI 1.0 HTTP+SSE (POST /run), resolving each page's bound (or default)
// agent from the server's AgentRegistry. Works identically for the local
// `wiki-cli acp-adapter` and remote AG-UI hosts.
type ScheduledTurnRunner struct {
	resolver AgentEndpointResolver
	binder   PageAgentBinder
	outbound OutboundRunner
}

// NewScheduledTurnRunner constructs a ScheduledTurnRunner backed by the shared
// AgentRegistry, page binder, and AG-UI outbound client.
func NewScheduledTurnRunner(resolver AgentEndpointResolver, binder PageAgentBinder, outbound OutboundRunner) *ScheduledTurnRunner {
	if outbound == nil {
		outbound = NewOutboundClient(nil)
	}
	return &ScheduledTurnRunner{
		resolver: resolver,
		binder:   binder,
		outbound: outbound,
	}
}

// RunScheduledTurn implements server.ScheduledTurnRunner.
func (r *ScheduledTurnRunner) RunScheduledTurn(ctx context.Context, req server.ScheduledTurnInvocation) (*server.ScheduledTurnOutcome, error) {
	target, ok := r.resolveAgent(req.Page)
	if !ok {
		return nil, server.ErrNoScheduledTurnAgent
	}

	startedAt := time.Now()
	threadID := fmt.Sprintf("scheduled-%s-%s", req.Page, req.ScheduleID)
	runID := req.RequestID
	if runID == "" {
		runID = threadID
	}

	forwardedProps := map[string]any{
		"headless":  true,
		"ephemeral": true,
	}
	if len(req.AllowedTools) > 0 {
		forwardedProps["allowedTools"] = append([]string(nil), req.AllowedTools...)
	}

	promptText := fmt.Sprintf(scheduledTurnPreamble, req.Page, req.Prompt)
	input := agui.RunAgentInput{
		ThreadID: threadID,
		RunID:    runID,
		Messages: []agui.Message{{
			ID:      runID,
			Role:    agui.RoleUser,
			Content: promptText,
		}},
		ForwardedProps: forwardedProps,
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	state := newScheduledStreamState(req.MaxTurns, cancelRun)
	outcome, err := r.outbound.Run(runCtx, target.endpoint, target.bearerToken, input, state.onEvent)
	elapsed := time.Since(startedAt)
	summary := state.snapshot()

	slog.Info("agui scheduled turn: finished",
		"page", req.Page,
		"schedule_id", req.ScheduleID,
		"agent_id", target.agentID,
		"thread_id", threadID,
		"duration_seconds", int32(elapsed/time.Second),
		"chunk_count", summary.chunkCount,
		"message_count", summary.messageCount,
		"tool_count", summary.toolCount,
		"hit_max_turns", summary.hitMaxTurns,
	)

	return classifyScheduledTurnOutcome(ctx, req.MaxTurns, elapsed, summary, outcome, err)
}

func classifyScheduledTurnOutcome(
	ctx context.Context,
	maxTurns int32,
	elapsed time.Duration,
	summary scheduledStreamSummary,
	outcome *RunOutcome,
	err error,
) (*server.ScheduledTurnOutcome, error) {
	durationSeconds := int32(elapsed / time.Second)
	if summary.hitMaxTurns {
		return &server.ScheduledTurnOutcome{
			TerminalStatus: apiv1.ScheduleStatus_SCHEDULE_STATUS_MAX_TURNS,
			ErrorMessage: fmt.Sprintf(
				"max_turns (%d) reached after %s (messages=%d, tools=%d, chunks=%d)",
				maxTurns, elapsed.Round(time.Second), summary.messageCount, summary.toolCount, summary.chunkCount,
			),
			DurationSeconds: durationSeconds,
			FinalText:       summary.finalText,
		}, nil
	}

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if err != nil {
		var runErr *RunError
		if errors.As(err, &runErr) {
			return &server.ScheduledTurnOutcome{
				TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR,
				ErrorMessage:    runErr.Error(),
				DurationSeconds: durationSeconds,
				FinalText:       summary.finalText,
			}, nil
		}
		if summary.chunkCount == 0 && summary.messageCount == 0 && summary.toolCount == 0 && isTransientScheduledAgentError(err) {
			return nil, fmt.Errorf("%w: %w", server.ErrNoScheduledTurnAgent, err)
		}
		return &server.ScheduledTurnOutcome{
			TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR,
			ErrorMessage:    err.Error(),
			DurationSeconds: durationSeconds,
			FinalText:       summary.finalText,
		}, nil
	}

	if outcome != nil && outcome.Status == agui.RunStatusInterrupt {
		reason := "agent requested interactive approval during headless scheduled turn"
		if len(outcome.Interrupts) > 0 && outcome.Interrupts[0].Reason != "" {
			reason = fmt.Sprintf("headless scheduled turn interrupted for approval: %s", outcome.Interrupts[0].Reason)
		}
		return &server.ScheduledTurnOutcome{
			TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_ERROR,
			ErrorMessage:    reason,
			DurationSeconds: durationSeconds,
			FinalText:       summary.finalText,
		}, nil
	}

	return &server.ScheduledTurnOutcome{
		TerminalStatus:  apiv1.ScheduleStatus_SCHEDULE_STATUS_OK,
		DurationSeconds: durationSeconds,
		FinalText:       summary.finalText,
	}, nil
}

func (r *ScheduledTurnRunner) resolveAgent(page string) (resolvedRoomAgent, bool) {
	if r.resolver == nil {
		return resolvedRoomAgent{}, false
	}
	var agentID string
	if r.binder != nil {
		agentID = strings.TrimSpace(r.binder.BoundAgentID(page))
	}
	if agentID == "" {
		agentID = r.resolver.DefaultAgentID()
	}
	endpoint, displayName, bearerToken, ok := r.resolver.ResolveDirectAGUIEndpoint(agentID)
	if !ok {
		return resolvedRoomAgent{}, false
	}
	return resolvedRoomAgent{
		agentID:     agentID,
		endpoint:    endpoint,
		displayName: displayName,
		bearerToken: bearerToken,
	}, true
}

func isTransientScheduledAgentError(err error) bool {
	if errors.Is(err, ErrConnectTimeout) {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	var httpErr *HTTPStatusError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode >= http.StatusInternalServerError || httpErr.StatusCode == http.StatusTooManyRequests
	}
	return true
}

type scheduledStreamState struct {
	mu           sync.Mutex
	maxTurns     int32
	cancelRun    context.CancelFunc
	textBuf      strings.Builder
	chunkCount   int32
	messageCount int32
	toolCount    int32
	turnCount    int32
	hitMaxTurns  bool
}

func newScheduledStreamState(maxTurns int32, cancelRun context.CancelFunc) *scheduledStreamState {
	return &scheduledStreamState{
		maxTurns:  maxTurns,
		cancelRun: cancelRun,
	}
}

func (s *scheduledStreamState) onEvent(evt agui.RawEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch evt.Type {
	case agui.EventTypeTextMessageStart:
		s.messageCount++
		s.countTurnLocked()
	case agui.EventTypeTextMessageContent, agui.EventTypeTextMessageChunk:
		s.chunkCount++
		if delta := evt.StringField(fieldDelta); delta != "" {
			s.textBuf.WriteString(delta)
		}
	case agui.EventTypeToolCallStart:
		s.toolCount++
		// Count tool calls as turns when the model emits tool calls before or
		// without text messages so tool-only loops still respect max_turns.
		if s.messageCount == 0 {
			s.countTurnLocked()
		}
	default:
	}
	return nil
}

func (s *scheduledStreamState) countTurnLocked() {
	s.turnCount++
	if s.maxTurns > 0 && s.turnCount >= s.maxTurns && !s.hitMaxTurns {
		s.hitMaxTurns = true
		if s.cancelRun != nil {
			s.cancelRun()
		}
	}
}

type scheduledStreamSummary struct {
	finalText    string
	chunkCount   int32
	messageCount int32
	toolCount    int32
	hitMaxTurns  bool
}

func (s *scheduledStreamState) snapshot() scheduledStreamSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return scheduledStreamSummary{
		finalText:    strings.TrimSpace(s.textBuf.String()),
		chunkCount:   s.chunkCount,
		messageCount: s.messageCount,
		toolCount:    s.toolCount,
		hitMaxTurns:  s.hitMaxTurns,
	}
}
