package earlier

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const stateName = "state.db"

// saved is what the old state file says.
type saved struct {
	mode    string
	runs    []Run
	built   []Built
	planned []Planned
	reads   []read
	notes   []string

	failed error // which folders the user forbade to read is not known
}

// read is a decision of the user whether Marshal may read a folder.
type read struct {
	folder  string
	allowed bool
}

// state reads the old state file. Without one everything is empty.
func (r Reader) state() saved {
	var s saved
	err := readBase(r.path(stateName), func(db *sql.DB) error {
		s = saved{}
		part := func(table string, read func(*sql.DB) error) error {
			there, err := hasTable(db, table)
			if err == nil && there {
				err = read(db)
			}
			return err
		}
		// What can be read counts, also when another part is damaged.
		mode, runs := part("marshal_settings", s.readMode), part("marshal_runs", s.readRuns)
		if mode != nil || runs != nil {
			s.notes = append(s.notes, stateLeftOut)
		}
		s.failed = part("operator_read_grants", s.readReads)
		return nil
	})
	if missing(err) {
		return saved{}
	}
	if err != nil {
		return saved{failed: err, notes: []string{stateLeftOut}}
	}
	return s
}

const stateLeftOut = "The mode or the runs saved by an earlier Marshal could not be read and were left out."

type savedMode struct {
	WorkMode string `json:"work_mode"`
}

// settingsOf returns the saved settings of the project, "" when there are none.
func settingsOf(db *sql.DB) (data string, err error) {
	// Every released version uses this one name; another one can only be older.
	err = db.QueryRow(`SELECT data_json FROM marshal_settings
		ORDER BY project_id = 'PROJECT-local' DESC, rowid DESC LIMIT 1`).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return data, err
}

func (s *saved) readMode(db *sql.DB) error {
	data, err := settingsOf(db)
	if err != nil || data == "" {
		return err
	}
	var set savedMode
	if json.Unmarshal([]byte(data), &set) != nil || !slices.Contains([]string{"", "manual", "auto"}, set.WorkMode) {
		s.notes = append(s.notes, "The mode saved by an earlier Marshal could not be understood and was left out.")
		return nil
	}
	s.mode = set.WorkMode
	return nil
}

func (s *saved) readRuns(db *sql.DB) error {
	plans, err := readPlans(db)
	if err != nil {
		return err
	}
	unclear := false
	err = each(db, func(scan func(...any) error) error {
		var id, data string
		if err := scan(&id, &data); err != nil {
			return err
		}
		var run struct {
			State            string
			Settings         savedMode
			PlanID           string
			PlanVersion      int64
			ArtifactRevision int64
			GoalBinding      string
			Tasks            []savedTask
		}
		if json.Unmarshal([]byte(data), &run) != nil || run.State == "" {
			unclear = true
			return nil
		}
		manual := run.Settings.WorkMode == "manual" // without a mode it is from before there were two: Auto
		// An Auto draft whose plan was replaced was never going to run. A Manual one could
		// be built as long as its plan was not cancelled, also beside a newer plan.
		of := plan{run.PlanID, run.PlanVersion}
		if run.State == "closed" || run.State == "drafting" && (manual && plans.cancelled[of] || !manual && !plans.ready[of]) {
			return nil
		}
		if manual || run.State == "drafting" { // what an Auto run began with is only on its own branches
			for _, t := range run.Tasks {
				s.sort(id, t)
			}
		}
		if manual {
			return nil
		}
		found := Run{ID: id, Goal: title(run.GoalBinding)}
		prefix := "marshal/"
		in, all := 0, 0
		for _, t := range run.Tasks {
			switch t.State {
			case "merged":
				in, all = in+1, all+1
			case "cancelled":
			default:
				all++
			}
			if t.Branch != "" && !slices.Contains(found.Branches, t.Branch) {
				found.Branches = append(found.Branches, t.Branch)
			}
			if strings.HasPrefix(t.Branch, "marshal-extreme/") { // what the first versions wrote
				prefix = "marshal-extreme/"
			}
		}
		// Where the finished tasks were put together. The name is not saved.
		joined := prefix + id + "/integration"
		if run.ArtifactRevision > 0 {
			joined = fmt.Sprintf("%s%s/r%d/integration", prefix, id, run.ArtifactRevision)
		}
		found.Branches = append(found.Branches, joined)
		if in > 0 {
			found.Joined, found.Whole = joined, in == all
		}
		s.runs = append(s.runs, found)
		return nil
	}, "SELECT run_id, data_json FROM marshal_runs ORDER BY rowid")
	if unclear {
		s.notes = append(s.notes, "A run saved by an earlier Marshal could not be understood and was left out.")
	}
	return err
}

type savedTask struct {
	Branch, State, Title, PlanTaskID, ResultCommit string
	Instructions, ExpectedOutput                   string
	Criteria, DependsOn, Files                     []string
}

// sort puts a task with those that are finished or with those that are only planned.
func (s *saved) sort(run string, t savedTask) {
	name := title(cmp.Or(t.Title, t.PlanTaskID, t.Branch))
	switch {
	case t.State == "merged" || t.State == "cancelled":
	case t.ResultCommit == "":
		p := Planned{ID: run + "/" + t.PlanTaskID, Title: name, Do: t.Instructions, Done: strings.Join(t.Criteria, "\n"), Files: t.Files}
		p.Done = cmp.Or(p.Done, t.ExpectedOutput)
		for _, id := range t.DependsOn {
			p.After = append(p.After, run+"/"+id)
		}
		s.planned = append(s.planned, p)
	case t.Branch != "" && (t.State == "handed_in" || t.State == "accepted"):
		s.built = append(s.built, Built{name, t.Branch, t.ResultCommit})
	}
}

type plan struct {
	id      string
	version int64
}

type plans struct {
	ready     map[plan]bool // an Auto draft can still be started from it
	cancelled map[plan]bool
}

func readPlans(db *sql.DB) (plans, error) {
	all := plans{map[plan]bool{}, map[plan]bool{}}
	for _, table := range []string{"execution_plans", "execution_plan_active"} {
		if there, err := hasTable(db, table); err != nil || !there {
			return all, err
		}
	}
	return all, each(db, func(scan func(...any) error) error {
		var p plan
		var state string
		var active bool
		err := scan(&p.id, &p.version, &state, &active)
		all.ready[p] = state == "READY" && active
		all.cancelled[p] = state == "CANCELLED"
		return err
	}, `SELECT p.plan_id, p.version, p.state, a.plan_id IS NOT NULL FROM execution_plans p LEFT JOIN execution_plan_active a
		ON a.project_id = p.project_id AND a.plan_id = p.plan_id AND a.version = p.version`)
}

func (s *saved) readReads(db *sql.DB) error {
	return each(db, func(scan func(...any) error) error {
		var one read
		err := scan(&one.folder, &one.allowed)
		s.reads = append(s.reads, one)
		return err
	}, "SELECT folder, allowed FROM operator_read_grants")
}

// refused reports whether the user forbade the earlier Marshal to read a path.
// The decision about the nearest folder counts, and without one it did read.
func (s saved) refused(path string) bool {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	no, nearest := false, -1
	for _, d := range s.reads {
		if within(d.folder, path) && (len(d.folder) > nearest || len(d.folder) == nearest && !d.allowed) {
			no, nearest = !d.allowed, len(d.folder)
		}
	}
	return no
}

func within(folder, path string) bool {
	if runtime.GOOS == "darwin" {
		folder, path = strings.ToLower(folder), strings.ToLower(path)
	}
	rel, err := filepath.Rel(folder, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
