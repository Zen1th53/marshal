package app

import (
	"sync"

	"github.com/Zen1th53/marshal/internal/archconform"
)

// architectureReportCacheSize bounds the whole-tree checks kept in memory.
const architectureReportCacheSize = 8

// architectureReportCache keeps whole-tree checks keyed by the resolved
// commit and the digest of the contract checked against. A commit's tree and
// a contract never change under their ids, so a kept report stays exact.
// Errors are never kept.
type architectureReportCache struct {
	mu      sync.Mutex
	reports map[string]archconform.Report
	order   []string
}

func (c *architectureReportCache) get(key string) (archconform.Report, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	report, ok := c.reports[key]
	return report, ok
}

func (c *architectureReportCache) put(key string, report archconform.Report) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reports == nil {
		c.reports = map[string]archconform.Report{}
	}
	if _, ok := c.reports[key]; ok {
		return
	}
	if len(c.order) == architectureReportCacheSize {
		delete(c.reports, c.order[0])
		c.order = c.order[1:]
	}
	c.reports[key] = report
	c.order = append(c.order, key)
}
