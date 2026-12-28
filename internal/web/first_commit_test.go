package web_test

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// Start this tree makes a repository and then its first commit, with no word to the page. The page
// can ask between the two: it is told that there is no commit, and that nothing can be prepared.
// It asks again until a worker can start.
func TestACommitThatIsThereNow(t *testing.T) {
	t.Parallel()
	const noCommit = "This Git repository has no commit yet, and a worker starts from the last commit."
	rest := func(build web.Function) []web.Function {
		return []web.Function{{ID: "plan", Name: "Plan", Ready: true}, build,
			{ID: "review", Name: "Review", Why: "No worker has finished yet."}, {ID: "deliver", Name: "Deliver", Why: "No worker has finished yet."}}
	}
	var is kept[web.Function]
	is.set(web.Function{ID: "build", Name: "Build", Why: "This folder has no Git repository, and a worker needs one to work beside you.", Prepare: &web.Preparable{Button: "Prepare", Does: "Makes a Git repository."}})
	needs := newOutside().needs()
	needs.Work = web.WorkNeeds{
		Functions: func(context.Context) []web.Function { return rest(is.get()) },
		Runs:      func() ([]web.Run, error) { return nil, nil },
		Tasks:     func() ([]web.Task, error) { return nil, nil },
	}
	_, p := openWith(t, needs)
	p.shows("places.work.functions.1.ready", false)
	is.set(web.Function{ID: "build", Name: "Build", Why: noCommit})
	p.shows("places.work.functions.1.why", noCommit)
	is.set(web.Function{ID: "build", Name: "Build", Ready: true})
	p.shows("places.work.functions.1.ready", true)
}
