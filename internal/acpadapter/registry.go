package acpadapter

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	registryAddress = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"
	// RegistryEnv replaces the address of the registry file, for a mirror and
	// for machines without a network.
	RegistryEnv = "MARSHAL_ADAPTER_REGISTRY"

	registryMaxAge  = time.Hour
	registryMaxSize = 16 << 20
	registryTimeout = 30 * time.Second
	reachTimeout    = 5 * time.Second
)

func registryClient() *http.Client {
	return &http.Client{
		Timeout: registryTimeout,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			DialContext:         (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			TLSHandshakeTimeout: 10 * time.Second,
		},
	}
}

// registryFile is the part of the registry that Marshal reads.
type registryFile struct {
	Agents []struct {
		ID           string `json:"id"`
		Distribution struct {
			NPX struct {
				Package string `json:"package"`
			} `json:"npx"`
		} `json:"distribution"`
	} `json:"agents"`
}

func (m *Manager) registryPath() string { return filepath.Join(m.Dir, "registry.json") }

// Refresh fetches the registry when the saved copy is an hour old or older, or
// at once with force. A failure leaves the saved copy as it is, and the registry
// is not asked again for a while, also by another Marshal. It can take
// half a minute: call it in the background, when Marshal starts and when a
// conversation is opened. Launch never waits for it.
func (m *Manager) Refresh(ctx context.Context, force bool) error {
	m.refreshing.Lock()
	defer m.refreshing.Unlock()
	if failed := m.registryMiss(); !force && failed.holds(m.now()) {
		m.setOffline(failed.Why)
		return fmt.Errorf("could not check for newer adapters: %s", failed.Why)
	}
	if info, err := os.Stat(m.registryPath()); err == nil && !force {
		if age := m.now().Sub(info.ModTime()); age >= 0 && age < registryMaxAge {
			m.setOffline("")
			return nil
		}
	}
	err := m.fetchRegistry(ctx)
	if ctx.Err() != nil {
		return ctx.Err() // the caller gave up; that says nothing about the network
	}
	if err != nil {
		why, offline := plainNetworkError(err)
		m.registryMissed(why, offline)
		return fmt.Errorf("could not check for newer adapters: %s", why)
	}
	m.registryAnswered()
	return nil
}

// reach asks the registry for a sign of life before npm is started, which
// waits much longer for a network that is not there. It is an *installError when
// nothing answers, or did not a moment ago.
func (m *Manager) reach(ctx context.Context) error {
	if failed := m.registryMiss(); failed.Offline && failed.holds(m.now()) {
		m.setOffline(failed.Why)
		return &installError{offline: true}
	}
	limited, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(limited, http.MethodGet, m.RegistryURL, nil)
	if err != nil {
		return nil // npm has an address of its own
	}
	response, err := m.HTTP.Do(request)
	if err == nil {
		return response.Body.Close()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if why, offline := plainNetworkError(&unanswered{err}); offline {
		m.registryMissed(why, true)
		return &installError{offline: true}
	}
	return nil
}

// unanswered is a request to which nothing came back.
type unanswered struct{ error }

func (u *unanswered) Unwrap() error { return u.error }

func (m *Manager) fetchRegistry(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, m.RegistryURL, nil)
	if err != nil {
		return err
	}
	response, err := m.HTTP.Do(request)
	if err != nil {
		return &unanswered{err}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return registryError(fmt.Sprintf("the registry answered %d", response.StatusCode))
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, registryMaxSize+1))
	if err != nil {
		return err
	}
	if len(data) > registryMaxSize {
		return registryError("the registry file is too large")
	}
	var file registryFile
	if json.Unmarshal(data, &file) != nil || len(file.Agents) == 0 {
		return registryError("the registry file cannot be read")
	}
	return writeFile(m.registryPath(), data)
}

// plainNetworkError says what went wrong in Marshal's own words, and whether
// there is no network at all.
func plainNetworkError(err error) (why string, offline bool) {
	var certificate *tls.CertificateVerificationError
	var silent *unanswered
	var slow net.Error
	var ours registryError
	switch {
	case errors.As(err, &certificate):
		return "the registry's certificate was not accepted", false
	case errors.As(err, &silent), errors.As(err, &slow) && slow.Timeout():
		return "no network", true
	case errors.As(err, &ours):
		return string(ours), false
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "the registry file arrived only in part", false
	}
	return "the registry could not be read", false
}

// registryError is an answer that is no registry.
type registryError string

func (e registryError) Error() string { return string(e) }

// registryVersion is the version the saved registry names, or "" when there is
// none that Marshal accepts.
func (m *Manager) registryVersion(a Adapter) string {
	data, err := os.ReadFile(m.registryPath())
	if err != nil {
		return ""
	}
	var file registryFile
	if json.Unmarshal(data, &file) != nil {
		return ""
	}
	for _, agent := range file.Agents {
		if agent.ID != a.RegistryID {
			continue
		}
		version, ok := strings.CutPrefix(agent.Distribution.NPX.Package, a.Package+"@")
		if ok && a.accepts(version) {
			return version
		}
	}
	return ""
}
