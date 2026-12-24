package host

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/tasks"
)

const (
	envTaskMaxConcurrency = "MOTE_TASK_MAX_CONCURRENCY"
	envTaskMaxQueued      = "MOTE_TASK_MAX_QUEUED"
	maxTaskConcurrency    = 128
	maxTaskQueued         = 4096
)

// taskPoolOptionsFromEnv reads optional positive-integer overrides for the
// Host task pool. Empty or unset values use the tasks package defaults
// (8 concurrent tasks, 64 queued). Invalid values are configuration errors.
func taskPoolOptionsFromEnv(lookup func(string) (string, bool)) (tasks.Options, error) {
	read := func(name string, max int) (int, error) {
		raw, ok := lookup(name)
		if !ok || strings.TrimSpace(raw) == "" {
			return 0, nil
		}
		value := strings.TrimSpace(raw)
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > max {
			return 0, fmt.Errorf("invalid %s=%q: must be an integer between 1 and %d", name, raw, max)
		}
		return n, nil
	}
	concurrency, err := read(envTaskMaxConcurrency, maxTaskConcurrency)
	if err != nil {
		return tasks.Options{}, err
	}
	queued, err := read(envTaskMaxQueued, maxTaskQueued)
	if err != nil {
		return tasks.Options{}, err
	}
	return tasks.Options{MaxConcurrent: concurrency, MaxQueued: queued}, nil
}

func taskPoolOptionsFromOS() (tasks.Options, error) {
	return taskPoolOptionsFromEnv(os.LookupEnv)
}

// shutdownTaskPool cancels every queued and running background task. It is
// called on Host shutdown (and when the Host is locked) so no work outlives
// the Host. The wait is bounded so a tool ignoring cancellation cannot hang
// shutdown forever.
func (a *api) shutdownTaskPool() {
	if a != nil && a.pool != nil {
		a.pool.Shutdown(2 * time.Second)
	}
}
