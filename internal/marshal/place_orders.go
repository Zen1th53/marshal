package marshal

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// An order waiting for a place has no run. Its job speaks for it until the
// window closes. Only earlier starts need a separate entry in Tasks.
const placeOrderKind = "unstarted-build"
const placePrefix = "place:"

type placeOrders struct {
	mu      sync.Mutex
	earlier []work.Task
}

type placeOrderRecord struct {
	Task work.Task
	Why  string
}

func (r *root) readPlaceOrders() {
	all, err := r.opened.List(placeOrderKind)
	if err != nil {
		r.note("build", "Some orders waiting for a place could not be read.")
	}
	for _, record := range all {
		var order placeOrderRecord
		if json.Unmarshal(record.Bytes, &order) != nil || order.Task.Do == "" {
			r.note("build", "An order waiting for a place could not be read.")
			continue
		}
		t := order.Task
		t.ID, t.Title = record.Key, order.Why
		r.orders.earlier = append(r.orders.earlier, t)
	}
}

func (r *root) tasksWithOrders() ([]work.Planned, error) {
	tasks, err := r.work.TaskList()
	r.orders.mu.Lock()
	defer r.orders.mu.Unlock()
	for _, task := range r.orders.earlier {
		tasks = append(tasks, work.Planned{Task: task, State: work.TaskOpen})
	}
	return tasks, err
}

func (r *root) dropOrder(id string) error {
	if !strings.HasPrefix(id, placePrefix) {
		return r.work.DropTask(id)
	}
	r.orders.mu.Lock()
	defer r.orders.mu.Unlock()
	return r.removeOrder(id)
}

// The caller holds orders.mu across the read and removal of an order.
func (r *root) removeOrder(id string) error {
	if err := r.opened.Delete(placeOrderKind, id); err != nil {
		return err
	}
	r.orders.earlier = slices.DeleteFunc(r.orders.earlier, func(t work.Task) bool { return t.ID == id })
	return nil
}

// takeOrder restores the original words, without the explanation shown in Tasks.
func (r *root) takeOrder(id string) (work.Task, error) {
	r.orders.mu.Lock()
	defer r.orders.mu.Unlock()
	record, ok, err := r.opened.Get(placeOrderKind, id)
	var order placeOrderRecord
	if err != nil || !ok || json.Unmarshal(record.Bytes, &order) != nil {
		return work.Task{}, errors.New("This order is no longer available. Open Tasks again.")
	}
	if err := r.removeOrder(id); err != nil {
		return work.Task{}, err
	}
	return order.Task, nil
}

// Planned tasks already have a lasting entry of their own. A free order
// gets the key of the job so that retrying one never takes another with the same words.
func (r *root) keepOrder(task work.Task, e work.Event) work.Event {
	if task.ID != "" || e.Job == "" || !placeEnded(e) {
		return e
	}
	data, err := json.Marshal(placeOrderRecord{task, e.Text})
	if err == nil {
		err = r.opened.Put(project.Record{Kind: placeOrderKind, Key: placePrefix + e.Job, Bytes: data})
	}
	if err != nil {
		r.note("build", "This order could not be saved in Tasks.")
	}
	return e
}

func placeEnded(e work.Event) bool {
	return isLeft(e) || e.Kind == work.Failed && (e.Text == stoppedPlace || e.Text == closedPlace)
}
