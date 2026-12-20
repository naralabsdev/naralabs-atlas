// Package routes registers webhook endpoints on the Huma API.
package routes

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/naralabs/naralabs-atlas/internal/module/webhook/handler"
)

const webhookBase = "/v1/webhooks"

// RegisterWebhookRoutes registers webhook registration and delivery-log endpoints.
func RegisterWebhookRoutes(api huma.API, h *handler.Handler) {
	security := []map[string][]string{{"bearerAuth": {}}}

	huma.Register(api, huma.Operation{
		OperationID:   "create-webhook",
		Method:        http.MethodPost,
		Path:          webhookBase,
		Summary:       "Register webhook",
		Description:   "Register an HTTPS endpoint for decoded or raw events of the given contracts. The response includes the signing secret, which is shown only once.",
		Tags:          []string{"webhooks"},
		Security:      security,
		DefaultStatus: http.StatusCreated,
	}, h.HandleCreate)

	huma.Register(api, huma.Operation{
		OperationID: "list-webhooks",
		Method:      http.MethodGet,
		Path:        webhookBase,
		Summary:     "List webhooks",
		Description: "List the caller's webhook registrations.",
		Tags:        []string{"webhooks"},
		Security:    security,
	}, h.HandleList)

	huma.Register(api, huma.Operation{
		OperationID: "get-webhook",
		Method:      http.MethodGet,
		Path:        webhookBase + "/{id}",
		Summary:     "Get webhook",
		Description: "Return one of the caller's webhook registrations.",
		Tags:        []string{"webhooks"},
		Security:    security,
	}, h.HandleGet)

	huma.Register(api, huma.Operation{
		OperationID: "update-webhook",
		Method:      http.MethodPatch,
		Path:        webhookBase + "/{id}",
		Summary:     "Update webhook",
		Description: "Change the URL, contracts, event names or active flag. Pending deliveries follow the new URL.",
		Tags:        []string{"webhooks"},
		Security:    security,
	}, h.HandleUpdate)

	huma.Register(api, huma.Operation{
		OperationID: "delete-webhook",
		Method:      http.MethodDelete,
		Path:        webhookBase + "/{id}",
		Summary:     "Delete webhook",
		Description: "Delete a registration and its pending deliveries.",
		Tags:        []string{"webhooks"},
		Security:    security,
	}, h.HandleDelete)

	huma.Register(api, huma.Operation{
		OperationID: "list-webhook-deliveries",
		Method:      http.MethodGet,
		Path:        webhookBase + "/{id}/deliveries",
		Summary:     "Webhook delivery log",
		Description: "Newest deliveries of one registration, with status, attempts, last HTTP status and last error.",
		Tags:        []string{"webhooks"},
		Security:    security,
	}, h.HandleDeliveries)
}
