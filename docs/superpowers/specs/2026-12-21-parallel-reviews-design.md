# Parallel reviews: design

**Date:** 2026-12-21
**Status:** approved
**Branch:** `develop` (requested by the owner)

## Goal

Let the user start a review on one PR, move on and start more, with up to
three running at the same time. Today the app allows exactly one: `Enter` is
ignored while a review runs, and batch review (`B`) goes through bookmarks one
by one.

Non-goals: more than three at once, per-review model choice for batch runs,
reordering the queue.

Anti-goal: a review that silently runs with a different agent or model than
the one picked for it, or progress from one PR shown under another.

## Current state

- `Model` holds one run: `running`, `steps`, `lastReview`, `pipeCancel`.
- `progressMsg` has no PR URL. `cmd/prcheck` forwards pipeline events with
  `tui.ProgressFromEvent(e)`.
- The agent and model are process-wide (`claude.SelectAgent`,
  `claude.SelectModel`); `agentCommand` reads them when the CLI starts.
- `runBatch` runs bookmarks in sequence and keeps only the last result.

## Approaches

1. **One queue with a limit (picked).** Every review, single or batch, enters
   a FIFO queue. Up to N run; the rest wait. One code path, one place for the
   limit.
2. **Refuse the fourth review.** Less state, but the user has to come back and
   retry, and batch review would need its own scheduler anyway.
3. **Parallel batch only.** Smallest change, but it does not let the user
   start reviews by hand while another runs.

## Design

### Agent and model per run (`internal/claude`)

`claude.PinSelection(ctx) context.Context` stores the agent and model selected
at that moment in the context. `agentCommand` and the names in exec errors read
the pinned values when present and the globals otherwise. The usage line in the
footer shows whatever was metered in the session, whichever agent is selected.
On cancel the agent's whole process group is killed, since an agent CLI can be a
wrapper script around the real process.
A queued review therefore runs with what was selected when it was queued.

### Run state per PR (`internal/tui`)

```go
type reviewRun struct {
	url      string
	ctx      context.Context // carries the pinned agent and model
	cancel   context.CancelFunc
	running  bool            // false while queued
	canceled bool            // cancel requested, process still winding down
	steps    []stepRec
}

runs        map[string]*reviewRun     // queued or running, by PR URL
queue       []string                  // waiting URLs, oldest first
results     map[string]*reviewDoneMsg // finished and not yet dismissed
maxParallel int                       // 1..3
```

- `progressMsg` gains `url`; `ProgressFromEvent(url, e)`.
- `enqueue(url, ctx)` adds a run; `startQueued()` starts waiting runs while
  fewer than `maxParallel` are running. It is called after every enqueue and
  every `reviewDoneMsg`.
- A PR that already has a run is not queued twice.

### Keys

- `Enter` opens the model picker as before, also while other reviews run.
  Confirming queues the review.
- `B` queues every bookmark that has no run yet, with the current agent and
  model. Every result is kept, not only the last.
- `q` on a PR with a run cancels that run. A queued run is removed at once; a
  running one is marked canceled and frees its slot when the process ends. Its
  error is not stored as a result.
- `q` on a PR without a run, while other reviews run, asks for a second `q`
  before quitting, because quitting cancels them all.
- `X` cancels every queued and running review. It is the way to stop a batch as
  a whole, or a review whose PR is no longer in the visible list.
- `Esc` in the result view dismisses that PR's result, as before. `j`/`k` scroll
  the result and move to the neighbouring PR at either end, so walking past a
  result does not require dismissing it.

### What the user sees

- List gutter, second column, first match wins: spinner (running), `⧗`
  (queued), red `!` (failed result), `✓` (result ready), then `★` and `✓` as
  before.
- A footer line while anything is active: `reviews: 2 running · 1 queued`.
- The right pane follows the cursor: progress for a running PR, a waiting note
  for a queued one, the result for a finished one, detail otherwise.
- A status message when a review of a PR other than the cursor's finishes.

### Limit

`parallel` in the JSON config file, overridden by `PRCHECK_PARALLEL`; default
3, clamped to 1..3. With 1 the app behaves as before, plus the queue.

## Left to the builder

Helper names, exact wording of status messages, test layout.
