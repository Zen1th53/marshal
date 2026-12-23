package acpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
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
// at once with force. A failure leaves the saved copy as it is. It can take
// half a minute: call it in the background, when Marshal starts and when a
// conversation is opened. Launch never waits for it.
func (m *Manager) Refresh(ctx context.Context, force bool) error {
	m.refreshing.Lock()
	defer m.refreshing.Unlock()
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
		why := plainNetworkError(err)
		m.setOffline(why)
		return fmt.Errorf("could not check for newer adapters: %s", why)
	}
	m.setOffline("")
	return nil
}

func (m *Manager) fetchRegistry(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, m.RegistryURL, nil)
	if err != nil {
		return err
	}
	response, err := m.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the registry answered %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, registryMaxSize+1))
	if err != nil {
		return err
	}
	if len(data) > registryMaxSize {
		return errors.New("the registry file is too large")
	}
	var file registryFile
	if json.Unmarshal(data, &file) != nil || len(file.Agents) == 0 {
		return errors.New("the registry file cannot be read")
	}
	return writeFile(m.registryPath(), data)
}

// plainNetworkError says what went wrong without addresses.
func plainNetworkError(err error) string {
	var request *url.Error
	if errors.As(err, &request) {
		if request.Timeout() {
			return "no network"
		}
		err = request.Err // without the address
	}
	var connection *net.OpError
	var name *net.DNSError
	var slow net.Error
	if errors.As(err, &connection) || errors.As(err, &name) || errors.As(err, &slow) && slow.Timeout() {
		return "no network"
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return "the registry file arrived only in part"
	}
	return oneLine(err.Error())
}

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
