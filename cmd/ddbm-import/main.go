// Command ddbm-import copies a legacy Elixir DDBM database into the Go
// schema. It is the cutover step: run it once against a copy of production,
// check the report, then run it against the real destination.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/importer"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "import failed:", err)
		os.Exit(1)
	}
}

func run() error {
	from := flag.String("from", "", "path to the legacy Elixir SQLite database (read-only)")
	to := flag.String("to", "", "path to the Go SQLite database; it is created and migrated if missing")
	guild := flag.String("guild", "", "Discord guild ID to attribute guild-less legacy rows to")
	resetHour := flag.Int("reset-hour", domain.DefaultResetHour, "UTC hour the economy day turns over, used to window imported token claims")
	dryRun := flag.Bool("dry-run", false, "read and validate without writing anything")
	flag.Parse()

	if *from == "" || *to == "" || *guild == "" {
		flag.Usage()
		return fmt.Errorf("-from, -to, and -guild are all required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := sqlite.Open(ctx, *to)
	if err != nil {
		return fmt.Errorf("open destination: %w", err)
	}
	defer store.Close()
	if err := store.SetResetHour(*resetHour); err != nil {
		return err
	}
	report, err := importer.Run(ctx, store, importer.Options{
		LegacyPath: *from, GuildID: *guild, ResetHour: *resetHour, DryRun: *dryRun,
	})
	if report != nil {
		fmt.Print(report)
	}
	return err
}
