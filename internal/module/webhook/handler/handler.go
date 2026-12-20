// Package handler exposes webhook registration over the Huma API.
package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/naralabs/naralabs-atlas/internal/module/webhook/model"
	"github.com/naralabs/naralabs-atlas/internal/module/webhook/service"
)

type Handler struct {
	svc *service.Service
}

func New(svc *service.Service) *Handler {
	return &Handler{svc: svc}
}

// EndpointDTO is a registration as returned by the API. It never includes the secret.
type EndpointDTO struct {
	ID          string    `json:"id" doc:"Endpoint ID"`
	Network     string    `json:"network" doc:"Stellar network the endpoint watches"`
	URL         string    `json:"url" doc:"Receiver URL"`
	ContractIDs []string  `json:"contract_ids" doc:"Contracts whose events are delivered"`
	EventNames  []string  `json:"event_names" doc:"Optional event names (first topic symbol). Empty means all events of those contracts."`
	StartLedger uint64    `json:"start_ledger" doc:"Events in ledgers after this one are delivered"`
	Active      bool      `json:"active" doc:"False pauses deliveries; they wait until reactivated"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// CreatedEndpointDTO adds the signing secret. It is returned once, on create.
type CreatedEndpointDTO struct {
	EndpointDTO
	Secret string `json:"secret" doc:"Signing secret (whsec_...). Shown only once; store it now."`
}

type DeliveryDTO struct {
	ID             string     `json:"id"`
	EndpointID     string     `json:"endpoint_id"`
	EventID        string     `json:"event_id" doc:"Stable event ID, use it to deduplicate"`
	ContractID     string     `json:"contract_id"`
	Ledger         uint64     `json:"ledger"`
	Kind           string     `json:"kind" enum:"decoded,raw"`
	Status         string     `json:"status" enum:"pending,delivered,failed"`
	Attempts       int        `json:"attempts"`
	LastStatusCode *int       `json:"last_status_code,omitempty"`
	LastError      string     `json:"last_error"`
	CreatedAt      time.Time  `json:"created_at"`
	DeliveredAt    *time.Time `json:"delivered_at,omitempty"`
}

func toEndpointDTO(e model.Endpoint) EndpointDTO {
	return EndpointDTO{
		ID:          e.ID,
		Network:     e.Network,
		URL:         e.URL,
		ContractIDs: e.ContractIDs,
		EventNames:  e.EventNames,
		StartLedger: e.StartLedger,
		Active:      e.Active,
		CreatedAt:   e.CreatedAt,
		UpdatedAt:   e.UpdatedAt,
	}
}

func toDeliveryDTO(d model.Delivery) DeliveryDTO {
	return DeliveryDTO{
		ID:             d.ID,
		EndpointID:     d.EndpointID,
		EventID:        d.EventID,
		ContractID:     d.ContractID,
		Ledger:         d.Ledger,
		Kind:           d.Kind,
		Status:         d.Status,
		Attempts:       d.Attempts,
		LastStatusCode: d.LastStatusCode,
		LastError:      d.LastError,
		CreatedAt:      d.CreatedAt,
		DeliveredAt:    d.DeliveredAt,
	}
}

type CreateInput struct {
	Authorization string `header:"Authorization" doc:"Bearer JWT or API key (nl_api_...)"`
	Body          struct {
		URL         string   `json:"url" doc:"HTTPS URL that receives POSTs" example:"https://example.com/naralabs/events"`
		ContractIDs []string `json:"contract_ids" doc:"1 to 20 contract IDs (C...)"`
		EventNames  []string `json:"event_names,omitempty" doc:"Optional, up to 5 event names such as fee or transfer"`
	}
}

type CreateOutput struct {
	Body CreatedEndpointDTO
}

type ListInput struct {
	Authorization string `header:"Authorization" doc:"Bearer JWT or API key (nl_api_...)"`
}

type ListOutput struct {
	Body struct {
		Endpoints []EndpointDTO `json:"endpoints"`
	}
}

type IDInput struct {
	Authorization string `header:"Authorization" doc:"Bearer JWT or API key (nl_api_...)"`
	ID            string `path:"id" doc:"Endpoint ID"`
}

type EndpointOutput struct {
	Body EndpointDTO
}

type UpdateInput struct {
	Authorization string `header:"Authorization" doc:"Bearer JWT or API key (nl_api_...)"`
	ID            string `path:"id" doc:"Endpoint ID"`
	Body          struct {
		URL         *string   `json:"url,omitempty"`
		ContractIDs *[]string `json:"contract_ids,omitempty"`
		EventNames  *[]string `json:"event_names,omitempty"`
		Active      *bool     `json:"active,omitempty" doc:"Set false to pause, true to resume"`
	}
}

type DeletedOutput struct {
	Body struct {
		Deleted bool `json:"deleted"`
	}
}

type DeliveriesInput struct {
	Authorization string `header:"Authorization" doc:"Bearer JWT or API key (nl_api_...)"`
	ID            string `path:"id" doc:"Endpoint ID"`
	Limit         int    `query:"limit" default:"50" minimum:"1" maximum:"200" doc:"Newest deliveries first"`
}

type DeliveriesOutput struct {
	Body struct {
		Deliveries []DeliveryDTO `json:"deliveries"`
	}
}

func (h *Handler) HandleCreate(ctx context.Context, in *CreateInput) (*CreateOutput, error) {
	created, err := h.svc.Create(ctx, in.Authorization, service.CreateInput{
		URL:         in.Body.URL,
		ContractIDs: in.Body.ContractIDs,
		EventNames:  in.Body.EventNames,
	})
	if err != nil {
		return nil, mapError(err)
	}
	out := &CreateOutput{}
	out.Body = CreatedEndpointDTO{EndpointDTO: toEndpointDTO(created.Endpoint), Secret: created.Secret}
	return out, nil
}

func (h *Handler) HandleList(ctx context.Context, in *ListInput) (*ListOutput, error) {
	endpoints, err := h.svc.List(ctx, in.Authorization)
	if err != nil {
		return nil, mapError(err)
	}
	out := &ListOutput{}
	out.Body.Endpoints = make([]EndpointDTO, 0, len(endpoints))
	for _, e := range endpoints {
		out.Body.Endpoints = append(out.Body.Endpoints, toEndpointDTO(e))
	}
	return out, nil
}

func (h *Handler) HandleGet(ctx context.Context, in *IDInput) (*EndpointOutput, error) {
	e, err := h.svc.Get(ctx, in.Authorization, in.ID)
	if err != nil {
		return nil, mapError(err)
	}
	return &EndpointOutput{Body: toEndpointDTO(e)}, nil
}

func (h *Handler) HandleUpdate(ctx context.Context, in *UpdateInput) (*EndpointOutput, error) {
	e, err := h.svc.Update(ctx, in.Authorization, in.ID, model.EndpointPatch{
		URL:         in.Body.URL,
		ContractIDs: in.Body.ContractIDs,
		EventNames:  in.Body.EventNames,
		Active:      in.Body.Active,
	})
	if err != nil {
		return nil, mapError(err)
	}
	return &EndpointOutput{Body: toEndpointDTO(e)}, nil
}

func (h *Handler) HandleDelete(ctx context.Context, in *IDInput) (*DeletedOutput, error) {
	if err := h.svc.Delete(ctx, in.Authorization, in.ID); err != nil {
		return nil, mapError(err)
	}
	out := &DeletedOutput{}
	out.Body.Deleted = true
	return out, nil
}

func (h *Handler) HandleDeliveries(ctx context.Context, in *DeliveriesInput) (*DeliveriesOutput, error) {
	rows, err := h.svc.ListDeliveries(ctx, in.Authorization, in.ID, in.Limit)
	if err != nil {
		return nil, mapError(err)
	}
	out := &DeliveriesOutput{}
	out.Body.Deliveries = make([]DeliveryDTO, 0, len(rows))
	for _, d := range rows {
		out.Body.Deliveries = append(out.Body.Deliveries, toDeliveryDTO(d))
	}
	return out, nil
}

func mapError(err error) error {
	switch {
	case errors.Is(err, service.ErrUnauthorized):
		return huma.Error401Unauthorized("unauthorized")
	case errors.Is(err, service.ErrNotFound):
		return huma.Error404NotFound("webhook not found")
	case errors.Is(err, service.ErrLimitReached):
		return huma.NewError(http.StatusConflict, "webhook endpoint limit reached")
	case errors.Is(err, service.ErrURLNotAllowed):
		return huma.Error422UnprocessableEntity(err.Error())
	case errors.Is(err, service.ErrInvalidInput):
		return huma.Error400BadRequest(err.Error())
	default:
		return huma.Error500InternalServerError("webhook request failed", err)
	}
}
