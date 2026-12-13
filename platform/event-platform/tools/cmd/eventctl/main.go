package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/antu58/paico/platform/event-platform/tools/internal/platform"
	"github.com/nats-io/nats.go"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: eventctl validate|render|apply --manifest FILE [--output FILE] [--update]")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	path := f.String("manifest", os.Getenv("EVENT_PLATFORM_MANIFEST"), "project-owned JSON manifest")
	output := f.String("output", "", "rendered broker config (contains credentials)")
	update := f.Bool("update", false, "explicitly apply compatible configuration changes")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	if args[0] != "validate" && args[0] != "render" && args[0] != "apply" {
		return fmt.Errorf("unknown command %q", args[0])
	}
	m, err := platform.Load(*path)
	if err != nil {
		return err
	}
	switch args[0] {
	case "validate":
		fmt.Println("manifest valid")
	case "render":
		if *output == "" || *output == "-" {
			return fmt.Errorf("render requires an output file; credentials are not printed")
		}
		data, e := platform.Render(m, os.Getenv)
		if e != nil {
			return e
		}
		f, e := os.OpenFile(*output, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
		if e != nil {
			return e
		}
		defer f.Close()
		if e = f.Chmod(0600); e != nil {
			return e
		}
		if _, e = f.Write(append(data, '\n')); e != nil {
			return e
		}
		if e = f.Sync(); e != nil {
			return e
		}
		fmt.Println("broker configuration rendered")
	case "apply":
		url := os.Getenv("NATS_ADMIN_URL")
		if url == "" {
			return fmt.Errorf("NATS_ADMIN_URL is required")
		}
		opts := []nats.Option{nats.Name("event-platform-provision"), nats.CustomInboxPrefix("_INBOX." + m.Admin.Name), nats.Timeout(5 * time.Second)}
		if ca := os.Getenv("NATS_CA_FILE"); ca != "" {
			opts = append(opts, nats.RootCAs(ca))
		}
		nc, e := nats.Connect(url, opts...)
		if e != nil {
			return fmt.Errorf("connect broker: %w", e)
		}
		defer nc.Close()
		js, e := nc.JetStream(nats.MaxWait(5 * time.Second))
		if e != nil {
			return e
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		operations, e := platform.Apply(ctx, js, m, *update)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"status": "applied", "operations": operations})
	}
	return nil
}
