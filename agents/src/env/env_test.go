package env

import (
	"os"
	"strings"
	"testing"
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

func TestLoad(t *testing.T) {
	for _, tt := range []struct {
		name       string
		file       string
		writeFile  bool
		process    string
		processSet bool
		dotenvSet  bool
		want       string
		wantError  string
	}{
		{name: "process overrides dotenv", file: "DATABASE_URL=postgres://dotenv/example\n", writeFile: true, process: "postgres://process/example", processSet: true, want: "postgres://process/example"},
		{name: "explicit empty process does not fall back", file: "DATABASE_URL=postgres://dotenv/example\n", writeFile: true, processSet: true, wantError: "DATABASE_URL is required"},
		{name: "missing file with process value", process: "postgres://process/example", processSet: true, want: "postgres://process/example"},
		{name: "missing database URL", wantError: "DATABASE_URL is required"},
		{name: "dotenv missing database URL", file: "OTHER=value\n", writeFile: true, wantError: "DATABASE_URL is required"},
		{name: "empty dotenv database URL", file: "DATABASE_URL=\n", writeFile: true, dotenvSet: true, wantError: "DATABASE_URL is required"},
		{name: "malformed dotenv even with process value", file: "DATABASE_URL=\"unterminated\n", writeFile: true, process: "postgres://process/example", processSet: true, wantError: "read .env"},
		{name: "quoted dotenv", file: "# local configuration\nDATABASE_URL=\"postgres://local/example?application_name=agent hub\" # comment\n", writeFile: true, dotenvSet: true, want: "postgres://local/example?application_name=agent hub"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			// Setenv restores the original value (or absence) after an explicit unset too.
			t.Setenv("DATABASE_URL", tt.process)
			t.Setenv("OTHER", "")
			if err := os.Unsetenv("OTHER"); err != nil {
				t.Fatal(err)
			}
			if !tt.processSet {
				if err := os.Unsetenv("DATABASE_URL"); err != nil {
					t.Fatal(err)
				}
			}
			if tt.writeFile {
				if err := os.WriteFile(".env", []byte(tt.file), 0600); err != nil {
					t.Fatal(err)
				}
			}

			got, err := Load()
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("error = %v, want %q", err, tt.wantError)
				}
				if got != (Config{}) {
					t.Fatalf("config on error = %+v, want zero value", got)
				}
			} else if err != nil || got.DatabaseURL != tt.want {
				t.Fatalf("Load() = %+v, %v; want DatabaseURL %q", got, err, tt.want)
			}
			wantValue := tt.process
			if !tt.processSet && tt.dotenvSet {
				wantValue = tt.want
			}
			if value, exists := os.LookupEnv("DATABASE_URL"); value != wantValue || exists != (tt.processSet || tt.dotenvSet) {
				t.Fatalf("process DATABASE_URL = %q, %v; want %q, %v", value, exists, wantValue, tt.processSet || tt.dotenvSet)
			}
			if tt.file == "OTHER=value\n" && os.Getenv("OTHER") != "value" {
				t.Fatal("Load did not populate OTHER from .env")
			}
		})
	}
}

func TestLoadRejectsUnreadableDotenv(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DATABASE_URL", "postgres://process/example")
	// A directory reliably causes a read error, even when tests run as root.
	if err := os.Mkdir(".env", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "read .env") {
		t.Fatalf("expected .env read error, got %v", err)
	}
}

func TestRepeatedLoadKeepsProcessValue(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DATABASE_URL", "")
	if err := os.Unsetenv("DATABASE_URL"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".env", []byte("DATABASE_URL=postgres://dotenv/example\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("DATABASE_URL"); got != "postgres://dotenv/example" {
		t.Fatalf("process DATABASE_URL = %q, want dotenv value", got)
	}
	if err := os.WriteFile(".env", []byte("DATABASE_URL=postgres://changed/example\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil || got.DatabaseURL != "postgres://dotenv/example" {
		t.Fatalf("repeated Load() = %+v, %v; want original dotenv value", got, err)
	}
	if value := os.Getenv("DATABASE_URL"); value != "postgres://dotenv/example" {
		t.Fatalf("process DATABASE_URL = %q, want original dotenv value", value)
	}
}
