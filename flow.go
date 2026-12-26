package laraowl

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/laraowl/laraowl-go/internal/telemetry"
)

// FlowEvent identifies one durable business transition. Persist all fields in
// your application's outbox and keep them unchanged across attempts.
type FlowEvent struct {
	RunID, EventID, Step, TraceID string
	OccurredAt                    time.Time
	Attempt                       int
}

var flowService = regexp.MustCompile("^[a-z0-9._-]{1,80}$")
var flowTrace = regexp.MustCompile("^[a-f0-9]{32}$")
var invalidFlow = errors.New("invalid LaraOwl flow identity, metadata or step")

// Flow sends a fulfilment v1 event from a worker. It returns after acknowledgement.
func (c *Client) Flow(ctx context.Context, f FlowEvent) error {
	switch f.Step {
	case "started", "paid", "queued", "prepared", "delivered", "failed":
	default:
		return invalidFlow
	}
	if len(f.RunID) > 96 || len(f.EventID) > 96 || telemetry.Label(f.RunID, "") == "" || telemetry.Label(f.EventID, "") == "" ||
		f.OccurredAt.IsZero() || f.Attempt < 1 || f.Attempt > 100000 {
		return invalidFlow
	}
	data := record{"definition": "fulfilment", "version": 1, "run_id": f.RunID, "event_id": f.EventID, "step": f.Step, "attempt": f.Attempt, "occurred_ms": f.OccurredAt.UnixMilli()}
	if f.TraceID != "" {
		if !flowTrace.MatchString(f.TraceID) || strings.Trim(f.TraceID, "0") == "" {
			return invalidFlow
		}
		data["trace_id"] = f.TraceID
	}
	if deploy, ok := c.release["deploy"].(string); ok && telemetry.Label(deploy, "") != "" {
		data["release"] = deploy
	}
	return c.sendFlow(ctx, "events", data)
}

func (c *Client) FlowHealth(ctx context.Context, healthy bool) error {
	return c.sendFlow(ctx, "health", record{"healthy": healthy, "occurred_ms": time.Now().UnixMilli()})
}

func (c *Client) sendFlow(ctx context.Context, path string, data record) error {
	if !flowService.MatchString(c.config.Service) || !flowService.MatchString(c.config.Environment) {
		return invalidFlow
	}
	data["environment"], data["service"] = c.config.Environment, c.config.Service
	c.mu.RLock()
	closed := c.closed
	c.mu.RUnlock()
	if closed {
		return errors.New("LaraOwl closed")
	}
	if path == "events" && c.spool != "" {
		c.flowMu.Lock()
		defer c.flowMu.Unlock()
		file, err := c.storeFlow(data)
		if err != nil {
			return err
		}
		if !c.sendStored(ctx, file, data) {
			return errors.New("flow persisted, awaiting acknowledgement")
		}
		return nil
	}
	if !c.post(ctx, strings.TrimSuffix(c.config.ServerURL, "/records")+"/flows/"+path, data) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("flow not acknowledged")
	}
	return nil
}
