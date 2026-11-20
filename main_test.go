package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	for _, tt := range []struct {
		name           string
		args           []string
		code           int
		stderr, stdout string
	}{
		{"help", []string{"--help"}, 0, "Usage:", ""},
		{"version", []string{"--version"}, 0, "", "keylight " + version},
		{"missing host", nil, 2, "--host is required", ""},
		{"invalid host", []string{"--host", "http://light"}, 2, "invalid --host", ""},
		{"extra arguments", []string{"--host", "light", "on"}, 2, "unexpected positional arguments", ""},
		{"non-interactive", []string{"--host", "192.0.2.10"}, 1, "interactive terminal required", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			out, err := os.CreateTemp(t.TempDir(), "stdout")
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			var stderr bytes.Buffer
			if code := run(tt.args, in, out, &stderr); code != tt.code {
				t.Errorf("exit code = %d; want %d", code, tt.code)
			}
			stdout, err := os.ReadFile(out.Name())
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(stdout)) != tt.stdout ||
				!strings.Contains(stderr.String(), tt.stderr) || (tt.stderr == "" && stderr.Len() != 0) {
				t.Errorf("stdout = %q, stderr = %q; want stdout %q, stderr containing %q", stdout, &stderr, tt.stdout, tt.stderr)
			}
			if bytes.ContainsRune(stdout, '\x1b') || strings.ContainsRune(stderr.String(), '\x1b') {
				t.Error("emitted terminal escapes in non-interactive invocation")
			}
		})
	}
}
