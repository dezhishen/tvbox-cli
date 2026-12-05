package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

func selfVersionRegistry(t *testing.T) *tvbox.Registry {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TVBOX_HOST", "")
	registry := tvbox.NewRegistry()
	if err := Register(registry); err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestCLISelfVersionCommand(t *testing.T) {
	registry := selfVersionRegistry(t)
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"-json", "self-version"}, registry, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}

	var envelope struct {
		SchemaVersion string          `json:"schema_version"`
		CLIVersion    string          `json:"cli_version"`
		OK            bool            `json:"ok"`
		Command       string          `json:"command"`
		Data          SelfVersionData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if !envelope.OK || envelope.Command != "self-version" {
		t.Fatalf("unexpected envelope: %+v", envelope)
	}
	if envelope.SchemaVersion != JSONSchemaVersion || envelope.CLIVersion != CLIVersion {
		t.Fatalf("unexpected versions: %+v", envelope)
	}
	if envelope.Data.CLIVersion != CLIVersion || envelope.Data.SchemaVersion != JSONSchemaVersion {
		t.Fatalf("unexpected data: %+v", envelope.Data)
	}
}

func TestCLISelfVersionFlag(t *testing.T) {
	registry := selfVersionRegistry(t)

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"-V"}, registry, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), CLIVersion) {
		t.Fatalf("output = %q, want CLI version %q", stdout.String(), CLIVersion)
	}

	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"-V", "-json"}, registry, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"command": "self-version"`) {
		t.Fatalf("unexpected JSON output: %s", stdout.String())
	}
}
