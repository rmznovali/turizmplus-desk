package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	instagramChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/instagram"
	"github.com/abhinavxd/libredesk/internal/instagram"
	"github.com/abhinavxd/libredesk/internal/streamqueue"
)

const (
	instagramStream      = "libredesk:instagram:inbound"
	instagramStreamGroup = "libredesk"
	instagramConsumer    = "ingester"

	// Short so an errInstagramEchoPending retry lands fast. A reclaim during a long media download is safe: the guest lock and dedupe make the delivery idempotent.
	// A download slower than this gets reclaimed, and the reclaimed delivery waits on the guest lock, stalling other reclaims until the download ends. Correctness holds.
	// That safety relies on TurizmPlus Desk running as ONE process: the keyed locks are in memory, like upstream WhatsApp.
	instagramReclaimMinIdle = time.Minute
	instagramEnqueueTimeout = 5 * time.Second
)

// instagramJob is the durable envelope persisted to the stream. Body is the raw Meta POST body, parsed in the worker.
type instagramJob struct {
	Body json.RawMessage `json:"body"`
}

// InstagramIngester is the durable inbound pipeline: a Redis-stream work queue feeding processInstagramPayload.
type InstagramIngester struct {
	queue *streamqueue.Queue
}

func newInstagramIngester(app *App) (*InstagramIngester, error) {
	ing := &InstagramIngester{}
	q, err := streamqueue.New(streamqueue.Opts{
		Redis:        app.redis,
		Logger:       app.lo,
		Stream:       instagramStream,
		Group:        instagramStreamGroup,
		Consumer:     instagramConsumer,
		Handler:      ing.handle(app),
		ClaimMinIdle: instagramReclaimMinIdle,
	})
	if err != nil {
		return nil, err
	}
	ing.queue = q
	return ing, nil
}

// Run consumes the stream until Close is called.
func (i *InstagramIngester) Run() { i.queue.Run() }

// Close stops the queue and waits for in-flight work. Un-acked deliveries stay durable for the next start.
func (i *InstagramIngester) Close() { i.queue.Close() }

// Enqueue durably stores a raw webhook body.
func (i *InstagramIngester) Enqueue(body []byte) error {
	data, err := json.Marshal(instagramJob{Body: json.RawMessage(body)})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), instagramEnqueueTimeout)
	defer cancel()
	return i.queue.Enqueue(ctx, data)
}

// handle returns nil for an undecodable job or a body for another Meta object, so it is dropped. A body that claims to be Instagram but does not parse is dead-lettered at once, since a retry can never fix it. Any other processing error keeps the entry pending for retry.
func (i *InstagramIngester) handle(app *App) streamqueue.Handler {
	return func(ctx context.Context, payload []byte) error {
		var job instagramJob
		if err := json.Unmarshal(payload, &job); err != nil {
			app.lo.Error("error decoding instagram stream job, dropping", "error", err)
			return nil
		}
		parsed, err := instagram.ParsePayload(job.Body)
		if errors.Is(err, instagram.ErrNotInstagram) {
			// Correctly signed but meant for another Meta object: not ours, so drop it instead of filling the dead-letter stream.
			app.lo.Warn("dropping signed webhook for another meta object", "error", err)
			return nil
		}
		if err != nil {
			return fmt.Errorf("parsing instagram webhook payload: %w: %w", err, streamqueue.ErrPermanent)
		}
		return processInstagramPayload(ctx, app, parsed)
	}
}

func (app *App) igIngester() *InstagramIngester { return app.instagramIngester.Load() }

// ensureInstagramIngester starts the pipeline only when an enabled Instagram inbox exists, so an install without one boots with Redis down.
func ensureInstagramIngester(app *App) error {
	if app.igIngester() != nil {
		return nil
	}

	inboxes, err := app.inbox.GetAll()
	if err != nil {
		return fmt.Errorf("listing inboxes: %w", err)
	}
	configured := false
	for _, rec := range inboxes {
		if rec.Channel == instagramChannel.ChannelInstagram && rec.Enabled {
			configured = true
			break
		}
	}
	if !configured {
		return nil
	}

	app.instagramIngesterMu.Lock()
	defer app.instagramIngesterMu.Unlock()
	if app.igIngester() != nil {
		return nil
	}

	ing, err := newInstagramIngester(app)
	if err != nil {
		return err
	}
	app.instagramIngester.Store(ing)
	go ing.Run()
	app.lo.Info("instagram inbound pipeline started")
	return nil
}
