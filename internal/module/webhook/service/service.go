// Package service implements webhook registration, event matching, signed
// delivery and retries.
package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	ingestrepo "github.com/naralabs/naralabs-atlas/internal/module/ingest/repository"
	"github.com/naralabs/naralabs-atlas/internal/module/webhook/model"
	"github.com/naralabs/naralabs-atlas/internal/module/webhook/repository"
)

var (
	ErrUnauthorized  = errors.New("unauthorized")
	ErrNotFound      = errors.New("webhook not found")
	ErrLimitReached  = errors.New("webhook endpoint limit reached")
	ErrInvalidInput  = errors.New("invalid webhook input")
	ErrURLNotAllowed = errors.New("webhook url not allowed")
)

const (
	maxURLLength   = 2048
	maxContractIDs = 20
	maxEventNames  = 5
	secretBytes    = 32
	apiKeyPrefix   = "nl_api_"
)

var (
	contractIDPattern = regexp.MustCompile(`^C[A-Z2-7]{55}$`)
	eventNamePattern  = regexp.MustCompile(`^[A-Za-z0-9_]{1,32}$`)
)

// Authenticator resolves the owner of a request from its Authorization header.
// Both JWT sessions and API keys are accepted, as on the other owner-scoped APIs.
type Authenticator interface {
	ParseUserID(raw string) (string, error)
	ResolveAPIKeyAuth(ctx context.Context, authorization string) (userID, keyID string, err error)
}

// Repo is the storage the service needs. *repository.Repository implements it.
type Repo interface {
	CountEndpoints(ctx context.Context, userID string) (int, error)
	InsertEndpoint(ctx context.Context, e model.Endpoint) (model.Endpoint, error)
	ListEndpoints(ctx context.Context, userID string) ([]model.Endpoint, error)
	GetEndpoint(ctx context.Context, userID, id string) (model.Endpoint, error)
	UpdateEndpoint(ctx context.Context, userID, id string, patch model.EndpointPatch) (model.Endpoint, error)
	DeleteEndpoint(ctx context.Context, userID, id string) error
	ListDeliveries(ctx context.Context, userID, endpointID string, limit int) ([]model.Delivery, error)
}

// Config is the subset of webhook settings the service enforces.
type Config struct {
	Network             string
	AllowHTTP           bool
	AllowPrivateTargets bool
	MaxEndpointsPerUser int
}

type Service struct {
	repo   Repo
	auth   Authenticator
	cursor ingestrepo.CursorRepository
	cfg    Config
}

func NewService(repo Repo, auth Authenticator, cursor ingestrepo.CursorRepository, cfg Config) *Service {
	return &Service{repo: repo, auth: auth, cursor: cursor, cfg: cfg}
}

// CreateInput is the body of a registration request.
type CreateInput struct {
	URL         string
	ContractIDs []string
	EventNames  []string
}

// Created is a new endpoint plus its signing secret. The secret is shown once.
type Created struct {
	Endpoint model.Endpoint
	Secret   string
}

func (s *Service) authenticate(ctx context.Context, authorization string) (string, error) {
	raw := strings.TrimSpace(authorization)
	raw = strings.TrimPrefix(raw, "Bearer ")
	if raw == "" {
		return "", ErrUnauthorized
	}
	if strings.HasPrefix(raw, apiKeyPrefix) {
		userID, _, err := s.auth.ResolveAPIKeyAuth(ctx, raw)
		if err != nil {
			return "", ErrUnauthorized
		}
		return userID, nil
	}
	userID, err := s.auth.ParseUserID(raw)
	if err != nil {
		return "", ErrUnauthorized
	}
	return userID, nil
}

func (s *Service) Create(ctx context.Context, authorization string, in CreateInput) (Created, error) {
	userID, err := s.authenticate(ctx, authorization)
	if err != nil {
		return Created{}, err
	}
	if err := s.validate(in.URL, in.ContractIDs, in.EventNames); err != nil {
		return Created{}, err
	}

	count, err := s.repo.CountEndpoints(ctx, userID)
	if err != nil {
		return Created{}, err
	}
	if count >= s.cfg.MaxEndpointsPerUser {
		return Created{}, ErrLimitReached
	}

	// Deliveries start after the last ledger the worker has stored, so the
	// endpoint receives events from registration onward and not old history.
	state, err := s.cursor.Get(ctx, s.cfg.Network)
	if err != nil {
		return Created{}, fmt.Errorf("read ingest cursor: %w", err)
	}

	secret, err := newSecret()
	if err != nil {
		return Created{}, err
	}

	e, err := s.repo.InsertEndpoint(ctx, model.Endpoint{
		UserID:      userID,
		Network:     s.cfg.Network,
		URL:         in.URL,
		Secret:      secret,
		ContractIDs: in.ContractIDs,
		EventNames:  normalizeNames(in.EventNames),
		StartLedger: uint64(state.LastLedger),
		Active:      true,
	})
	if err != nil {
		return Created{}, err
	}
	return Created{Endpoint: e, Secret: secret}, nil
}

func (s *Service) List(ctx context.Context, authorization string) ([]model.Endpoint, error) {
	userID, err := s.authenticate(ctx, authorization)
	if err != nil {
		return nil, err
	}
	return s.repo.ListEndpoints(ctx, userID)
}

func (s *Service) Get(ctx context.Context, authorization, id string) (model.Endpoint, error) {
	userID, err := s.authenticate(ctx, authorization)
	if err != nil {
		return model.Endpoint{}, err
	}
	if !validID(id) {
		return model.Endpoint{}, ErrNotFound
	}
	e, err := s.repo.GetEndpoint(ctx, userID, id)
	return e, mapRepoErr(err)
}

func (s *Service) Update(
	ctx context.Context, authorization, id string, patch model.EndpointPatch,
) (model.Endpoint, error) {
	userID, err := s.authenticate(ctx, authorization)
	if err != nil {
		return model.Endpoint{}, err
	}

	if !validID(id) {
		return model.Endpoint{}, ErrNotFound
	}

	// Validate only the fields being changed, against the current row.
	current, err := s.repo.GetEndpoint(ctx, userID, id)
	if err != nil {
		return model.Endpoint{}, mapRepoErr(err)
	}
	urlValue := current.URL
	if patch.URL != nil {
		urlValue = *patch.URL
	}
	contracts := current.ContractIDs
	if patch.ContractIDs != nil {
		contracts = *patch.ContractIDs
	}
	names := current.EventNames
	if patch.EventNames != nil {
		names = *patch.EventNames
		normalized := normalizeNames(names)
		patch.EventNames = &normalized
	}
	if err := s.validate(urlValue, contracts, names); err != nil {
		return model.Endpoint{}, err
	}

	e, err := s.repo.UpdateEndpoint(ctx, userID, id, patch)
	return e, mapRepoErr(err)
}

func (s *Service) Delete(ctx context.Context, authorization, id string) error {
	userID, err := s.authenticate(ctx, authorization)
	if err != nil {
		return err
	}
	if !validID(id) {
		return ErrNotFound
	}
	return mapRepoErr(s.repo.DeleteEndpoint(ctx, userID, id))
}

func (s *Service) ListDeliveries(
	ctx context.Context, authorization, endpointID string, limit int,
) ([]model.Delivery, error) {
	userID, err := s.authenticate(ctx, authorization)
	if err != nil {
		return nil, err
	}
	if !validID(endpointID) {
		return nil, ErrNotFound
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.repo.ListDeliveries(ctx, userID, endpointID, limit)
	return rows, mapRepoErr(err)
}

// uuidPattern matches the canonical 8-4-4-4-12 form that Postgres stores ids in.
var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// validID reports whether id can be an endpoint id. A malformed id is treated
// as not found, so Postgres never sees it (it would fail with a 500).
func validID(id string) bool {
	return uuidPattern.MatchString(id)
}

func mapRepoErr(err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// validate checks the registration fields. Errors wrap ErrInvalidInput or
// ErrURLNotAllowed so the handler can map them.
func (s *Service) validate(rawURL string, contracts, names []string) error {
	if err := s.validateURL(rawURL); err != nil {
		return err
	}
	if len(contracts) == 0 {
		return fmt.Errorf("%w: at least one contract_id is required", ErrInvalidInput)
	}
	if len(contracts) > maxContractIDs {
		return fmt.Errorf("%w: at most %d contract_ids", ErrInvalidInput, maxContractIDs)
	}
	seen := map[string]bool{}
	for _, c := range contracts {
		if !contractIDPattern.MatchString(c) {
			return fmt.Errorf("%w: %q is not a contract ID (C followed by 55 base32 characters)", ErrInvalidInput, c)
		}
		if seen[c] {
			return fmt.Errorf("%w: duplicate contract_id %s", ErrInvalidInput, c)
		}
		seen[c] = true
	}
	if len(names) > maxEventNames {
		return fmt.Errorf("%w: at most %d event_names", ErrInvalidInput, maxEventNames)
	}
	for _, n := range names {
		if !eventNamePattern.MatchString(n) {
			return fmt.Errorf("%w: event name %q must be letters, digits or _ (max 32)", ErrInvalidInput, n)
		}
	}
	return nil
}

func (s *Service) validateURL(raw string) error {
	if raw == "" || len(raw) > maxURLLength {
		return fmt.Errorf("%w: url is required and at most %d characters", ErrInvalidInput, maxURLLength)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%w: url must be an absolute URL", ErrInvalidInput)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !s.cfg.AllowHTTP {
			return fmt.Errorf("%w: url must use https", ErrURLNotAllowed)
		}
	default:
		return fmt.Errorf("%w: url scheme must be https", ErrURLNotAllowed)
	}
	if u.User != nil {
		return fmt.Errorf("%w: url must not contain credentials", ErrURLNotAllowed)
	}
	if !s.cfg.AllowPrivateTargets {
		if ip := net.ParseIP(u.Hostname()); ip != nil && isPrivateIP(ip) {
			return fmt.Errorf("%w: private and loopback addresses are not allowed", ErrURLNotAllowed)
		}
	}
	return nil
}

func normalizeNames(names []string) []string {
	out := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

func newSecret() (string, error) {
	buf := make([]byte, secretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate webhook secret: %w", err)
	}
	return "whsec_" + base64.RawURLEncoding.EncodeToString(buf), nil
}
