package tui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// decisionOldWorkers asks what to do with the records that ended workers left
// behind. Marshal removes none of them by itself, whatever their age.
const decisionOldWorkers = "old-workers"

// Its choices have their own ids. Read as a yes or no, "show the list" would
// be an answer.
const (
	oldWorkersRemove = "old-workers.remove"
	oldWorkersKeep   = "old-workers.keep"
	oldWorkersList   = "old-workers.list"
)

// oldWorkersEvery is how often a Marshal that stays open looks again.
const oldWorkersEvery = 24 * time.Hour

// maxOldWorkerLines bounds the list on the card.
const maxOldWorkerLines = 40

var errOldWorkersChanged = errors.New("the old worker records changed; look at the card again")

// oldWorkersAsk is what the card shows. The list is read once per start, off
// the paint path, so that a run that closes brings no question with it, once
// more when the disk gets nearly full, and once a day, because Marshal can stay
// open for weeks.
type oldWorkersAsk struct {
	read    bool
	at      time.Time  // of the last read
	busy    bool       // a read or a removal is going on
	disk    diskPeriod // as of the last read
	listed  bool       // the owner opened the list
	low     bool       // asked because the disk is nearly full
	entries []app.OldWorkerRecords
}

// oldWorkersNow is the open question. The first call starts the read.
func (w *Workspace) oldWorkersNow() (v2Decision, bool) {
	w.mu.RLock()
	runtime := w.runtime
	w.mu.RUnlock()
	s := w.v2CardState()
	s.mu.Lock()
	ask := &s.oldWorkers
	entries, listed, low := ask.entries, ask.listed, ask.low
	first, was := !ask.read || !ask.at.IsZero() && time.Since(ask.at) >= oldWorkersEvery, ask.disk
	disk, total := w.diskPeriodNow(was)
	start := (first || disk != was) && !ask.busy && runtime != nil && runtime.IsLifecycleOwner()
	if start {
		ask.read, ask.at, ask.busy, ask.disk = true, time.Now(), true, disk
	}
	s.mu.Unlock()
	if start {
		w.startBackground(context.Background(), func(ctx context.Context) {
			defer w.oldWorkersIdle()
			if disk == diskFine && disk != was {
				if err := runtime.EndLowDiskPeriod(ctx); err != nil {
					w.logTUIError("end the low-disk period", err)
				}
			}
			onLow := disk == diskLow && runtime.WorkerRecordsOnDisk(total)
			// A disk that is fine again takes back only the card it raised.
			if first || onLow || low && len(entries) > 0 {
				w.readOldWorkersFor(ctx, runtime, onLow)
			}
		})
	}
	if len(entries) == 0 {
		return v2Decision{}, false
	}
	return oldWorkersDecision(entries, listed, low), true
}

func (w *Workspace) oldWorkersIdle() {
	s := w.v2CardState()
	s.mu.Lock()
	s.oldWorkers.busy = false
	s.mu.Unlock()
}

func (w *Workspace) readOldWorkers(ctx context.Context, runtime *app.Runtime) {
	w.readOldWorkersFor(ctx, runtime, false)
}

func (w *Workspace) readOldWorkersFor(ctx context.Context, runtime *app.Runtime, low bool) {
	read := runtime.OldWorkerRecordsToDecide
	if low {
		read = runtime.OldWorkerRecordsOnLowDisk
	}
	entries, err := read(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.RecordActivity("Marshal could not look for old worker records: " + err.Error())
		}
		return
	}
	w.showOldWorkers(entries, low)
}

func (w *Workspace) setOldWorkers(entries []app.OldWorkerRecords) { w.showOldWorkers(entries, false) }

// showOldWorkers puts up what a read found, or takes the card away.
func (w *Workspace) showOldWorkers(entries []app.OldWorkerRecords, low bool) {
	s := w.v2CardState()
	s.mu.Lock()
	s.oldWorkers.entries, s.oldWorkers.listed, s.oldWorkers.low = entries, false, low
	s.oldWorkers.busy = false
	s.mu.Unlock()
	w.requestRepaint()
}

// oldWorkersMayAsk keeps the question away from a run that is not closed.
func oldWorkersMayAsk(p *MarshalPanel) bool {
	return p == nil || p.RunID == "" || p.run.State == marshal.Closed
}

func oldWorkersKey(entries []app.OldWorkerRecords) string {
	return fmt.Sprintf("%s:%x", decisionOldWorkers, sha256.Sum256(fmt.Appendf(nil, "%q", oldWorkerRevisions(entries))))
}

func oldWorkerRevisions(entries []app.OldWorkerRecords) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Revision
	}
	return out
}

func oldWorkersTotal(entries []app.OldWorkerRecords) (workers int, size string) {
	var bytes int64
	for _, e := range entries {
		workers += e.Workers
		bytes += e.Bytes
	}
	return workers, decimalSize(uint64(max(0, bytes)))
}

func oldWorkersDecision(entries []app.OldWorkerRecords, listed, low bool) v2Decision {
	workers, size := oldWorkersTotal(entries)
	c := vm.Decision{
		Kind:        decisionOldWorkers,
		Title:       "Remove old worker records?",
		Summary:     fmt.Sprintf("Records and saved output of %s from finished work take %s.", count(workers, "worker", "workers"), size),
		ChangedNote: "Removing cannot be undone. Your code, tasks, results and history stay. Marshal removes nothing unless you choose it.",
	}
	key := oldWorkersKey(entries)
	if low {
		// A question of its own: putting off the other one does not hide it.
		key += ":low-disk"
		c.Summary = fmt.Sprintf("The disk is almost full. Removing the records and saved output of %s from finished work frees %s.", count(workers, "worker", "workers"), size)
	}
	list := "Show the list"
	if listed {
		list = "Hide the list"
		for i, e := range entries {
			if i == maxOldWorkerLines {
				n, rest := oldWorkersTotal(entries[i:])
				c.Lines = append(c.Lines, vm.CardLine{Text: fmt.Sprintf("and %d more: %s, %s", len(entries)-i, count(n, "worker", "workers"), rest), Tone: vm.ToneMuted})
				break
			}
			from := "run " + cleanBoard(e.RunID)
			if title := strings.TrimSpace(cleanBoard(e.Title)); title != "" {
				from = title
				if runes := []rune(title); len(runes) > scanTitleMaxRunes {
					from = strings.TrimSpace(string(runes[:scanTitleMaxRunes])) + "…"
				}
			} else if e.RunID == "" {
				from = "of no known run"
			}
			_, size := oldWorkersTotal(entries[i : i+1])
			c.Lines = append(c.Lines, vm.CardLine{
				Label: e.Last.Local().Format("2006-01-02 15:04"),
				Text:  joinDot(joinDot(count(e.Workers, "worker", "workers"), size), from),
			})
		}
	}
	c.Actions = []vm.Key{{Key: "y", Label: "Remove them"}, {Key: "n", Label: "Keep"}, {Key: "l", Label: list}}
	return v2Decision{kind: decisionOldWorkers, key: key, card: c, listed: listed}
}

// oldWorkersChoice is the choice id a key of the card stands for. Enter is
// none of them: it must not remove anything.
func oldWorkersChoice(key string) string {
	switch key {
	case "y":
		return oldWorkersRemove
	case "n":
		return oldWorkersKeep
	case "l":
		return oldWorkersList
	}
	return ""
}

// handleOldWorkersKey answers the card painted at revision. Removing asks for
// Enter first.
func (w *Workspace) handleOldWorkersKey(event KeyEvent, revision string) bool {
	if event.Type != KeyRune {
		return false
	}
	choice := oldWorkersChoice(string(event.Rune))
	if choice == "" {
		return false
	}
	if event.Burst {
		return true
	}
	act := func() {
		text, err := w.decideOldWorkers(revision, choice)
		if errors.Is(err, errOldWorkersChanged) {
			w.reofferOwnerCard()
		} else if err != nil {
			w.sayPressFailed("Decision failed: ", err)
		} else if text != "" {
			w.memoryAnswer(text, false)
		} else if d, ok := w.oldWorkersNow(); ok && w.boardUI.decisionRev == revision {
			// The owner's own key changed the card, so the next key is for
			// the card as it is now.
			w.boardUI.decisionRev = w.decisionRevision(d)
		}
	}
	if choice == oldWorkersRemove {
		w.askKeyStep(event, "remove the old worker records", act)
	} else {
		w.settleKey(event, act)
	}
	return true
}

// decideOldWorkers runs the owner's choice on exactly the entries the card
// with this revision showed. The removal goes on in the background, and its
// receipt is an Activity line.
func (w *Workspace) decideOldWorkers(revision, choice string) (string, error) {
	if w.attachedWindow() {
		return w.pressInHost(hostCardPress{Kind: pressOldWorkers, Revision: revision, Choice: choice})
	}
	defer w.requestRepaint()
	s := w.v2CardState()
	s.mu.Lock()
	entries, low := s.oldWorkers.entries, s.oldWorkers.low
	if len(entries) == 0 || w.decisionRevision(oldWorkersDecision(entries, s.oldWorkers.listed, low)) != revision {
		s.mu.Unlock()
		return "", errOldWorkersChanged
	}
	if choice == oldWorkersList {
		s.oldWorkers.listed = !s.oldWorkers.listed
		s.mu.Unlock()
		return "", nil
	}
	s.mu.Unlock()

	control := w.controlSource()
	if control == nil {
		return "", errNoRuntime
	}
	a, _ := control.Authority.(*runtimeControlAuthority)
	if a == nil || a.localControl == nil || a.runtime == nil {
		return "", errNoRuntime
	}
	revisions := oldWorkerRevisions(entries)
	workers, size := oldWorkersTotal(entries)
	records := "the old records of " + count(workers, "worker", "workers")
	switch choice {
	case oldWorkersKeep:
		keep, again := a.runtime.KeepOldWorkerRecords, "Marshal asks about them again only when the disk is almost full."
		if low {
			keep, again = a.runtime.KeepOldWorkerRecordsOnLowDisk, "Marshal asks about them again only when the disk fills up another time."
		}
		if err := keep(a.localControl.Context(w.workers.context()), revisions); err != nil {
			return "", err
		}
		w.setOldWorkers(nil)
		text := fmt.Sprintf("Kept %s (%s). %s", records, size, again)
		w.RecordActivity(text)
		return text, nil
	case oldWorkersRemove:
		s.mu.Lock()
		if s.oldWorkers.busy {
			s.mu.Unlock()
			return "", errOldWorkersChanged // the list is being read again
		}
		s.oldWorkers.busy, s.oldWorkers.entries = true, nil
		s.mu.Unlock()
		if !w.startBackground(w.workers.context(), func(ctx context.Context) {
			defer w.oldWorkersIdle()
			freed, err := a.runtime.RemoveOldWorkerRecords(a.localControl.Context(ctx), revisions)
			if err == nil {
				w.RecordActivity(fmt.Sprintf("Removed %s: %s freed.", records, decimalSize(uint64(max(0, freed)))))
				return
			}
			w.memoryAnswer(oldWorkersFailure(freed, err), true)
			// What is still there is shown again, as it is now.
			w.readOldWorkersFor(ctx, a.runtime, low)
		}) {
			w.showOldWorkers(entries, low)
			return "", errWorkspaceClosing
		}
		return "Removing " + records + ". Activity says when it is done.", nil
	}
	return "", errors.New("that choice is not on the card")
}

func oldWorkersFailure(freed int64, err error) string {
	// An entry that failed halfway counts as nothing freed, so only a changed
	// list proves that nothing at all was removed.
	why := strings.TrimRight(firstLine(err.Error()), ".")
	if errors.Is(err, app.ErrWorkerRecordsChanged) {
		if freed == 0 && err.Error() == app.ErrWorkerRecordsChanged.Error() {
			return "No old worker records were removed: they changed meanwhile and were left alone."
		}
		why = "the rest changed meanwhile and was left alone"
	}
	return fmt.Sprintf("Not all old worker records were removed (%s freed): %s.", decimalSize(uint64(max(0, freed))), why)
}
