package env

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestTestDatabaseURL(t *testing.T) {
	t.Setenv("TEST_DATABASE_URL", "")
	if TestDatabaseURL() != "" {
		t.Fatal("empty test URL must not fall back to application config")
	}
	t.Setenv("TEST_DATABASE_URL", "postgres://test/example")
	if TestDatabaseURL() != "postgres://test/example" {
		t.Fatal("test URL must come from TEST_DATABASE_URL")
	}
}

func configEnvironment(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, key := range []string{"PGHOST", "PGPORT", "PGUSER", "PGPASSWORD", "PGDATABASE", "PGSSLMODE", "ADMIN_TOKEN", "DATABASE_URL"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range map[string]string{"PGHOST": "localhost", "PGUSER": "agent", "PGPASSWORD": "private-password", "PGDATABASE": "agent_hub"} {
		t.Setenv(key, value)
	}
}

func dotenv(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile(".env", []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadDefaultsAndSafeURL(t *testing.T) {
	for _, host := range []string{"localhost", "::1"} {
		t.Run(host, func(t *testing.T) {
			configEnvironment(t)
			t.Setenv("PGHOST", host)
			const special = "@:/?#% space"
			t.Setenv("PGUSER", special)
			t.Setenv("PGPASSWORD", special)
			t.Setenv("PGDATABASE", special)
			got, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := url.Parse(got.DatabaseURL)
			if err != nil {
				t.Fatal("invalid derived URL")
			}
			password, _ := parsed.User.Password()
			if parsed.Hostname() != host || parsed.Port() != "5432" || parsed.User.Username() != special || password != special || parsed.Path != "/"+special || parsed.Query().Get("sslmode") != "require" || len(parsed.Query()) != 1 {
				t.Fatal("URL components did not round trip")
			}
			connection, err := pgx.ParseConfig(got.DatabaseURL)
			if err != nil || connection.Host != host || connection.User != special || connection.Password != special || connection.Database != special || connection.Port != 5432 {
				t.Fatal("driver did not recover original components")
			}
		})
	}
}

func TestLoadValidation(t *testing.T) {
	for _, key := range []string{"PGHOST", "PGUSER", "PGPASSWORD", "PGDATABASE"} {
		for _, unset := range []bool{false, true} {
			t.Run(key+map[bool]string{true: " missing", false: " empty"}[unset], func(t *testing.T) {
				configEnvironment(t)
				t.Setenv(key, "")
				if unset {
					if err := os.Unsetenv(key); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("DATABASE_URL", "postgres://ignored/legacy")
				got, err := Load()
				if err == nil || err.Error() != key+" is required" || got != (Config{}) {
					t.Fatal("expected sanitized required-variable error, not legacy fallback")
				}
			})
		}
	}
	for _, key := range []string{"PGPORT", "PGSSLMODE"} {
		values := []string{"", "0", "65536", "-1", "+5432", "1.5", "5432x", " 5432", "999999999999999999999999"}
		if key == "PGSSLMODE" {
			values = []string{"", "REQUIRE", "require&password=private-password", "unknown"}
		}
		for _, value := range values {
			t.Run(key+value, func(t *testing.T) {
				configEnvironment(t)
				t.Setenv(key, value)
				got, err := Load()
				if err == nil || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "private-password") || got != (Config{}) {
					t.Fatal("expected sanitized validation error")
				}
			})
		}
	}
}

func TestLoadValidOptions(t *testing.T) {
	for _, mode := range []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"} {
		for _, port := range []string{"1", "5432", "65535"} {
			t.Run(mode+port, func(t *testing.T) {
				configEnvironment(t)
				t.Setenv("PGSSLMODE", mode)
				t.Setenv("PGPORT", port)
				got, err := Load()
				if err != nil {
					t.Fatal(err)
				}
				parsed, _ := url.Parse(got.DatabaseURL)
				if parsed.Port() != port || parsed.Query().Get("sslmode") != mode {
					t.Fatal("configured options not used")
				}
			})
		}
	}
}

func TestDotenvPrecedence(t *testing.T) {
	for _, key := range []string{"PGHOST", "PGPORT", "PGUSER", "PGPASSWORD", "PGDATABASE", "PGSSLMODE", "ADMIN_TOKEN"} {
		for _, source := range []string{"file", "process", "empty"} {
			t.Run(key+source, func(t *testing.T) {
				configEnvironment(t)
				fileValue, processValue := "file-value", "process-value"
				if key == "PGPORT" {
					fileValue, processValue = "5433", "5434"
				}
				if key == "PGSSLMODE" {
					fileValue, processValue = "disable", "verify-full"
				}
				dotenv(t, key+"=\""+fileValue+"\" # comment\n")
				t.Setenv(key, processValue)
				want := processValue
				if source == "file" {
					if err := os.Unsetenv(key); err != nil {
						t.Fatal(err)
					}
					want = fileValue
				} else if source == "empty" {
					t.Setenv(key, "")
					want = ""
				}
				got, err := Load()
				if source == "empty" && key != "ADMIN_TOKEN" {
					if err == nil || !strings.Contains(err.Error(), key) {
						t.Fatal("explicit empty must not fall back to dotenv or defaults")
					}
				} else if err != nil {
					t.Fatal(err)
				}
				if os.Getenv(key) != want {
					t.Fatal("unexpected environment precedence")
				}
				if key == "ADMIN_TOKEN" && got.AdminToken != want {
					t.Fatal("unexpected admin token configuration")
				}
			})
		}
	}
}

func TestLoadSanitizesDotenvErrors(t *testing.T) {
	for _, key := range []string{"PGPASSWORD", "ADMIN_TOKEN"} {
		t.Run(key, func(t *testing.T) {
			configEnvironment(t)
			dotenv(t, key+"=\"private-secret\n")
			got, err := Load()
			if err == nil || !strings.Contains(err.Error(), "read .env") || strings.Contains(err.Error(), "private-secret") || got != (Config{}) {
				t.Fatal("malformed dotenv must fail without exposing secrets")
			}
		})
	}
}

func TestLoadRejectsUnreadableDotenv(t *testing.T) {
	configEnvironment(t)
	if err := os.Mkdir(".env", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "read .env") {
		t.Fatal("expected sanitized read error")
	}
}

func TestRepeatedLoadKeepsProcessValue(t *testing.T) {
	configEnvironment(t)
	if err := os.Unsetenv("PGHOST"); err != nil {
		t.Fatal(err)
	}
	dotenv(t, "PGHOST=original\n")
	first, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	dotenv(t, "PGHOST=changed\n")
	second, err := Load()
	if err != nil || first != second || os.Getenv("PGHOST") != "original" {
		t.Fatal("repeated load must preserve the populated process value")
	}
}
