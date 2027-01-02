package laraowl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/laraowl/laraowl-go/internal/buffer"
	"github.com/laraowl/laraowl-go/internal/metrics"
	"github.com/laraowl/laraowl-go/internal/privacy"
	"github.com/laraowl/laraowl-go/internal/release"
	"github.com/laraowl/laraowl-go/internal/spool"
	"github.com/laraowl/laraowl-go/internal/system"
	"github.com/laraowl/laraowl-go/internal/transport"
)

type record = map[string]any

type Client struct {
	inventoryMu     sync.Mutex
	inventoryDigest string
	inventorySent   time.Time
	spool           string
	flowMu          sync.Mutex
	stopReplay      context.CancelFunc
	replayDone      chan struct{}
	metrics         metrics.Metrics
	release         record
	server          string
	config          Config
	queue           chan []byte
	buffered        atomic.Int64
	sender          transport.Sender
	pending         spool.Store

	done          chan struct{}
	mu            sync.RWMutex
	closed        bool
	sent, dropped atomic.Uint64
}

type Stats struct{ Sent, Dropped uint64 }

func (c *Client) Stats() Stats { return Stats{c.sent.Load(), c.dropped.Load()} }

func New(cfg Config) (*Client, error) {
	if !Enabled() {
		c := &Client{closed: true, done: make(chan struct{})}
		close(c.done)
		return c, nil
	}
	capacity, timeout := ingestLimits()
	endpoint, err := recordsURL(cfg)
	if err != nil {
		return nil, err
	}
	cfg.ServerURL = endpoint
	c := &Client{
		config: cfg, server: system.ServerName(), release: release.Discover(cfg.Deploy),
		sender: transport.Sender{Token: cfg.Token, HTTP: &http.Client{
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}},
		queue: make(chan []byte, capacity),
		done:  make(chan struct{}),
	}

	c.pending.Path, err = diskDirectory(cfg, "LARAOWL_INGEST_SPOOL", "go-records-")
	if err != nil {
		return nil, err
	}
	c.spool, err = flowDirectory(cfg)
	if err != nil {
		return nil, err
	}
	if c.spool != "" {
		ctx, cancel := context.WithCancel(context.Background())
		c.stopReplay = cancel
		c.replayDone = make(chan struct{})
		go c.replayLoop(ctx)
	}
	go c.run()
	return c, nil
}

func (c *Client) enqueue(e record) {
	if !Enabled() || !metrics.Sample(e) || !privacy.User(e) {
		return
	}
	privacy.Prepare(e)
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.closed && e["event_id"] != "" && e["trace_id"] != "" && e["span"] != "" {
		raw, err := json.Marshal(e)
		if err == nil && buffer.Fits(raw) {
			maskIngestKeys(raw)
			size := int64(len(raw))
			if c.buffered.Add(size) <= 16<<20 {
				select {
				case c.queue <- raw:
					return
				default:
				}
			}
			c.buffered.Add(-size)
		}
	}
	c.dropped.Add(1)
}

// Close stops capture and drains queued records. It is safe to call repeatedly.
func (c *Client) Close(ctx context.Context) error {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		if c.stopReplay != nil {
			c.stopReplay()
		}
		close(c.queue)
	}
	c.mu.Unlock()
	select {
	case <-c.done:
		if c.replayDone != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-c.replayDone:
			}
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) post(ctx context.Context, url string, data record) bool {
	body, err := json.Marshal(data)
	if err != nil {
		return false
	}
	ok, _ := c.sender.Send(ctx, url, body, identity(), false)
	return ok
}

func recordsURL(cfg Config) (string, error) {
	u, err := url.Parse(cfg.ServerURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1" || u.Hostname() == "localhost"))) {
		return "", errors.New("invalid LaraOwl server URL (HTTPS required outside loopback)")
	}
	if cfg.Token == "" || len(cfg.Token) > 64 || strings.ContainsAny(cfg.Token, " \r\n\t") || strings.TrimSpace(cfg.Service) == "" || len(cfg.Service) > 128 || len(cfg.Environment) > 64 || len(cfg.Deploy) > 128 {
		return "", errors.New("invalid LaraOwl token or service metadata")
	}
	return strings.TrimRight(u.String(), "/") + "/api/records", nil
}
