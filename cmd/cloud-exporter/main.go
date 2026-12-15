package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/1551462073/cloud-exporter/internal/app"
)

func run(args []string) error {
	flags := flag.NewFlagSet("cloud-exporter", flag.ContinueOnError)
	config := flags.String("config", "", "optional bootstrap TOML (defaults to config.toml if present)")
	admin := flags.String("admin-listen", "127.0.0.1:9109", "loopback web console address; empty disables it")
	once := flags.Bool("once", false, "collect once and flush available output batches")
	account := flags.String("account", "", "configured account alias for a single-product run")
	product := flags.String("product", "", "provider product identifier for a single-product run")
	from := flags.String("from", "", "backfill start, inclusive (RFC3339 with time zone)")
	to := flags.String("to", "", "backfill end, exclusive (RFC3339 with time zone)")
	check := flags.Bool("check-config", false, "validate configuration and exit")
	replay := flags.Int64("replay", 0, "reconvert an archived data request by ID")
	retry := flags.Int64("retry-batch", 0, "resume a rejected remote write batch by ID")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	specified := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { specified[f.Name] = true })
	if specified["replay"] && *replay <= 0 || specified["retry-batch"] && *retry <= 0 {
		return errors.New("--replay and --retry-batch require a positive ID")
	}
	modes := 0
	for _, selected := range []bool{*check, *once, *replay > 0, *retry > 0} {
		if selected {
			modes++
		}
	}
	if modes > 1 {
		return errors.New("choose one of --once, --check-config, --replay or --retry-batch")
	}
	scoped := specified["account"] || specified["product"]
	history := specified["from"] || specified["to"]
	var start, end time.Time
	if history {
		if !scoped || *from == "" || *to == "" {
			return errors.New("--from and --to require --once, --account and --product")
		}
		var err error
		if start, err = time.Parse(time.RFC3339, *from); err != nil {
			return fmt.Errorf("--from: %w", err)
		}
		if end, err = time.Parse(time.RFC3339, *to); err != nil {
			return fmt.Errorf("--to: %w", err)
		}
	}
	if scoped && (!*once || *account == "" || *product == "") {
		return errors.New("--account and --product require --once together")
	}
	if *check {
		_, e := app.ReadConfig(*config)
		return e
	}
	a, e := app.New(*config)
	if e != nil {
		return e
	}
	defer a.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *replay != 0 {
		n, e := a.Replay(ctx, *replay)
		if e == nil {
			fmt.Printf("replayed %d observations\n", n)
		}
		return e
	}
	if *retry != 0 {
		return a.RetryBatch(*retry)
	}
	if *once {
		if history {
			result, err := a.BackfillProduct(ctx, *account, *product, start, end)
			printErr := json.NewEncoder(os.Stdout).Encode(result)
			if err != nil {
				return errors.Join(err, printErr)
			}
			return errors.Join(printErr, a.DrainOnce(ctx), a.Clean())
		}
		if scoped {
			result, err := a.OnceProduct(ctx, *account, *product)
			printErr := json.NewEncoder(os.Stdout).Encode(result)
			if err != nil {
				return errors.Join(err, printErr)
			}
			return errors.Join(printErr, a.DrainOnce(ctx), a.Clean())
		}
		return errors.Join(a.Once(ctx), a.DrainOnce(ctx), a.Clean())
	}
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	return a.Run(ctx, hup, *admin)
}

func main() {
	if e := run(os.Args[1:]); e != nil && !errors.Is(e, flag.ErrHelp) {
		log.Print(e)
		os.Exit(1)
	}
}
