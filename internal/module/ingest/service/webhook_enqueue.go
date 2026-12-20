package service

import (
	"context"

	"github.com/naralabs/naralabs-atlas/internal/module/ingest/model"
)

// WebhookEnqueuer queues outbound webhook deliveries for events that have just
// been stored. It runs after the events are written, so a delivery never
// refers to an event that is not in storage. Enqueueing is idempotent, so a
// retried batch does not send twice.
type WebhookEnqueuer interface {
	Enqueue(ctx context.Context, network string, events []model.ContractEvent) error
}

// SetWebhookEnqueuer enables webhook enqueueing. Call it before Run.
func (w *IngestWorkerService) SetWebhookEnqueuer(e WebhookEnqueuer) {
	w.webhooks = e
}
