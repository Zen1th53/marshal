package usage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

// CodexAppServerEvery is the shortest time between two app-server reads of
// one Codex home, across every Marshal process.
const CodexAppServerEvery = 5 * time.Minute

// ErrCodexLimitsBusy is returned when another read of the same Codex home is
// running, in this process or another; no second read is started.
var ErrCodexLimitsBusy = errors.New("Another Marshal process is reading this Codex home's limits")

// codexFetch and codexLimitsDir are replaced in tests, so no test runs codex
// or writes the user's cache.
var (
	codexFetch     = fetchCodexRateLimits
	codexLimitsDir = func() (string, error) {
		dir, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "marshal", "codex-limits"), nil
	}
)

// codexLimitsRecord is the last app-server read of one Codex home, shared by
// every Marshal process through the user cache. It holds the figures, the
// plan the server named as its raw value ("team") and when they were read,
// never the server's raw answer, any account id, email or token.
type codexLimitsRecord struct {
	Home      string    `json:"home"`
	AttemptAt time.Time `json:"attemptAt"`
	Err       string    `json:"err,omitempty"`
	AsOf      time.Time `json:"asOf"`
	Windows   []Window  `json:"windows,omitempty"`
	Plan      string    `json:"plan,omitempty"`
}

// ReadCodexLimits is Codex's quota for codexHome without starting anything:
// the newest of the session log Codex writes as it runs and the last
// app-server read any Marshal process cached for that home. An empty
// codexHome is the CLI's default home.
//
// Its Plan is the newest-dated of the plan the app-server named, the one
// the newest session log report names and the id_token's (dated by
// last_refresh, and only while its subscription is active), whichever
// source gave the figures. Its Email is the home's sign-in, masked. Account
// and Label are left to the caller: never the home's path.
func ReadCodexLimits(now time.Time, codexHome string) Quota {
	home, err := codexHomeDir(codexHome)
	if err != nil {
		return Quota{Provider: "codex", ReadAt: now, Reason: ReasonNoFile, Err: err.Error()}
	}
	q := readCodex(now, filepath.Join(home, "sessions"))
	q.ReadAt = now
	rollout := planCand{q.Plan, q.PlanAsOf}
	var server planCand
	if rec, ok := loadCodexLimits(home); ok {
		cached := rec.quota(now)
		server = planCand{cached.Plan, cached.PlanAsOf}
		if cached.Known && (!q.Known || cached.AsOf.After(q.AsOf)) {
			cached.ReadAt, cached.Model = now, q.Model
			q = cached
		}
	}
	acct := readCodexAccount(home)
	token := planCand{acct.Plan, acct.PlanAt}
	if !acct.ActiveUntil.IsZero() && !acct.ActiveUntil.After(now) {
		// The subscription the token names has ended: its plan is no
		// longer current, and no older source's is either.
		token.plan = ""
	}
	raw, at := pickPlan(server, rollout, token)
	q.Plan, q.PlanAsOf, q.Email = PlanLabel("codex", raw), at, acct.Email
	if q.Plan == "" {
		q.PlanAsOf = time.Time{}
	}
	return q
}

// RefreshCodexLimits reads codexHome's limits from `codex app-server` and
// caches them for every Marshal process, unless a read of that home was
// started less than CodexAppServerEvery ago (it then does nothing) or one is
// running now (ErrCodexLimitsBusy). The attempt is recorded before the
// server starts, so a failing home is not retried sooner either.
// MARSHAL_NO_USAGE_PROBES turns it off.
func RefreshCodexLimits(ctx context.Context, codexHome string, now time.Time) error {
	if os.Getenv("MARSHAL_NO_USAGE_PROBES") != "" {
		return nil
	}
	home, err := codexHomeDir(codexHome)
	if err != nil {
		return err
	}
	path, err := codexLimitsFile(home)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return ErrCodexLimitsBusy
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	rec, _ := loadCodexLimits(home)
	if since := now.Sub(rec.AttemptAt); !rec.AttemptAt.IsZero() && since >= 0 && since < CodexAppServerEvery {
		return nil
	}
	rec.Home, rec.AttemptAt = home, now
	if err := saveCodexLimits(path, rec); err != nil {
		return err
	}
	result, err := codexFetch(ctx, home)
	if err != nil {
		rec.Err = err.Error()
	} else {
		rec.Err, rec.AsOf = "", now
		rec.Windows, _, _ = result.windows(now)
		rec.Plan = result.plan()
	}
	if saveErr := saveCodexLimits(path, rec); err == nil {
		err = saveErr
	}
	return err
}

// quota is the record as a Codex quota at now: a window that has reset by
// now is blank, as the readers leave it.
func (r codexLimitsRecord) quota(now time.Time) Quota {
	q := Quota{Provider: "codex", From: "codex app-server", AsOf: r.AsOf, Reason: ReasonNotReported}
	if r.Plan != "" && !r.AsOf.IsZero() {
		q.Plan, q.PlanAsOf = r.Plan, r.AsOf
	}
	for _, w := range r.Windows {
		if !w.ResetsAt.After(now) {
			w.LeftPercent, w.ResetsAt = 0, time.Time{}
		}
		q.Windows = append(q.Windows, w)
		q.Known = q.Known || w.Known()
	}
	if q.Known {
		q.Reason = ""
		q.Stale = now.Sub(r.AsOf) >= FreshFor
	}
	return q
}

// codexLimitsFile is where home's record is kept: one file per home, named
// by a digest of its path, in a 0700 folder of the user cache.
func codexLimitsFile(home string) (string, error) {
	dir, err := codexLimitsDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(home))
	return filepath.Join(dir, hex.EncodeToString(sum[:16])+".json"), nil
}

func loadCodexLimits(home string) (codexLimitsRecord, bool) {
	path, err := codexLimitsFile(home)
	if err != nil {
		return codexLimitsRecord{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return codexLimitsRecord{}, false
	}
	var rec codexLimitsRecord
	if json.Unmarshal(data, &rec) != nil || rec.Home != home {
		return codexLimitsRecord{}, false
	}
	rec.Windows = slices.Clone(rec.Windows)
	return rec, true
}

// saveCodexLimits replaces the record whole, so a reader never sees half of
// one.
func saveCodexLimits(path string, rec codexLimitsRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".codex-limits-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
