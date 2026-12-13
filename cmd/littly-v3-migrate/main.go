// Command littly-v3-migrate produces an offline dry-run migration report from
// a v2 state export. It never writes to either runtime.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

func main() {
	input := flag.String("state", "", "path to v2 state.json export")
	output := flag.String("out", "migration-report.json", "dry-run report path")
	flag.Parse()
	if *input == "" {
		fmt.Fprintln(os.Stderr, "-state is required")
		os.Exit(2)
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
