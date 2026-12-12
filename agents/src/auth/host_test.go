package auth

import (
	"encoding/hex"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestBearerCredential(t *testing.T) {
	const credential = "d9428888-122b-4aab-8e96-123456789abc"
	for _, header := range []string{"Bearer " + credential, "bearer " + credential, "BEARER\t" + credential} {
		if got, err := BearerCredential(header); err != nil || got != credential {
			t.Fatalf("BearerCredential(%q) = %q, %v", header, got, err)
		}
	}
	for _, header := range []string{"", credential, "Basic " + credential, "Bearer", "Bearer garbage", "Bearer " + credential + " extra", "Bearer " + credential + "," + credential, "Bearer D9428888-122B-4AAB-8E96-123456789ABC", "Bearer d9428888-122b-1aab-8e96-123456789abc", "Bearer d9428888-122b-4aab-0e96-123456789abc"} {
		if _, err := BearerCredential(header); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("accepted invalid header %q", header)
		}
	}
}

func TestIdentitySessionOwnership(t *testing.T) {
	hosts, sessions := runtime.NewHostRegistry(), runtime.NewSessionRegistry()
	first := Identity{enrollmentID: uuid.New(), name: "same name"}
	second := Identity{enrollmentID: uuid.New(), name: "same name"}
	session := first.RegisterSession(hosts, sessions, "pi")
	if host := hosts.EnsureHost(first.enrollmentID, first.name); host.ID != session.HostID || host.Active || host.ID == first.enrollmentID.String() {
		t.Fatal("session registration exposed enrollment identity or activated host")
	}
	first.ReportActivity(hosts, true)
	if next := first.RegisterSession(hosts, sessions, "pi"); next.HostID != session.HostID || next.ID == session.ID {
		t.Fatal("session registration did not reuse host identity")
	}
	if second.UnregisterSession(sessions, session.ID) || !first.UnregisterSession(sessions, session.ID) || first.UnregisterSession(sessions, session.ID) {
		t.Fatal("session removal did not enforce authenticated enrollment ownership")
	}
}

func TestHashCredential(t *testing.T) {
	hash := HashCredential("abc")
	if got := hex.EncodeToString(hash[:]); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("unexpected SHA256: %s", got)
	}
	if hash == HashCredential("abcd") {
		t.Fatal("different credentials have the same hash")
	}
}
