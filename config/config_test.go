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
		name                         string
		args                         []string
		expectedDepth                int
		expectedTimeout              time.Duration
		errorType                    error
		errorExpected                bool
		expectedRateLimitingInterval time.Duration
		expectedBurstCapacity        int
		prompt                       string
		initialURL                   string
	}{
		{"default", []string{"-maxDepth=3", "-shutdownTimeout=10s", "https://a.com"}, 3, time.Second * 10, nil, false,
			time.Millisecond * 200, 1, "", "https://a.com"},
		{"forgotten url", []string{"-maxDepth=3", "-shutdownTimeout=10s"}, 3, time.Second * 10, nil, true,
			time.Millisecond * 200, 1, "please, provide the initial URL to start processing", "https://a.com"},
		{"invalid", []string{"-maxDepth=abc", "-shutdownTimeout=10s", "https://a.com"}, 0, time.Second * 10, nil, true,
			time.Millisecond * 200, 1, "", "https://a.com"},
		{"zero", []string{"-maxDepth=0", "-shutdownTimeout=10s", "https://a.com"}, 0, time.Second * 10, nil, true,
			time.Millisecond * 200, 1, "", "https://a.com"},
		{"help", []string{"-h", "https://a.com"}, 0, time.Second * 10, flag.ErrHelp, true,
			time.Millisecond * 200, 1, "-h", "https://a.com"},
		{"maxDepth", []string{"-maxDepth"}, 0, time.Second * 10, nil, true,
			time.Millisecond * 200, 1, "-maxDepth", ""},
		{"two URLS", []string{"-maxDepth=3", "-shutdownTimeout=10s", "https://a.com", "https://d.com"}, 3, time.Second * 10, nil, false,
			time.Millisecond * 200, 1, "", "https://a.com"},
		{"zero graceful shutdown", []string{"-maxDepth=3", "-shutdownTimeout=0s", "https://a.com"}, 3, time.Second * 0, nil, false,
			time.Millisecond * 200, 1, "", "https://a.com"},
		{"negative graceful shutdown", []string{"-maxDepth=3", "-shutdownTimeout=-1s", "https://a.com"}, 3, time.Second * -1, nil, true,
			time.Millisecond * 200, 1, "", "https://a.com"},
		{"malformed graceful shutdown", []string{"-maxDepth=3", "-shutdownTimeout=tbds", "https://a.com"}, 3, time.Second * 5, nil, true,
			time.Millisecond * 200, 1, "", "https://a.com"},
		{"default shutdown timing", []string{"-maxDepth=3", "https://a.com"}, 3, time.Second * 10, nil, false,
			time.Millisecond * 200, 1, "", "https://a.com"},
		{"ms shutdown timeout", []string{"-maxDepth=3", "-shutdownTimeout=100ms", "https://a.com"}, 3, time.Millisecond * 100, nil, false,
			time.Millisecond * 200, 1, "", "https://a.com"},
		{"500ms rate - limiting", []string{"-maxDepth=3", "-shutdownTimeout=10s", "-requestInterval=500ms", "https://a.com"},
			3, time.Second * 10, nil, false, time.Millisecond * 500, 1, "", "https://a.com"},
		{"default rate - limiting, burst capacity of 3",
			[]string{"-maxDepth=3", "-shutdownTimeout=10s", "-burstCapacity=3", "https://a.com"},
			3, time.Second * 10, nil, false, time.Millisecond * 200, 3, "", "https://a.com"},
		{"500ms rate - limiting, burst capacity of 3",
			[]string{"-maxDepth=3", "-shutdownTimeout=10s", "-requestInterval=500ms", "-burstCapacity=3", "https://a.com"},
			3, time.Second * 10, nil, false, time.Millisecond * 500, 3, "", "https://a.com"},
		{"0 rate - limiting, burst capacity of 1",
			[]string{"-maxDepth=3", "-shutdownTimeout=10s", "-requestInterval=0ms", "-burstCapacity=1", "https://a.com"},
			3, time.Second * 10, nil, true, time.Second * 0, 1, "", "https://a.com"},
		{"negative rate - limiting, burst capacity of 1",
			[]string{"-maxDepth=3", "-shutdownTimeout=10s", "-requestInterval=-1ms", "-burstCapacity=1", "https://a.com"},
			3, time.Second * 10, nil, true, time.Second * 0, 1, "", "https://a.com"},
		{"malformed rate - limiting, burst capacity of 1",
			[]string{"-maxDepth=3", "-shutdownTimeout=10s", "-requestInterval=-tbd", "-burstCapacity=1", "https://a.com"},
			3, time.Second * 10, nil, true, time.Second * 0, 1, "", "https://a.com"},
		{"500ms rate - limiting, zero burst capacity",
			[]string{"-maxDepth=3", "-shutdownTimeout=10s", "-requestInterval=500ms", "-burstCapacity=0", "https://a.com"},
			3, time.Second * 10, nil, true, time.Millisecond * 500, 0, "", "https://a.com"},
		{"500ms rate - limiting, negative burst capacity",
			[]string{"-maxDepth=3", "-shutdownTimeout=10s", "-requestInterval=500ms", "-burstCapacity=-1", "https://a.com"},
			3, time.Second * 10, nil, true, time.Millisecond * 500, 0, "", "https://a.com"},
		{"500ms rate - limiting, malformed burst capacity",
			[]string{"-maxDepth=3", "-shutdownTimeout=10s", "-requestInterval=500ms", "-burstCapacity=tbd", "https://a.com"},
			3, time.Second * 10, nil, true, time.Millisecond * 500, 0, "", "https://a.com"},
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

		if !item.errorExpected {

			if result.MaxDepth != item.expectedDepth {
				t.Errorf("%s: expected: %v, got: %v", item.name, item.expectedDepth, result.MaxDepth)
			}
			if result.ShutdownTimeout != item.expectedTimeout {
				t.Errorf("%s: expected: %v, got: %v", item.name, item.expectedTimeout, result.ShutdownTimeout)
			}

			if result.InitialURL != item.initialURL {
				t.Errorf("%s: initial url \"%s\"  mismatches the  expected one : \"%s\"",
					item.name, result.InitialURL, item.initialURL)
			}

			if result.RequestInterval != item.expectedRateLimitingInterval {
				t.Errorf("%s: initial rate-limiting interval \"%v\"  mismatches the  expected one : \"%v\"",
					item.name, result.RequestInterval, item.expectedRateLimitingInterval)
			}

			if result.BurstCapacity != item.expectedBurstCapacity {
				t.Errorf("%s: initial burst capacity \"%v\" mismatches the expected one; \"%v\"",
					item.name, result.BurstCapacity, item.expectedBurstCapacity)
			}

		}

		if item.errorExpected && item.errorType != nil && !errors.Is(err, item.errorType) {
			t.Errorf("%s: unexpected error: expected: \"%s\", got \"%s\"", item.name, item.errorType, err)
		}

	}

}
