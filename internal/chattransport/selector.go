package chattransport

import (
	"errors"
	"fmt"
	"strings"
)

// DriverOptions is what every session driver is built from.
type DriverOptions struct {
	// Runner starts provider processes; nil uses ExecRunner.
	Runner Runner
	// Generation is the number of the first process. A host that continues a
	// recorded session passes the number after the last one it recorded. Zero
	// means one.
	Generation uint64
}

// DriverFactory builds an unstarted driver.
type DriverFactory func(DriverOptions) (SessionDriver, error)

// DriverSelector maps a provider name to its session driver. Adapters in other
// packages are added with Register. Fill it before sharing it between
// goroutines.
type DriverSelector struct{ factories map[string]DriverFactory }

// NewDriverSelector returns a selector with the drivers of this package.
func NewDriverSelector() *DriverSelector {
	return &DriverSelector{factories: map[string]DriverFactory{
		"claude": func(o DriverOptions) (SessionDriver, error) { return NewClaudeSession(o), nil },
	}}
}

// Register adds a provider. A name cannot be registered twice.
func (s *DriverSelector) Register(provider string, factory DriverFactory) error {
	if strings.TrimSpace(provider) == "" || factory == nil {
		return errors.New("a session driver needs a provider name and a factory")
	}
	if _, ok := s.factories[provider]; ok {
		return fmt.Errorf("a session driver for %s is already registered", provider)
	}
	if s.factories == nil {
		s.factories = map[string]DriverFactory{}
	}
	s.factories[provider] = factory
	return nil
}

// Driver returns an unstarted driver, or ErrUnqualified for a provider that has
// none.
func (s *DriverSelector) Driver(provider string, options DriverOptions) (SessionDriver, error) {
	factory, ok := s.factories[provider]
	if !ok {
		return nil, fmt.Errorf("%w: %s has no session driver", ErrUnqualified, provider)
	}
	return factory(options)
}
