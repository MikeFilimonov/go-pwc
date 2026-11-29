package config

import (
	"bytes"
	"errors"
	"flag"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {

	cases := []struct {
		name            string
		args            []string
		expectedDepth   int
		expectedTimeout time.Duration
		errorType       error
		errorExpected   bool
		prompt          string
		initialURL      string
	}{
		{"default", []string{"-maxDepth=3", "-shutdownTimeout=10s", "https://a.com"}, 3, time.Second * 10, nil, false, "", "https://a.com"},
		{"forgotten url", []string{"-maxDepth=3", "-shutdownTimeout=10s"}, 3, time.Second * 10, nil, true, "please, provide the initial URL to start processing", "https://a.com"},
		{"invalid", []string{"-maxDepth=abc", "-shutdownTimeout=10s", "https://a.com"}, 0, time.Second * 10, nil, true, "", "https://a.com"},
		{"zero", []string{"-maxDepth=0", "-shutdownTimeout=10s", "https://a.com"}, 0, time.Second * 10, nil, true, "", "https://a.com"},
		{"help", []string{"-h", "https://a.com"}, 0, time.Second * 10, flag.ErrHelp, true, "-h", "https://a.com"},
		{"maxDepth", []string{"-maxDepth"}, 0, time.Second * 10, nil, true, "-maxDepth", ""},
		{"two URLS", []string{"-maxDepth=3", "-shutdownTimeout=10s", "https://a.com", "https://d.com"}, 3, time.Second * 10, nil, false, "", "https://a.com"},
		{"zero graceful shutdown", []string{"-maxDepth=3", "-shutdownTimeout=0s",
			"https://a.com"}, 3, time.Second * 0, nil, false, "", "https://a.com"},
		{"negative graceful shutdown", []string{"-maxDepth=3", "-shutdownTimeout=-1s",
			"https://a.com"}, 3, time.Second * -1, nil, true, "", "https://a.com"},
		{"malformed graceful shutdown", []string{"-maxDepth=3", "-shutdownTimeout=tbds",
			"https://a.com"}, 3, time.Second * 5, nil, true, "", "https://a.com"},
		{"default shutdown timing", []string{"-maxDepth=3", "https://a.com"}, 3, time.Second * 10, nil, false, "", "https://a.com"},
		{"ms shutdown timeout", []string{"-maxDepth=3", "-shutdownTimeout=100ms", "https://a.com"}, 3, time.Millisecond * 100, nil, false, "", "https://a.com"},
	}

	for _, item := range cases {

		buffer := &bytes.Buffer{}
		result, err := Load(item.args, buffer)

		if !strings.Contains(buffer.String(), item.prompt) {
			t.Errorf("%s: expected prompt \"%s\", got \"%s\"", item.name, item.prompt, buffer.String())
		}

		if err != nil && !item.errorExpected || err == nil && item.errorExpected {
			t.Errorf("%s: unexpected error state: err=%v", item.name, err)
			continue
		}

		if !item.errorExpected && result.MaxDepth != item.expectedDepth {
			t.Errorf("%s: expected: %v, got: %v", item.name, item.expectedDepth, result.MaxDepth)
		}
		if !item.errorExpected && result.ShutdownTimeout != item.expectedTimeout {
			t.Errorf("%s: expected: %v, got: %v", item.name, item.expectedTimeout, result.ShutdownTimeout)
		}

		if item.errorExpected && item.errorType != nil && !errors.Is(err, item.errorType) {
			t.Errorf("%s: unexpected error: expected: \"%s\", got \"%s\"",
				item.name, item.errorType, err)
		}

		if !item.errorExpected && result.InitialURL != item.initialURL {
			t.Errorf("%s: initial url \"%s\"  mismatches the  expected one : \"%s\"",
				item.name, result.InitialURL, item.initialURL)
		}

	}

}
