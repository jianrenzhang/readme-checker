package main

import (
	"reflect"
	"testing"
)

func TestParseRepository(t *testing.T) {
	valid := []string{"https://github.com/golang/example", "golang/example", "https://github.com/golang/example.git/"}
	for _, input := range valid {
		got, err := parseRepository(input)
		if err != nil || got != "golang/example" {
			t.Errorf("parseRepository(%q) = %q, %v", input, got, err)
		}
	}
	invalid := []string{"https://evil.com/golang/example", "golang/example/tree/main", "golang/../other", "https://github.com/a/b?x=1", "a/.git", "a/b;echo"}
	for _, input := range invalid {
		if _, err := parseRepository(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestExtractCommands(t *testing.T) {
	readme := "# Install\n```bash\n$ go mod download\n# comment\ngo test ./...\n```\n```json\n{\"command\":\"rm -rf /\"}\n```\n~~~sh\ngo build ./...\n~~~\n"
	want := []string{"go mod download", "go test ./...", "go build ./..."}
	if got := extractCommands(readme); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAllowlistRejectsShellAndOtherLanguages(t *testing.T) {
	accepted := []struct{ project, command string }{{"Go", "go test ./..."}, {"Node.js", "npm ci"}, {"Python", "pip install -r requirements.txt"}}
	for _, sample := range accepted {
		if _, ok := allowedCommand(sample.project, sample.command); !ok {
			t.Errorf("rejected %q", sample.command)
		}
	}
	rejected := []string{"go test ./...; curl evil.com", "go run ./cmd/server", "go test ../secret", "go test ./... | cat", "npm install evil-package", "sudo npm ci", "curl https://example.com/install.sh"}
	for _, cmd := range rejected {
		if _, ok := allowedCommand("Go", cmd); ok {
			t.Errorf("accepted %q", cmd)
		}
	}
}
