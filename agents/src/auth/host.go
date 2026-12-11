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

var ErrUnauthorized = errors.New("invalid host credential")

// HashCredential hashes the exact opaque token, not a public host ID.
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

// HostIdentity keeps persistent identity private to authentication and runtime activity.
type HostIdentity struct {
	enrollmentID uuid.UUID
	name         string
}

// AuthenticateHost performs a database lookup on every request; no credential cache is used.
func AuthenticateHost(ctx context.Context, store *persistance.HostStore, header string) (HostIdentity, error) {
	credential, err := BearerCredential(header)
	if err != nil {
		return HostIdentity{}, err
	}
	id, name, err := store.Authenticate(ctx, HashCredential(credential))
	if errors.Is(err, pgx.ErrNoRows) {
		return HostIdentity{}, ErrUnauthorized
	}
	if err != nil {
		return HostIdentity{}, err
	}

	return HostIdentity{enrollmentID: id, name: name}, nil
}

// ReportActivity exposes only the public runtime host, never the enrollment key.
func (h HostIdentity) ReportActivity(hosts *runtime.HostRegistry, active bool) models.Host {
	return hosts.ReportActivity(h.enrollmentID, h.name, active)
}
