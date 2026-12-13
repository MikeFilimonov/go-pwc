package config

import (
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"
)

type Config struct {
	MaxDepth        int
	InitialURL      string
	ShutdownTimeout time.Duration
	RequestInterval time.Duration
	BurstCapacity   int
}

const (
	defaultMaxDepth            int           = 5
	defaultShutdownTimeout     time.Duration = 10 * time.Second
	defaultRateLimitingTimeout time.Duration = 200 * time.Millisecond
	defaultBurstCapacity       int           = 1
)

func Load(args []string, output io.Writer) (*Config, error) {

	set := flag.NewFlagSet("pwc", flag.ContinueOnError)

	maxDepthHelp := "parallel web crawler max depth (default: 5)"
	timeoutHelp := "time allowed for active requests to finish after stopping, before cancellation (default: 10s)"
	rateLimiterHelp := "the pace of starting page loads(default: 200ms)"
	burstCapacityHelp := "max number of pages loaded simultaneously(default: 1) "

	maxDepth := defaultMaxDepth
	shutdownTimeout := defaultShutdownTimeout
	rateLimitingTimeout := defaultRateLimitingTimeout
	burstCapacity := defaultBurstCapacity

	set.SetOutput(output)

	flags := []struct {
		name        string
		description string
		callback    func(string) error
	}{
		{"maxDepth", maxDepthHelp, handleFlag(&maxDepth, strconv.Atoi,
			func(input int) bool { return input > 0 }, "maxDepth should be positive")},
		{"shutdownTimeout", timeoutHelp, handleFlag(&shutdownTimeout, time.ParseDuration,
			func(input time.Duration) bool { return input >= time.Second*0 },
			"please, use a non-negative graceful shutdown duration period")},
		{"requestInterval", rateLimiterHelp, handleFlag(&rateLimitingTimeout, time.ParseDuration,
			func(input time.Duration) bool {
				return input > time.Second*0
			}, "please, use a positive rate-limiting interval")},
		{"burstCapacity", burstCapacityHelp, handleFlag(&burstCapacity, strconv.Atoi,
			func(input int) bool { return input > 0 }, "please, use a positive burst capacity size")},
	}

	for _, v := range flags {
		set.Func(v.name, v.description, v.callback)
	}

	set.Usage = func() {

		fmt.Fprintln(output, "run -h to get help")
		set.PrintDefaults()

	}
	if err := set.Parse(args); err != nil {
		return nil, err
	}

	// no url
	if set.NArg() == 0 {

		description := "please, provide the initial URL to start processing"
		fmt.Fprintln(output, description)
		set.Usage()
		return nil, fmt.Errorf("%s", description)
	}

	config := Config{
		InitialURL:      set.Arg(0),
		MaxDepth:        maxDepth,
		ShutdownTimeout: shutdownTimeout,
		RequestInterval: rateLimitingTimeout,
		BurstCapacity:   burstCapacity,
	}

	return &config, nil
}

func handleFlag[T any](result *T, parse func(string) (T, error),
	isValid func(T) bool, help string) func(string) error {

	return func(input string) error {

		parsedValue, err := parse(input)
		if err != nil {
			return err
		}

		if !isValid(parsedValue) {
			return fmt.Errorf("%s: %v", help, parsedValue)
		}

		*result = parsedValue
		return nil

	}

}
