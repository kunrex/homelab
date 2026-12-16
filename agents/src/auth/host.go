package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
)

var ErrUnauthorized = errors.New("invalid device credential")

// HashCredential hashes the exact opaque token, not a public runtime ID.
func HashCredential(credential string) [32]byte {
	return sha256.Sum256([]byte(credential))
}

// BearerCredential accepts a single Bearer UUIDv4 token, with a case-insensitive scheme.
func BearerCredential(header string) (string, error) {
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", ErrUnauthorized
	}
	id, err := uuid.Parse(parts[1])
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 || id.String() != parts[1] {
		return "", ErrUnauthorized
	}

	return parts[1], nil
}

// Identity keeps persistent identity private to authentication and runtime reporting.
type Identity struct {
	enrollmentID uuid.UUID
	name         string
	capabilities models.Capabilities
}

// AuthenticateHost requires a host enrollment on every request.
func AuthenticateHost(ctx context.Context, store *persistance.DeviceStore, header string) (Identity, error) {
	return authenticate(ctx, store, header, models.DeviceHost)
}

// AuthenticateClient requires a client enrollment on every request.
func AuthenticateClient(ctx context.Context, store *persistance.DeviceStore, header string) (Identity, error) {
	return authenticate(ctx, store, header, models.DeviceClient)
}

// authenticate shares exact-token hashing and lookup without caching credentials.
func authenticate(ctx context.Context, store *persistance.DeviceStore, header string, kind models.DeviceKind) (Identity, error) {
	credential, err := BearerCredential(header)
	if err != nil {
		return Identity{}, err
	}
	device, err := store.Authenticate(ctx, HashCredential(credential))
	if errors.Is(err, pgx.ErrNoRows) {
		return Identity{}, ErrUnauthorized
	}
	if err != nil {
		return Identity{}, err
	}
	if device.Kind != kind {
		return Identity{}, ErrUnauthorized
	}

	return Identity{enrollmentID: device.ID, name: device.Name, capabilities: device.Capabilities}, nil
}

// CanGiveAction reads the current DB-authenticated presentation capability.
func (c Identity) CanGiveAction() bool {
	return c.capabilities.Has(models.CanGiveAction)
}

func (h Identity) CreateRequest(sessions *runtime.SessionRegistry, sessionID string, lease *runtime.SessionLease, message models.AgentSocketRequest) (models.Request, models.Session, error) {
	return sessions.CreateRequest(h.enrollmentID, sessionID, lease, message.ID, message.Prompt, message.Actions)
}

// CancelRequest keeps the persistent request owner private to auth and runtime.
func (h Identity) CancelRequest(sessions *runtime.SessionRegistry, requestID string) (models.Request, bool, error) {
	return sessions.CancelRequest(h.enrollmentID, requestID)
}

func (h Identity) AcknowledgeResponse(sessions *runtime.SessionRegistry, sessionID string, lease *runtime.SessionLease, responseID string) (runtime.ResponseNotice, bool, error) {
	return sessions.AcknowledgeResponse(h.enrollmentID, sessionID, lease, responseID)
}

// ReportActivity exposes only the public runtime host, never the enrollment key.
func (h Identity) ReportActivity(hosts *runtime.HostRegistry, active bool) models.Host {
	return hosts.ReportActivity(h.enrollmentID, h.name, active)
}

// RegisterSession binds a new session to this host's runtime ID and private enrollment identity.
func (h Identity) RegisterSession(hosts *runtime.HostRegistry, sessions *runtime.SessionRegistry, agent string) models.Session {
	host := hosts.EnsureHost(h.enrollmentID, h.name)

	return sessions.Register(h.enrollmentID, host.ID, agent)
}

// UpdateSessionState updates only sessions owned by this authenticated enrollment.
func (h Identity) UpdateSessionState(sessions *runtime.SessionRegistry, id, state string) (models.Session, error) {
	return sessions.UpdateState(h.enrollmentID, id, state)
}

// UpdateAttachedSessionState updates only this enrollment's session with its exact active lease.
func (h Identity) UpdateAttachedSessionState(sessions *runtime.SessionRegistry, id string, lease *runtime.SessionLease, state string) (models.Session, error) {
	return sessions.UpdateAttachedState(h.enrollmentID, id, lease, state)
}

// AttachSession reserves a connection only for this authenticated enrollment.
func (h Identity) AttachSession(sessions *runtime.SessionRegistry, id string) (*runtime.SessionLease, error) {
	return sessions.Attach(h.enrollmentID, id)
}

// UnregisterSession removes only sessions owned by this authenticated enrollment.
func (h Identity) UnregisterSession(sessions *runtime.SessionRegistry, id string) bool {
	return sessions.Unregister(h.enrollmentID, id)
}

// EnsureClient exposes the runtime identity without changing explicit availability.
func (c Identity) EnsureClient(clients *runtime.ClientRegistry) models.ClientAvailability {
	return clients.EnsureClient(c.enrollmentID, c.name, c.capabilities)
}

// ReportAvailability exposes only the public runtime client and its current capabilities.
func (c Identity) ReportAvailability(clients *runtime.ClientRegistry, available bool) models.ClientAvailability {
	return clients.ReportAvailability(c.enrollmentID, c.name, c.capabilities, available)
}

// ReplaceCapabilities updates only this authenticated client's bitmap, not its availability.
func (c Identity) ReplaceCapabilities(ctx context.Context, store *persistance.DeviceStore, capabilities models.Capabilities) error {
	err := store.ReplaceCapabilities(ctx, c.enrollmentID, capabilities)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnauthorized
	}

	return err
}
