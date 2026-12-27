package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"search-indexer/bootstrap"
	"search-indexer/config"
	"search-indexer/consumer"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			os.Exit(runHealthcheck())
		case "provision-consumer-group":
			os.Exit(runProvisionConsumerGroup())
		}
	}

	ctx, stop := shutdownContext()
	defer stop()

	if err := bootstrap.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

// shutdownContext ends when the process is asked to stop.
func shutdownContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// runHealthcheck performs a health check against the local HTTP server.
func runHealthcheck() int {
	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://127.0.0.1"+config.HTTPAddr+"/health", nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
		return 1
	}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
		return 1
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return 0
	}
	fmt.Fprintf(os.Stderr, "healthcheck failed: status %d\n", resp.StatusCode)
	return 1
}

// runProvisionConsumerGroup creates the Redis Streams consumer group that
// search-indexer expects. Groups are provisioned here (or via mq-hub
// CreateConsumerGroup / scripts/provision-consumer-group.sh), not ad hoc
// inside Consumer.Start (DECREE §8).
func runProvisionConsumerGroup() int {
	cfg, err := consumer.ConfigFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "provision-consumer-group: load consumer config: %v\n", err)
		return 1
	}
	opts, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "provision-consumer-group: parse redis url: %v\n", err)
		return 1
	}
	if cfg.RedisPassword != "" {
		opts.Password = cfg.RedisPassword
	}
	client := redis.NewClient(opts)
	defer func() { _ = client.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := consumer.ProvisionConsumerGroup(ctx, client, cfg.StreamKey, cfg.GroupName); err != nil {
		fmt.Fprintf(os.Stderr, "provision-consumer-group: %v\n", err)
		return 1
	}
	fmt.Printf("ok: stream=%s group=%s\n", cfg.StreamKey, cfg.GroupName)
	return 0
}
