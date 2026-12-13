// Command littly-v3-migrate produces an offline dry-run migration report from
// a v2 state export. It never writes to either runtime.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/felinics/memoh/internal/littly/kernel"
	"github.com/felinics/memoh/internal/littly/memory"
	"github.com/felinics/memoh/internal/littly/migration"
	"github.com/felinics/memoh/internal/littly/social"
	"github.com/felinics/memoh/internal/littly/store"
	"path/filepath"
)

func main() {
	input := flag.String("state", "", "path to v2 state.json export")
	output := flag.String("out", "migration-report.json", "dry-run report path")
	apply := flag.Bool("apply", false, "apply importable evidence to a v3 data directory")
	dataDir := flag.String("data", ".littly-v3", "v3 data directory used with -apply")
	flag.Parse()
	if *input == "" {
		fmt.Fprintln(os.Stderr, "-state is required")
		os.Exit(2)
	}

	if *apply {
		raw, err := os.ReadFile(*input)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read state: %v\n", err)
			os.Exit(1)
		}
		var state store.State
		if err := json.Unmarshal(raw, &state); err != nil {
			fmt.Fprintf(os.Stderr, "decode state: %v\n", err)
			os.Exit(1)
		}
		events, err := store.OpenSQLiteEventStore(filepath.Join(*dataDir, "events.db"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "open v3 events: %v\n", err)
			os.Exit(1)
		}
		defer events.Close()
		projections, err := memory.OpenSQLiteProjectionStore(filepath.Join(*dataDir, "memory.db"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "open v3 memory: %v\n", err)
			os.Exit(1)
		}
		defer projections.Close()
		socialStore, err := social.OpenSQLiteStore(filepath.Join(*dataDir, "social.db"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "open v3 social: %v\n", err)
			os.Exit(1)
		}
		defer socialStore.Close()
		result, err := migration.ImportV2State(context.Background(), state, events, projections, socialStore, kernel.RealClock{})
		if err != nil {
			fmt.Fprintf(os.Stderr, "apply migration: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("applied: events=%d memories=%d diaries=%d people=%d bindings=%d contract=%s\n", result.ImportedEvents, result.ImportedMemories, result.ImportedDiaries, result.ImportedPeople, result.ImportedBindings, result.WorkContract.ID)
		return
	}
	plan, err := store.AnalyzeV2StateFile(*input, time.Now().UTC())
	if err != nil {
		fmt.Fprintf(os.Stderr, "analyze: %v\n", err)
		os.Exit(1)
	}
	raw, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "encode report: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*output, raw, 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "write report: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("dry-run report: %s\n", *output)
	fmt.Printf("messages planned=%d skipped=%d memories import=%d review=%d drop=%d diaries=%d\n",
		plan.Report.MessageEventsPlanned, plan.Report.MessagesSkipped,
		plan.Report.MemoriesPlanned, plan.Report.MemoriesNeedReview, plan.Report.MemoriesDropped,
		plan.Report.DiariesPlanned)
}
