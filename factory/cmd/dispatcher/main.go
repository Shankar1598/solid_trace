package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/nomadrunner"
)

var Version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(command(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))
}

func command(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader,
	stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "version" {
		fmt.Fprintln(stdout, Version)
		return 0
	}
	if len(args) > 0 && args[0] == "accounts" {
		return dispatcher.AccountsCommand(args[1:], getenv, time.Now, stdin, stdout, stderr)
	}
	return run(ctx, args, getenv, stderr)
}

func run(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer) int {
	flags := flag.NewFlagSet("dispatcher", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configFile := flags.String("config", getenv(dispatcher.EnvConfigFile),
		"the operator configuration file (NAME=value lines); the environment wins over it")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	fail := func(err error) int {
		fmt.Fprintf(stderr, "dispatcher: %v\n", err)
		return 1
	}

	config, err := dispatcher.LoadConfig(*configFile, getenv)
	if err != nil {
		return fail(err)
	}
	options := dispatcher.Options{Log: log, Version: Version}
	if config.NomadAddress != "" {
		runner, err := nomadrunner.New(nomadrunner.FromConfig(config, log))
		if err != nil {
			return fail(err)
		}
		defer runner.Close()
		options.Runner = runner
	}
	d, err := dispatcher.Open(config, options)
	if err != nil {
		return fail(err)
	}
	defer d.Close()

	listener, err := net.Listen("tcp", config.Listen)
	if err != nil {
		return fail(fmt.Errorf("listen on %s (%s): %w", config.Listen, dispatcher.EnvListen, err))
	}
	servers := []*http.Server{}
	if config.WebhookListen != "" {
		webhooks, err := net.Listen("tcp", config.WebhookListen)
		if err != nil {
			listener.Close()
			return fail(fmt.Errorf("listen on %s (%s): %w", config.WebhookListen, dispatcher.EnvWebhookListen, err))
		}
		server := &http.Server{Handler: d.WebhookHandler(), ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute,
			MaxHeaderBytes: 64 << 10}
		servers = append(servers, server)
		go server.Serve(webhooks)
		log.Info("the Dispatcher serves the webhook listener", "address", webhooks.Addr().String(),
			"public_url", config.WebhookURL)
	}
	log.Info("the Dispatcher serves the private listener", "address", listener.Addr().String())
	failed := d.Serve(ctx, listener)
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, server := range servers {
		if err := server.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) && failed == nil {
			failed = err
		}
	}
	if failed != nil {
		return fail(failed)
	}
	return 0
}
