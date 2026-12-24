package work

import "context"

// Functions is the list a window shows under Functions. Each stands alone: none
// waits for another one, only for what it works on.
func (h *Head) Functions(ctx context.Context) []Function {
	plan := Function{ID: "plan", Name: "Plan", Does: "Splits an order into a short list of tasks.", Ready: true}
	build := Function{ID: "build", Name: "Build", Does: "Gives a task to a worker, who works beside you on its own branch.", Ready: true}
	review := Function{ID: "review", Name: "Review", Does: "Lets a fresh pair of eyes look at a worker's changes."}
	deliver := Function{ID: "deliver", Name: "Deliver", Does: "Shows a worker's changes and merges them into your branch."}
	if _, err := h.workers.Look(ctx, h.needs.Folder); err != nil {
		build.Ready, build.Why = false, err.Error()
	}
	why := "No worker has finished yet."
	open := false
	runs, err := h.Runs()
	if err != nil {
		why = err.Error()
	}
	for _, r := range runs {
		if r.State != Running && r.Branch != "" {
			review.Ready = true
			if r.State != RunAccepted {
				deliver.Ready = true
			}
		}
		open = open || r.State == Running
	}
	if open {
		why = "The worker is still running."
	}
	if !review.Ready {
		review.Why = why
	}
	if !deliver.Ready {
		deliver.Why = why
		if review.Ready {
			deliver.Why = "All finished work is already in your branch."
		}
	}
	return []Function{plan, build, review, deliver}
}
