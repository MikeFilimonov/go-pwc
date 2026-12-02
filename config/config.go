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
	defaultMaxDepth        int           = 5
	defaultShutdownTimeout time.Duration = 10 * time.Second
	defaultRequestInterval time.Duration = 200 * time.Millisecond
	defaultBurstCapacity   int           = 1
)

func Load(args []string, output io.Writer) (*Config, error) {

	set := flag.NewFlagSet("pwc", flag.ContinueOnError)

	maxDepthHelp := "parallel web crawler max depth (5, by default)"
	timeoutHelp := "Time allowed for active requests to finish after stopping, before cancellation"

	maxDepth := defaultMaxDepth
	shutdownTimeout := defaultShutdownTimeout
	set.SetOutput(output)

	set.Func("maxDepth", maxDepthHelp, func(value string) error {

		result, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		if result <= 0 {
			return fmt.Errorf("please, use a positive number instead")
		}
		maxDepth = result

		return nil

	})

	set.Func("shutdownTimeout", timeoutHelp, func(value string) error {

		result, err := time.ParseDuration(value)
		if err != nil {
			return err
		}

		if result < time.Second*0 {
			return fmt.Errorf("please, use a non-negative graceful shutdown duration period")
		}

		shutdownTimeout = result
		return nil

	})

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
		RequestInterval: defaultRequestInterval,
		BurstCapacity:   defaultBurstCapacity,
	}

	return &config, nil
}
